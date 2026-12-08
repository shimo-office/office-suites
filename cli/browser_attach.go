package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// cdpEndpoint 返回宿主浏览器提供的 CDP 端点，形如 http://127.0.0.1:9222 或
// ws://127.0.0.1:9222/devtools/page/XXX。设置后 CLI 不再自己拉起 Chrome：
//   - 运行在沙箱 / 容器里、起不了浏览器进程的环境，可以直接复用宿主那边的浏览器；
//   - 编辑器动作可以落在用户眼前那个窗口（IDE 内置浏览器、已打开的调试实例）里。
func cdpEndpoint() string {
	return strings.TrimSpace(os.Getenv("SHIMO_NET_CDP_URL"))
}

// parseCDPEndpoint 只接受本机回环地址：附着调试通道等于接管那个浏览器的会话，
// 不应该连到远程主机上。
func parseCDPEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("SHIMO_NET_CDP_URL 不是合法地址：%s", raw)
	}
	switch u.Scheme {
	case "http", "https", "ws", "wss":
	default:
		return nil, fmt.Errorf("SHIMO_NET_CDP_URL 只支持 http(s) 或 ws(s)：%s", raw)
	}
	if !isLoopbackHost(u.Hostname()) {
		return nil, fmt.Errorf("SHIMO_NET_CDP_URL 只接受本机回环地址，拒绝连接 %s", u.Hostname())
	}
	return u, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// pageTargetWebSocket 拿到一个页面级调试通道：给的是 http 端点就新开一个空白标签页，
// 给的是 ws 页面地址就直接用。
func pageTargetWebSocket(endpoint *url.URL) (string, error) {
	if endpoint.Scheme == "ws" || endpoint.Scheme == "wss" {
		return endpoint.String(), nil
	}
	base := strings.TrimSuffix(endpoint.String(), "/")
	client := &http.Client{Timeout: 10 * time.Second}
	if ws, err := createPageTarget(client, base); err == nil && ws != "" {
		return ws, nil
	}
	return firstPageTarget(client, base)
}

func createPageTarget(client *http.Client, base string) (string, error) {
	req, err := http.NewRequest(http.MethodPut, base+"/json/new?url=about:blank", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("/json/new 返回 %d", resp.StatusCode)
	}
	return webSocketFromTarget(resp.Body)
}

func firstPageTarget(client *http.Client, base string) (string, error) {
	resp, err := client.Get(base + "/json/list")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("/json/list 返回 %d", resp.StatusCode)
	}
	var targets []struct {
		Type                 string `json:"type"`
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return "", err
	}
	for _, t := range targets {
		if t.Type == "page" && t.WebSocketDebuggerURL != "" {
			return t.WebSocketDebuggerURL, nil
		}
	}
	return "", fmt.Errorf("宿主浏览器里没有可用的页面目标")
}

func webSocketFromTarget(r io.Reader) (string, error) {
	var target struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(r).Decode(&target); err != nil {
		return "", err
	}
	if target.WebSocketDebuggerURL == "" {
		return "", fmt.Errorf("宿主浏览器没有返回调试通道地址")
	}
	return target.WebSocketDebuggerURL, nil
}

// openAttachedEditor 在宿主浏览器里新开标签页并使用它的调试通道，
// 不再启动本地 Chrome；关闭时只断开连接，不关宿主的浏览器。
func openAttachedEditor(endpoint, target, readiness string, setup func(*phase3EditorBrowser) error) (*phase3EditorBrowser, error) {
	u, err := parseCDPEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	wsURL, err := pageTargetWebSocket(u)
	if err != nil {
		return nil, fmt.Errorf("连接宿主浏览器失败（%s）：%w", endpoint, err)
	}
	b := &phase3EditorBrowser{nextID: 200, navURL: target, attached: true, debugURL: wsURL}
	b.ws, err = dialWS(wsURL)
	if err != nil {
		b.Close()
		return nil, fmt.Errorf("宿主浏览器的调试通道连不上（%s）：%w", endpoint, err)
	}
	fail := func(e error) (*phase3EditorBrowser, error) { b.Close(); return nil, e }
	if err = b.completeEditorSetup(target, readiness, setup); err != nil {
		return fail(err)
	}
	return b, nil
}
