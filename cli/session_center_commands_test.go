package main

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// captureSessionOutput 把 os.Stdout 换成管道，收集命令的纯文本/JSON 输出。
// fn 内不做 Fatal：Fatal 会绕过恢复逻辑，断言请放到 fn 之后。
func captureSessionOutput(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("创建输出管道失败：%v", err)
	}
	old := os.Stdout
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	os.Stdout = old
	_ = w.Close()
	return <-done
}

func TestSessionWatchOnceEmitsMetadata(t *testing.T) {
	sessionTestState(t)
	origin := "https://shimo.net"
	if err := mirrorSession(origin, "sid=watched; fp=1", "login", map[string]any{"id": "u1", "email": "a@b.c"}, sessionRevision(origin)); err != nil {
		t.Fatalf("写入共享会话失败：%v", err)
	}
	var jsonErr error
	jsonApp := newApp([]string{"session", "watch", "--once", "--json"})
	jsonApp.Origin = origin
	jsonOut := captureSessionOutput(t, func() { jsonErr = jsonApp.cmdSessionWatch() })
	if jsonErr != nil {
		t.Fatalf("watch 失败：%v", jsonErr)
	}
	for _, want := range []string{`"shared":true`, `"revision":1`, `"authState":"signedIn"`, `"cookieNames":["fp","sid"]`} {
		if !strings.Contains(jsonOut, want) {
			t.Fatalf("JSON 输出缺少 %s：%q", want, jsonOut)
		}
	}
	if strings.Contains(jsonOut, "watched") {
		t.Fatalf("watch 输出泄露了 cookie 值：%q", jsonOut)
	}
	var plainErr error
	plain := newApp([]string{"session", "watch", "--once"})
	plain.Origin = origin
	plainOut := captureSessionOutput(t, func() { plainErr = plain.cmdSessionWatch() })
	if plainErr != nil {
		t.Fatalf("watch 失败：%v", plainErr)
	}
	if !strings.Contains(plainOut, "revision=1 authState=signedIn") {
		t.Fatalf("文本输出不符合预期：%q", plainOut)
	}
	for _, value := range []string{"0s", "-1s", "abc"} {
		bad := newApp([]string{"session", "watch", "--interval", value})
		bad.Origin = origin
		if err := bad.cmdSessionWatch(); err == nil || !strings.Contains(err.Error(), "--interval") {
			t.Fatalf("--interval %s 应被拒绝：%v", value, err)
		}
	}
}

func TestSessionLogoutPrintsPlainSummary(t *testing.T) {
	sessionTestState(t)
	origin := "https://shimo.net"
	if err := mirrorSession(origin, "sid=bye; fp=1", "login", nil, 0); err != nil {
		t.Fatalf("写入共享会话失败：%v", err)
	}
	var runErr error
	a := newApp([]string{"session", "logout"})
	a.Origin = origin
	out := captureSessionOutput(t, func() { runErr = a.cmdSessionLogout() })
	if runErr != nil {
		t.Fatalf("logout 失败：%v", runErr)
	}
	if !strings.Contains(out, "已标记共享会话退出") {
		t.Fatalf("文本输出不符合预期：%q", out)
	}
	rec, err := readSessionRecord(origin)
	if err != nil || rec == nil || rec.AuthState != sessionSignedOut || len(rec.Cookies) != 0 {
		t.Fatalf("退出后记录不正确：%+v %v", rec, err)
	}
}

func TestSessionPayloadRejectsMalformedShapes(t *testing.T) {
	for _, body := range []string{"", "  \n", "{", `{}`, `{"cookie":""}`, `{"cookie":"  "}`, `{"cookies":[{"name":"","value":"v"}]}`, `{"cookies":[{"name":"sid"}]}`, "no-equals-sign"} {
		if _, _, err := readSessionPayload(bufio.NewReader(strings.NewReader(body))); err == nil {
			t.Fatalf("%q 应被拒绝", body)
		}
	}
	cookies, account, err := readSessionPayload(bufioReader(`{"cookies":[{"name":"sid","value":"v"},{"name":"","value":"drop"}],"account":{"id":"u9"}}`))
	if err != nil {
		t.Fatalf("cookies 形态解析失败：%v", err)
	}
	if len(cookies) != 1 || cookies[0].Name != "sid" || cookies[0].Path != "/" || str(account, "id") != "u9" {
		t.Fatalf("cookies=%+v account=%v", cookies, account)
	}
	head, account, err := readSessionPayload(bufioReader("sid=head; fp=2"))
	if err != nil || len(head) != 2 || account != nil {
		t.Fatalf("纯 cookie 头解析失败：%v %+v %v", err, head, account)
	}
	if fromJSON, _, err := readSessionPayload(bufioReader(`{"cookie":"sid=fromjson"}`)); err != nil || len(fromJSON) != 1 {
		t.Fatalf("cookie 字段解析失败：%v %+v", err, fromJSON)
	}
}

func TestSessionImportRejectsInvalidRequests(t *testing.T) {
	sessionTestState(t)
	origin := "https://shimo.net"
	if err := importAfterLogout(t, origin, "fp=only"); err == nil || !strings.Contains(err.Error(), "sid") {
		t.Fatalf("缺少 sid 应被拒绝：%v", err)
	}
	for _, value := range []string{"abc", "-1"} {
		if err := importAfterLogout(t, origin, "sid=a; fp=1", "--expected-revision", value); err == nil || !strings.Contains(err.Error(), "--expected-revision") {
			t.Fatalf("--expected-revision %s 应被拒绝：%v", value, err)
		}
	}
	t.Setenv("SHIMO_NET_COOKIE", "sid=env")
	if err := importAfterLogout(t, origin, "sid=a; fp=1"); err == nil || !strings.Contains(err.Error(), "SHIMO_NET_COOKIE") {
		t.Fatalf("环境变量覆盖时应拒绝导入：%v", err)
	}
	t.Setenv("SHIMO_NET_COOKIE", "")

	var importErr error
	out := captureSessionOutput(t, func() { importErr = importAfterLogout(t, origin, "sid=a; fp=1", "--json") })
	if importErr != nil {
		t.Fatalf("首次导入应成功：%v", importErr)
	}
	if !strings.Contains(out, `"ok": true`) || strings.Contains(out, `"value"`) || strings.Contains(out, "fp=1") {
		t.Fatalf("导入输出不符合预期：%q", out)
	}
	if rec, err := readSessionRecord(origin); err != nil || rec == nil || rec.Revision != 1 || rec.Source != "import" {
		t.Fatalf("导入后的记录不正确：%+v %v", rec, err)
	}
	if err := importAfterLogout(t, origin, "sid=a; fp=2", "--expected-revision", "9"); err == nil || !strings.Contains(err.Error(), "版本") {
		t.Fatalf("过期 revision 应冲突：%v", err)
	}
	if err := importAfterLogout(t, origin, "sid=b; fp=2"); err == nil || !strings.Contains(err.Error(), "其他账号") {
		t.Fatalf("无条件切号应被拒绝：%v", err)
	}
	if err := importAfterLogout(t, origin, "sid=b; fp=2", "--expected-revision", "1", "--source", "host-agent"); err != nil {
		t.Fatalf("带 revision 的切号应成功：%v", err)
	}
	if rec, _ := readSessionRecord(origin); rec == nil || rec.Revision != 2 || rec.Source != "host-agent" || cookieValue(rec.Cookies, "sid") != "b" {
		t.Fatalf("切号后的记录不正确：%+v", rec)
	}
}

func TestSessionStoreUnreadableIsNotTreatedAsMissing(t *testing.T) {
	sessionTestState(t)
	origin := "https://shimo.net"
	p, err := sessionStorePath(origin)
	if err != nil {
		t.Fatalf("计算会话路径失败：%v", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec, err := readSessionRecord(origin); err == nil || rec != nil {
		t.Fatalf("损坏记录不应视为缺失：%+v %v", rec, err)
	}
	status := sessionStatusMap(origin)
	if status["authState"] != "unavailable" || status["shared"] != false {
		t.Fatalf("损坏记录的状态应为不可用：%v", status)
	}
	if !strings.Contains(str(status, "error"), "损坏") {
		t.Fatalf("状态应说明记录损坏：%v", status)
	}
	if got := sessionStorePathOrEmpty(origin); got != p {
		t.Fatalf("会话路径不一致：%q != %q", got, p)
	}
	if got, err := sessionStorePath(""); err == nil || got != "" {
		t.Fatalf("空网址应失败：%q %v", got, err)
	}
	if _, _, ok := sessionFileStamp(""); ok {
		t.Fatal("空网址不该命中会话文件")
	}
}

func TestSessionCookieAttributeHelpers(t *testing.T) {
	for in, want := range map[http.SameSite]string{
		http.SameSiteDefaultMode: "",
		http.SameSiteStrictMode:  "Strict",
		http.SameSiteLaxMode:     "Lax",
		http.SameSiteNoneMode:    "None",
	} {
		if got := sameSiteText(in); got != want {
			t.Fatalf("sameSiteText(%v)=%q，期望 %q", in, got, want)
		}
	}
	for _, c := range []struct {
		domain, host string
		want         bool
	}{
		{"", "shimo.net", false},
		{"shimo.net", "", false},
		{".shimo.net", "api.shimo.net", true},
		{" SHIMO.NET ", "shimo.net", true},
		{"example.com", "shimo.net", false},
		{"shimo.net", "notshimo.net", false},
	} {
		if got := domainMatchesHost(c.domain, c.host); got != c.want {
			t.Fatalf("domainMatchesHost(%q,%q)=%v，期望 %v", c.domain, c.host, got, c.want)
		}
	}
	if got := defaultCookiePath(nil); got != "/" {
		t.Fatalf("nil 请求的默认 Path=%q", got)
	}
	u, err := url.Parse("https://shimo.net/api/v1/me")
	if err != nil {
		t.Fatal(err)
	}
	if got := defaultCookiePath(u); got != "/api/v1" {
		t.Fatalf("默认 Path=%q，期望 /api/v1", got)
	}
	root, _ := url.Parse("https://shimo.net/")
	if got := defaultCookiePath(root); got != "/" {
		t.Fatalf("根路径默认 Path=%q", got)
	}
	merged := mergeCookieList(
		[]sessionCookie{{Name: "sid", Value: "old", Path: "/"}},
		[]*http.Cookie{
			nil,
			{Name: "", Value: "x"},
			{Name: "sid", Value: "", Path: "/"},
			{Name: "fp", Value: "9", Path: "/", SameSite: http.SameSiteLaxMode},
		},
		"shimo.net", "/",
	)
	if cookieValue(merged, "sid") != "old" {
		t.Fatalf("空值不应覆盖已有 cookie：%+v", merged)
	}
	kept := ""
	for _, c := range merged {
		if c.Name == "fp" {
			kept = c.SameSite
		}
	}
	if cookieValue(merged, "fp") != "9" || kept != "Lax" {
		t.Fatalf("新 cookie 未写入正确属性：%+v", merged)
	}
	dropped := mergeCookieList(
		[]sessionCookie{{Name: "sid", Value: "old", Path: "/"}},
		[]*http.Cookie{{Name: "sid", MaxAge: -1, Path: "/"}},
		"shimo.net", "/",
	)
	if len(dropped) != 0 {
		t.Fatalf("MaxAge<0 应删除 cookie：%+v", dropped)
	}
	if accountLabel(nil) != "" {
		t.Fatal("nil 记录的账号标签应为空")
	}
	if accountLabel(&sessionRecord{}) != "未记录" {
		t.Fatalf("无账号信息时应回退：%q", accountLabel(&sessionRecord{}))
	}
	if got := accountLabel(&sessionRecord{Account: sessionAccount{ID: "id1"}}); got != "id1" {
		t.Fatalf("账号标签应回退到 id：%q", got)
	}
}

func TestSessionMirrorAndWarnHelpers(t *testing.T) {
	sessionTestState(t)
	origin := "https://shimo.net"
	if err := mirrorSession(origin, "   ", "login", nil, 0); err == nil {
		t.Fatal("空 cookie 头不应写入共享会话")
	}
	warnSharedMirror(nil)
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	warnSharedMirror(errors.New("写入冲突"))
	os.Stderr = old
	_ = w.Close()
	b, _ := io.ReadAll(r)
	if !strings.Contains(string(b), "共享会话未更新") {
		t.Fatalf("告警输出不符合预期：%q", string(b))
	}
	if _, err := commitSession(origin, sessionRecord{AuthState: sessionSignedIn, Cookies: parseCookieHeader("sid=a")}, -1, false); err != nil {
		t.Fatalf("首次提交失败：%v", err)
	}
	if header, auth, err := sharedSessionCookieFor("", nil); err == nil || header != "" || auth != "" {
		t.Fatalf("空网址读取共享会话应失败：%q %q %v", header, auth, err)
	}
	if rec, auth, err := sharedSessionCookieFor(origin, nil); err != nil || rec == "" || auth != sessionSignedIn {
		t.Fatalf("共享会话读取不正确：%q %q %v", rec, auth, err)
	}
}
