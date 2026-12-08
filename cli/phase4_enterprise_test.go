package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPhase4EnterpriseQueries(t *testing.T) {
	t.Setenv("SHIMO_NET_COOKIE", "sid=synthetic")
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	const file = "abcdABCD1234"
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.Local).Unix()
	end := time.Date(2026, 12, 8, 0, 0, 0, 0, time.Local).Unix() - 1
	for _, tc := range []struct {
		name, path, query, response, want string
		args                              []string
	}{
		{"collaborators", "/files/" + file + "/collaborators", "includeAdmin=true&includeInherited=false", `{"roles":[{"name":"Tester","role":"editor"}],"admins":[]}`, `"editor"`, []string{"collaborators", "list", "https://files.test/docs/" + file}},
		{"collaborators filters", "/files/" + file + "/collaborators", "includeAdmin=false&includeInherited=true", `{"roles":[]}`, `"roles"`, []string{"collaborators", "list", file, "--include-inherited", "true", "--include-admin", "false"}},
		{"permissions", "/files/" + file + "/permissions", "", `{"permissions":{"canCopy":{"file_role":[{"targetId":60,"allow":true}]}}}`, `"canCopy"`, []string{"permissions", "get", file}},
		{"permission detail", "/files/role_applies/apply-23", "", `{"role":"editor","status":0,"applicant":{"id":12}}`, `"applicant"`, []string{"permission-requests", "show", "apply-23"}},
		{"handover", "/teams/handover/user/99381", "", `[{"guid":"` + file + `","type":"documentPro","name":"Example"}]`, "/docx/" + file, []string{"handover", "list", "--user", "99381"}},
		{"audit logs", "/teams/audits/logs", fmt.Sprintf("actionId=3020&endTimestamp=%d&lastId=7344285371849023489&limit=20&operatorId=99381&startTimestamp=%d&targetFileId=%s", end, start, file), `{"data":[{"id":7344286988530921473,"createdAt":1751014468,"operator":"Fixture"}],"nextUrl":"/api/v1/audits/logs?lastId=7344286988530921473"}`, `"id": 7344286988530921473`, []string{"audit-log", "list", "--from", "2026-12-07", "--to", "2026-12-07", "--limit", "20", "--last-id", "7344285371849023489", "--operator", "99381", "--action-id", "3020", "--file", file}},
		{"audit types", "/teams/audits/classification", "", `{"auditEvents":[{"id":"1","children":null}],"description":{"1":"Example"}}`, `"Example"`, []string{"audit-log", "types"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1"+tc.path || r.URL.RawQuery != tc.query || r.Header.Get("Cookie") != "sid=synthetic" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
				}
				fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()
			a := newApp(append(append([]string{"--json"}, tc.args...), "--no-browser"))
			a.Origin, a.evidence = srv.URL, &phase3EvidenceRun{}
			if err := a.Run(); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 || !strings.Contains(string(a.evidence.output), tc.want) {
				t.Fatalf("calls=%d output=%s", calls.Load(), a.evidence.output)
			}
		})
	}
}

func TestPhase4EnterpriseInputValidation(t *testing.T) {
	t.Setenv("SHIMO_NET_COOKIE", "sid=synthetic")
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid command reached transport: %s", r.URL.RequestURI())
	}))
	defer srv.Close()
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing guid", []string{"collaborators", "list"}},
		{"invalid folder as guid", []string{"permissions", "get", "Desktop"}},
		{"invalid boolean", []string{"collaborators", "list", "abcdABCD1234", "--include-admin", "maybe"}},
		{"unsafe segment", []string{"permission-requests", "show", ".."}},
		{"missing user", []string{"handover", "list"}},
		{"missing audit window", []string{"audit-log", "list", "--from", "2026-12-01"}},
		{"reversed audit window", []string{"audit-log", "list", "--from", "2026-12-03", "--to", "2026-12-01"}},
		{"invalid audit limit", []string{"audit-log", "list", "--from", "1", "--to", "3", "--limit", "0"}},
		{"audit filters on types", []string{"audit-log", "types", "--limit", "10"}},
		{"invalid oauth user", []string{"oauth", "token", "--profile", "missing.json", "--user", "u-1"}},
		{"callback with mixed options", []string{"upload", "callback", "--input", "test.json", "--to", "desktop"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newApp(append(tc.args, "--no-browser"))
			a.Origin = srv.URL
			var err *commandError
			if got := a.Run(); !errors.As(got, &err) || err.ExitCode != 2 {
				t.Fatalf("expected usage error, got %v", got)
			}
		})
	}
}

func TestPhase4AuditLogPermissions(t *testing.T) {
	t.Setenv("SHIMO_NET_COOKIE", "sid=synthetic")
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	oldClient := httpClient
	defer func() { httpClient = oldClient }()

	for _, tc := range []struct {
		name, origin, body, identity string
		status, identityStatus       int
		denied, checkIdentity        bool
	}{
		{"private forbidden", "https://private.example", `{}`, "", 403, 0, true, false},
		{"hosted member", "https://shimo.net", `{"code":2}`, `{"teamRole":"member"}`, 400, 200, true, true},
		{"hosted admin", "https://shimo.net", `{"code":2}`, `{"teamRole":"admin"}`, 400, 200, false, true},
		{"unknown role", "https://shimo.net", `{"code":2}`, `{}`, 400, 200, false, true},
		{"identity expired", "https://shimo.net", `{"code":2}`, `{}`, 400, 401, false, true},
		{"hosted unrelated rejection", "https://shimo.net", `{"code":3}`, "", 400, 0, false, false},
		{"private bad request", "https://private.example", `{"code":2}`, "", 400, 0, false, false},
		{"auth expired", "https://shimo.net", `{}`, "", 401, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var auditCalls, identityCalls int
			httpClient = &http.Client{Transport: phase3RoundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("Cookie") != "sid=synthetic" {
					t.Error("request missing current session")
				}
				switch r.URL.Path {
				case "/api/v1/teams/audits/logs":
					auditCalls++
					return phase3Response(tc.status, tc.body), nil
				case "/api/v1/users/me":
					identityCalls++
					return phase3Response(tc.identityStatus, tc.identity), nil
				default:
					t.Fatalf("unexpected path %s", r.URL.Path)
					return nil, nil
				}
			})}

			a := newApp([]string{"audit-log", "list", "--from", "1", "--to", "2", "--no-browser", "--json"})
			a.Origin = tc.origin
			output, err := issueCapture(t, a.Run)
			if auditCalls != 1 || (identityCalls == 1) != tc.checkIdentity || identityCalls > 1 {
				t.Fatalf("unexpected query counts: audit=%d identity=%d", auditCalls, identityCalls)
			}
			if !tc.denied {
				if err == nil || output != "" {
					t.Fatalf("expected ordinary query error, got %v / %q", err, output)
				}
				return
			}
			var result map[string]any
			if err != nil || json.Unmarshal([]byte(output), &result) != nil || result["permitted"] != false ||
				result["ok"] != true || result["code"] != "AUDIT_LOG_FORBIDDEN" || result["httpStatus"] != float64(tc.status) ||
				result["message"] != "当前账号没有查看企业操作日志的权限。" {
				t.Fatalf("expected explicit denial outcome, got %v / %q", err, output)
			}
			a.JSON = false
			output, err = issueCapture(t, a.Run)
			if err != nil || strings.TrimSpace(output) != result["message"] {
				t.Fatalf("expected readable denial, got %v / %q", err, output)
			}
		})
	}
}

func TestPhase4OAuthToken(t *testing.T) {
	t.Setenv("SHIMO_NET_COOKIE", "sid=synthetic")
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	const profileData = `{"client_id":"fixture-client","client_secret":"fixture-secret","api_key":"fixture-key"}`
	dir := t.TempDir()
	profile := filepath.Join(dir, "oauth.json")
	if err := os.WriteFile(profile, []byte(profileData), 0o600); err != nil {
		t.Fatal(err)
	}
	oldClient := httpClient
	defer func() { httpClient = oldClient }()
	for _, status := range []int{200, 400, 302} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/auth/oauth/token" || r.Header.Get("X-Weboffice-Api-Key") != "fixture-key" || r.Header.Get("Cookie") != "" {
					t.Error("unexpected OAuth request")
				}
				var data map[string]any
				decoder := json.NewDecoder(r.Body)
				decoder.UseNumber()
				err := decoder.Decode(&data)
				if err != nil || data["client_id"] != "fixture-client" || data["client_secret"] != "fixture-secret" || data["grant_type"] != "super_admin" || data["scope"] != "read" || data["user_id"] != json.Number("9007199254740993") {
					t.Error("unexpected OAuth request body")
				}
				w.Header().Set("Location", "https://other.example.test")
				w.WriteHeader(status)
				fmt.Fprint(w, `{"access_token":"fixture-token","refresh_token":"fixture-refresh","token_type":"bearer","scope":"read","expires_in":3153600000}`)
			}))
			defer srv.Close()
			httpClient = srv.Client()
			out := filepath.Join(dir, fmt.Sprintf("token-%d.json", status))
			a := newApp([]string{"oauth", "token", "--profile", profile, "--user", "9007199254740993", "--out", out, "--json", "--no-browser"})
			a.Origin, a.evidence = srv.URL, &phase3EvidenceRun{}
			err := a.Run()
			if calls.Load() != 1 {
				t.Fatalf("calls=%d", calls.Load())
			}
			if status != 200 {
				if err == nil || strings.Contains(err.Error(), "fixture-") {
					t.Fatalf("expected safe HTTP error, got %v", err)
				}
				if _, statErr := os.Stat(out); !errors.Is(statErr, os.ErrNotExist) {
					t.Fatalf("unexpected output after failure: %v", statErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			payload, err := os.ReadFile(out)
			if err != nil || !strings.Contains(string(payload), "fixture-token") || !strings.Contains(string(payload), "fixture-refresh") {
				t.Fatal("explicit output file lacks token data")
			}
			output := string(a.evidence.output)
			if strings.Contains(output, "fixture-") || !strings.Contains(output, "3153600000") {
				t.Fatal("expected only token metadata on stdout")
			}
			if err := a.Run(); err == nil || calls.Load() != 1 {
				t.Fatal("existing output file allowed another issuance request")
			}
		})
	}
}

func TestPhase4UploadCallback(t *testing.T) {
	t.Setenv("SHIMO_NET_COOKIE", "sid=synthetic")
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	for _, tc := range []struct {
		size     string
		response string
		status   int
		valid    bool
	}{
		{"1440", `{}`, http.StatusOK, true},
		{`"1440"`, `{"token":"fixture-signature"}`, http.StatusOK, true},
		{"0", `{"token":"fixture-signature"}`, http.StatusInternalServerError, true},
		{"18", "<html>登录</html>", http.StatusOK, true},
		{"19", `{"code":7,"msg":"invalid fixture-signature"}`, http.StatusOK, true},
		{"null", "", 0, false},
		{"-1", "", 0, false},
	} {
		t.Run(tc.size, func(t *testing.T) {
			input := filepath.Join(t.TempDir(), "callback.json")
			if err := os.WriteFile(input, []byte(`{"key":"src/fixture","bucket":"svc-drive","token":"fixture-signature","size":`+tc.size+`}`), 0o600); err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/files/upload/post_policy/callback/s3" || r.Header.Get("Cookie") != "sid=synthetic" {
					t.Error("unexpected callback request")
				}
				var data map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&data); err != nil || string(data["size"]) != tc.size || string(data["token"]) != `"fixture-signature"` {
					t.Error("unexpected callback body")
				}
				if !tc.valid {
					t.Error("invalid input reached server")
					http.Error(w, "bad input", http.StatusBadRequest)
					return
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.response)
			}))
			defer srv.Close()
			a := newApp([]string{"upload", "callback", "--input", input, "--json", "--no-browser"})
			a.Origin, a.evidence = srv.URL, &phase3EvidenceRun{}
			err := a.Run()
			if !tc.valid {
				if err == nil || calls.Load() != 0 {
					t.Fatalf("expected validation error, got %v / %d calls", err, calls.Load())
				}
				return
			}
			if calls.Load() != 1 {
				t.Fatalf("calls=%d", calls.Load())
			}
			if tc.status == http.StatusOK && json.Valid([]byte(tc.response)) && tc.size != "19" {
				if err != nil || !strings.Contains(string(a.evidence.output), `"ok": true`) || strings.Contains(string(a.evidence.output), "fixture-signature") {
					t.Fatalf("unexpected callback result: %v", err)
				}
			} else {
				var detail *commandError
				if !errors.As(err, &detail) || !detail.NoReplay || strings.Contains(detail.Error(), "fixture-signature") {
					t.Fatalf("callback failure lacks safe status: %v", err)
				}
			}
		})
	}
}
