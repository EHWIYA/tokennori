package cloud

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EHWIYA/tokennori/internal/demo"
	"github.com/EHWIYA/tokennori/internal/store"
	"github.com/EHWIYA/tokennori/internal/web"
)

// Opt-in local browser check; the viewer gate is a test double, not platform identity.
func TestCloudBrowser(t *testing.T) {
	browser := os.Getenv("TOKENNORI_TEST_CHROMIUM")
	if browser == "" {
		t.Skip("set TOKENNORI_TEST_CHROMIUM to a Chromium executable")
	}
	dir := t.TempDir()
	now := time.Now()
	src, err := store.Open(filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if err = demo.Seed(src, now); err != nil {
		t.Fatal(err)
	}
	body, err := web.BuildCloud(src.DB, demo.Config(), now, strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	dst, err := OpenSQLite(filepath.Join(dir, "viewer.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	var forbidden atomic.Int32
	h := Handler{Store: dst, WriterToken: strings.Repeat("w", 32), AllowViewer: func(r *http.Request) bool { return r.Header.Get("X-Disable-Viewer") == "" }}
	req := httptest.NewRequest("POST", WritePath, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.WriterToken)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 204 {
		t.Fatalf("seed: %d", rr.Code)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			for k, v := range rec.Header() {
				w.Header()[k] = v
			}
			_, _ = w.Write(rec.Body.Bytes())
			_, _ = w.Write([]byte(browserAssertions))
		default:
			if r.URL.Path == "/data.json" || r.URL.Path == "/sw.js" || strings.HasPrefix(r.URL.Path, "/push/") {
				forbidden.Add(1)
			}
			h.ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, browser, "--headless", "--no-sandbox", "--disable-gpu", "--disable-background-networking", "--disable-component-update", "--disable-sync", "--no-first-run", "--no-proxy-server", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--window-size=390,844", "--user-data-dir="+filepath.Join(dir, "chromium"), "--virtual-time-budget=5000", "--dump-dom", server.URL)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err = cmd.Run(); err != nil {
		t.Fatalf("browser: %v: %.1200s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), `data-test-result="ok"`) || forbidden.Load() != 0 {
		result := "missing"
		if _, after, ok := strings.Cut(stdout.String(), `data-test-result="`); ok {
			result, _, _ = strings.Cut(after, `"`)
		}
		t.Fatalf("browser assertions=%s, forbidden route requests=%d; DOM prefix: %.150s; stderr: %.1000s", result, forbidden.Load(), stdout.String(), stderr.String())
	}
}

const browserAssertions = `<script>
(async () => {
 const root = document.documentElement;
 try {
   for (let i=0;i<100 && !root.classList.contains('cloud-ready');i++) await new Promise(r=>setTimeout(r,20));
   const check=(v, msg)=>{if(!v) throw new Error(msg)};
   const buttons = [...document.querySelectorAll('#periods button')];
   check(buttons.length === 3, 'periods');
   for (const [i,btn] of buttons.entries()) {
     document.querySelectorAll('#periods button')[i].click();
     check(document.querySelector('#periods [aria-pressed=true]').textContent===btn.textContent, 'selected');
     for (const id of ['stats','trend','trends','accounts','projects','heat']) check(document.getElementById(id).childElementCount>0, id);
     check(!document.getElementById('error').textContent, 'dashboard error');
   }
   check(document.getElementById('pushw').classList.contains('hidden'), 'push');
   const nativeFetch = window.fetch;
   window.fetch = (url, opts) => nativeFetch(url, {...opts, headers:{'X-Disable-Viewer':'true'}});
   await refresh();
   check(!root.classList.contains('cloud-ready') && !document.getElementById('accounts').childElementCount, 'revocation');
   root.dataset.testResult='ok';
 } catch(e) { root.dataset.testResult=e.message }
})();
</script>`
