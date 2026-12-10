package main

import (
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseCDPEndpointOnlyAcceptsLoopback(t *testing.T) {
	for _, ok := range []string{"http://127.0.0.1:9222", "http://localhost:9222", "ws://127.0.0.1:9222/devtools/page/x"} {
		if _, err := parseCDPEndpoint(ok); err != nil {
			t.Fatalf("应接受 %s：%v", ok, err)
		}
	}
	for _, bad := range []string{"http://10.0.0.8:9222", "http://example.com:9222", "ftp://127.0.0.1:9222", "127.0.0.1:9222"} {
		if _, err := parseCDPEndpoint(bad); err == nil {
			t.Fatalf("应拒绝 %s", bad)
		}
	}
}

// 宿主能开新标签页时优先新开，避免占用用户正在看的页面。
func TestPageTargetWebSocketCreatesNewTab(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/json/new" || r.Method != http.MethodPut {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, `{"webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/page/NEW"}`)
	}))
	defer srv.Close()

	u, err := parseCDPEndpoint(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := pageTargetWebSocket(u)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ws, "/devtools/page/NEW") {
		t.Fatalf("应使用新建标签页的通道：%s", ws)
	}
}

// 老的宿主不认 PUT /json/new 时回落到已有页面目标，不直接失败。
func TestPageTargetWebSocketFallsBackToList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/json/new":
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "/json/list":
			io.WriteString(w, `[{"type":"service_worker"},{"type":"page","webSocketDebuggerUrl":"ws://127.0.0.1:9222/devtools/page/EXIST"}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	u, err := parseCDPEndpoint(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := pageTargetWebSocket(u)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(ws, "/devtools/page/EXIST") {
		t.Fatalf("应回落到已有页面目标：%s", ws)
	}
}

// 附着的浏览器属于宿主：没有进程可杀、没有临时配置可删，Close 必须安全返回。
func TestAttachedEditorCloseDoesNotTouchHostBrowser(t *testing.T) {
	b := &phase3EditorBrowser{attached: true, nextID: 1}
	b.Close()
}

// SHIMO_NET_CDP_URL accepts wss://, so the WebSocket client must speak TLS for
// it instead of sending a plain HTTP upgrade to a TLS port. The certificate is
// still verified: an untrusted one is refused.
func TestDialWSSpeaksTLSForWSS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = rw.Flush()
		_, _ = io.Copy(io.Discard, conn)
	}))
	defer srv.Close()
	endpoint := "wss" + strings.TrimPrefix(srv.URL, "https") + "/devtools/page/x"
	if _, err := parseCDPEndpoint(endpoint); err != nil {
		t.Fatalf("loopback wss endpoint rejected: %v", err)
	}

	if ws, err := dialWSWithTimeout(endpoint, 2*time.Second); err == nil {
		ws.Close()
		t.Fatal("untrusted certificate accepted")
	}

	trusted := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	original := wsTLSConfig
	wsTLSConfig = func(host string) *tls.Config {
		cfg := original(host)
		cfg.RootCAs = trusted
		return cfg
	}
	t.Cleanup(func() { wsTLSConfig = original })
	ws, err := dialWSWithTimeout(endpoint, 2*time.Second)
	if err != nil {
		t.Fatalf("wss handshake failed: %v", err)
	}
	ws.Close()
}
