package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
