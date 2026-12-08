package main

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/EHWIYA/tokennori/internal/config"
	"github.com/EHWIYA/tokennori/internal/push"
	"github.com/EHWIYA/tokennori/internal/store"
)

// 받는 본문 크기 상한. 구독 정보는 1KB 남짓이다.
const pushBodyLimit = 8 * 1024

// pushHandler는 화면에서 오는 알림 구독·해제·시험 요청을 받는다.
type pushHandler struct {
	store  *store.Store
	sender *push.Sender
	allow  func(string) bool
	last   atomic.Int64 // 마지막 요청 시각(나노초). 한동안 없으면 꺼진다.
}

type subscribeBody struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

func decodeKey(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

func (h *pushHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.last.Store(time.Now().UnixNano())
	w.Header().Set("Cache-Control", "no-store")
	action := strings.TrimPrefix(r.URL.Path, "/push/")
	if action != "subscribe" && action != "unsubscribe" && action != "test" {
		http.Error(w, "없는 주소", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST만 받음", http.StatusMethodNotAllowed)
		return
	}
	// 같은 화면에서 온 요청만 받는다(다른 사이트가 몰래 구독을 바꾸지 못하게).
	origin := "https://" + r.Host
	if r.Header.Get("Origin") != origin {
		http.Error(w, "다른 출처", http.StatusForbidden)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pushBodyLimit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "본문이 너무 큼", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "읽기 실패", http.StatusBadRequest)
		return
	}
	var body subscribeBody
	if err = json.Unmarshal(raw, &body); err != nil {
		http.Error(w, "형식 오류", http.StatusBadRequest)
		return
	}
	if !h.allow(body.Endpoint) {
		http.Error(w, "푸시 서버 주소가 아님", http.StatusBadRequest)
		return
	}
	switch action {
	case "subscribe":
		pub, err := decodeKey(body.Keys.P256dh)
		if err == nil {
			_, err = ecdh.P256().NewPublicKey(pub)
		}
		auth, err2 := decodeKey(body.Keys.Auth)
		if err != nil || err2 != nil || len(auth) != 16 {
			http.Error(w, "구독 키 오류", http.StatusBadRequest)
			return
		}
		if err = h.store.PutPushSub(store.PushSub{Endpoint: body.Endpoint, P256dh: base64.RawURLEncoding.EncodeToString(pub), Auth: base64.RawURLEncoding.EncodeToString(auth), Origin: origin, CreatedAt: time.Now().Unix()}); err != nil {
			http.Error(w, "저장 실패", http.StatusInternalServerError)
			return
		}
	case "unsubscribe":
		if err := h.store.DeletePushSub(body.Endpoint); err != nil {
			http.Error(w, "삭제 실패", http.StatusInternalServerError)
			return
		}
	case "test":
		subs, err := h.store.PushSubs()
		if err != nil {
			http.Error(w, "읽기 실패", http.StatusInternalServerError)
			return
		}
		var found *store.PushSub
		for i := range subs {
			if subs[i].Endpoint == body.Endpoint {
				found = &subs[i]
			}
		}
		if found == nil {
			http.Error(w, "구독 없음", http.StatusNotFound)
			return
		}
		status, err := h.sender.Send(push.Subscription{Endpoint: found.Endpoint, P256dh: found.P256dh, Auth: found.Auth, Origin: found.Origin}, push.Message{Title: "Tokennori 알림 켜짐", Body: "한도가 빠르거나 위험해지면 이렇게 알려 드려요", Tag: "tokennori-test"}, time.Now())
		if status == http.StatusNotFound || status == http.StatusGone {
			h.store.DeletePushSub(found.Endpoint)
		}
		if err != nil {
			http.Error(w, "보내기 실패", http.StatusBadGateway)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// systemdListener는 systemd 소켓 활성화로 받은 소켓을 쓴다. 없으면 nil이다.
func systemdListener() (net.Listener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return nil, nil
	}
	if n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS")); n < 1 {
		return nil, nil
	}
	f := os.NewFile(3, "systemd-socket")
	defer f.Close()
	return net.FileListener(f)
}

// runPushServe는 요청이 올 때만 systemd가 켜는 수신기다. 요청이 없으면 idle 뒤 스스로 끝난다.
func runPushServe(args []string, errout io.Writer) int {
	fs := flag.NewFlagSet("push-serve", flag.ContinueOnError)
	fs.SetOutput(errout)
	home, cfg, path, err := commonFlags(fs)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	listen := fs.String("listen", "", "직접 열 주소(시험용, 예: 127.0.0.1:48720). 비우면 systemd 소켓")
	idle := fs.Duration("idle", 2*time.Minute, "요청이 없으면 끝낼 시간")
	if err = fs.Parse(args); err != nil {
		return 1
	}
	c, err := config.Load(*cfg, *home)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	if !c.Push {
		fmt.Fprintln(errout, "설정에서 push가 꺼져 있음")
		return 1
	}
	ln, err := systemdListener()
	if err == nil && ln == nil {
		if *listen == "" {
			err = errors.New("systemd 소켓이 없음(--listen으로 직접 열 수 있음)")
		} else {
			ln, err = net.Listen("tcp", *listen)
		}
	}
	if err != nil {
		fmt.Fprintln(errout, "수신기:", err)
		return 1
	}
	s, err := store.Open(*path)
	if err != nil {
		fmt.Fprintln(errout, err)
		return 1
	}
	defer s.Close()
	key, err := push.LoadOrCreateKey(pushKeyPath(*path))
	if err != nil {
		fmt.Fprintln(errout, "알림 키:", err)
		return 1
	}
	h := &pushHandler{store: s, sender: &push.Sender{Key: key}, allow: push.AllowedEndpoint}
	h.last.Store(time.Now().UnixNano())
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, MaxHeaderBytes: 16 * 1024}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
			case <-t.C:
				if time.Since(time.Unix(0, h.last.Load())) < *idle {
					continue
				}
			}
			sc, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			srv.Shutdown(sc)
			cancel()
			return
		}
	}()
	if err = srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(errout, "수신기:", err)
		return 1
	}
	return 0
}
