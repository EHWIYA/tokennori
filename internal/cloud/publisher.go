package cloud

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/EHWIYA/tokennori/internal/web"
)

// Allow a cold hosted function to connect to its database without delaying local alerts.
const PublishTimeout = 5 * time.Second

var tokenFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)

func validToken(v string) bool { return tokenFormat.MatchString(v) }

var ErrConfig = errors.New("클라우드 전송 설정이 올바르지 않아요")
var ErrPublish = errors.New("클라우드 스냅샷을 전송하지 못했어요")

type Publisher struct {
	URL, Token string
	client     *http.Client
}

func (p Publisher) Valid() bool {
	u, e := url.Parse(p.URL)
	return e == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Path == WritePath && u.RawPath == "" && !u.ForceQuery && u.RawQuery == "" && u.Fragment == "" && validToken(p.Token)
}

// Send makes one bounded attempt. A later collector tick sends a new snapshot;
// an outage never queues private data on disk or delays NAS alerts.
func (p Publisher) Send(ctx context.Context, body []byte) error {
	if !p.Valid() {
		return ErrConfig
	}
	if len(body) == 0 || len(body) > web.MaxCloudBytes {
		return ErrPublish
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(body))
	if e != nil {
		return ErrConfig
	}
	req.GetBody = nil // No transport replay of the POST body.
	req.Header.Set("Authorization", "Bearer "+p.Token)
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: PublishTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if p.client != nil {
		client.Transport = p.client.Transport
	}
	r, e := client.Do(req)
	if e != nil {
		return ErrPublish
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNoContent {
		return ErrPublish
	}
	return nil
}
