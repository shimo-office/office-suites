package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPhase4UpdateNoticeCLI(t *testing.T) {
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	t.Setenv("SHIMO_NET_NO_UPDATE_CHECK", "")
	for _, tc := range []struct {
		name    string
		args    []string
		calls   int
		failure bool
	}{
		{"business command", []string{"config", "show", "--json"}, 1, false},
		{"existing command failure", []string{"fav", "show", "missing"}, 1, true},
		{"structured error remains JSON", []string{"fav", "show", "missing", "--json"}, 1, true},
		{"manual update", []string{"update", "invalid"}, 0, true},
		{"help", []string{"info", "--help"}, 0, false},
		{"schema", []string{"schema", "--action", "doc-insert", "--json"}, 0, false},
		{"version", []string{"version", "--json"}, 0, false},
		{"unknown option", []string{"info", "--bad=1"}, 0, true},
		{"unknown command", []string{"not-a-command"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseline, baseErr := issueCapture(t, newApp(tc.args).Run)
			var stderr bytes.Buffer
			called := 0
			actual, err := issueCapture(t, func() error {
				return runCLI(newApp(tc.args), &stderr, func() string { called++; return "99.1.0" })
			})
			if actual != baseline || (err != nil) != tc.failure || (err != nil && err.Error() != baseErr.Error()) {
				t.Fatalf("original command changed: stdout equal=%v, error=%v / %v", actual == baseline, err, baseErr)
			}
			noticeExpected := tc.calls > 0 && tc.name != "structured error remains JSON"
			if called != tc.calls || (stderr.Len() > 0) != noticeExpected {
				t.Fatalf("check calls=%d, stderr=%q", called, stderr.String())
			}
			if noticeExpected && (!strings.Contains(stderr.String(), version+" → 99.1.0") || !strings.Contains(stderr.String(), "shimo-net update")) {
				t.Fatalf("incomplete notice %q", stderr.String())
			}
		})
	}
	t.Setenv("SHIMO_NET_NO_UPDATE_CHECK", "1")
	var stderr bytes.Buffer
	if err := runCLI(newApp([]string{"fav", "show", "missing"}), &stderr, func() string { t.Fatal("disabled check ran"); return "" }); err == nil || stderr.Len() != 0 {
		t.Fatalf("disabled command: %v, %q", err, stderr.String())
	}
}

func TestPhase4UpdateNoticeSourcesAndCache(t *testing.T) {
	asset, err := updateAssetName(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}
	for _, tc := range []struct {
		name, source, latest, reply, want string
		status                            int
		ttl                               time.Duration
	}{
		{"npm newer", "npm", "1.2.4", `{"version":"1.2.4"}`, "1.2.4", 200, updateNoticeCacheTTL},
		{"npm same", "npm", "1.2.3", `{"version":"1.2.3"}`, "", 200, updateNoticeCacheTTL},
		{"npm older", "npm", "1.2.2", `{"version":"1.2.2"}`, "", 200, updateNoticeCacheTTL},
		{"npm prerelease", "npm", "", `{"version":"1.2.4-rc.1"}`, "", 200, updateNoticeFailureTTL},
		{"npm unavailable", "npm", "", `{}`, "", 503, updateNoticeFailureTTL},
		{"github newer", "github", "1.2.4", `{"tag_name":"v1.2.4","assets":[{"name":"` + asset + `","browser_download_url":"https://github.com/shimo-office/office-suites/releases/download/v1.2.4/` + asset + `","digest":"sha256:` + strings.Repeat("a", 64) + `","size":1}]}`, "1.2.4", 200, updateNoticeCacheTTL},
		{"github prerelease", "github", "", `{"tag_name":"v1.2.4","prerelease":true}`, "", 200, updateNoticeFailureTTL},
		{"github network error", "github", "", "", "", 0, updateNoticeFailureTTL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "shimo-net")
			if tc.source == "npm" {
				binary = filepath.Join(dir, "binaries", "shimo-net")
				if err := os.Mkdir(filepath.Dir(binary), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"shimo-net-cli"}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(binary, []byte("original"), 0700); err != nil {
				t.Fatal(err)
			}
			requests := 0
			u := updateRuntime{current: "1.2.3", goos: runtime.GOOS, goarch: runtime.GOARCH, executable: func() (string, error) { return binary, nil },
				client: &http.Client{Transport: updateTestTransport(func(req *http.Request) (*http.Response, error) {
					requests++
					endpoint := updateReleaseURL
					if tc.source == "npm" {
						endpoint = updateNoticeNPMURL
					}
					if req.URL.String() != endpoint || req.Method != "GET" || req.Header.Get("Cookie") != "" || req.Header.Get("Authorization") != "" {
						t.Errorf("unexpected request %s %s", req.Method, req.URL)
					}
					if tc.status == 0 {
						return nil, errors.New("offline")
					}
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.reply)), Header: make(http.Header)}, nil
				})},
			}
			now := time.Unix(1796632337, 0)
			for _, elapsed := range []time.Duration{0, tc.ttl - time.Second, tc.ttl + time.Second} {
				if got := u.latestNoticeVersion(dir, now.Add(elapsed)); got != tc.want {
					t.Errorf("%v: latest = %q, want %q", elapsed, got, tc.want)
				}
			}
			if requests != 2 {
				t.Fatalf("requests=%d, want one refresh plus one after TTL", requests)
			}
			raw, err := os.ReadFile(binary)
			if err != nil || string(raw) != "original" {
				t.Fatalf("executable changed: %q, %v", raw, err)
			}
		})
	}
}
