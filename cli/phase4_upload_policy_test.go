package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPhase4UploadPolicyLifecycle(t *testing.T) {
	for _, self := range []bool{true, false} {
		t.Run(fmt.Sprint(self), func(t *testing.T) {
			t.Setenv("SHIMO_NET_COOKIE", "sid=fixture")
			dir := t.TempDir()
			file := filepath.Join(dir, "报告.txt")
			policy := filepath.Join(dir, "policy.json")
			os.WriteFile(file, []byte("upload fixture"), 0600)
			calls := []string{}
			var origin string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.URL.Path)
				switch r.URL.Path {
				case "/api/v1/files/upload/post_policy":
					if r.Method != "POST" || r.Header.Get("Cookie") != "sid=fixture" || r.Header.Get("x-file-size") != "14" || r.Header.Get("x-file-parent-guid") != "Desktop" || r.URL.Query().Get("encodedFileName") != "报告.txt" {
						t.Errorf("bad policy request: %v %v", r.URL, r.Header)
					}
					json.NewEncoder(w).Encode(map[string]any{"guid": "fixtureguid", "uploadUrl": map[string]any{"url": origin + "/storage", "formData": map[string]string{"key": "src/fixtureguid", "policy": "fixture-secret"}}, "selfCallback": map[string]any{"enable": self, "path": origin + "/api/v1/files/upload/post_policy/callback/s3", "contentType": "application/json", "body": map[string]any{"key": "src/fixtureguid", "bucket": "fixture-bucket", "token": "fixture-token"}}})
				case "/storage":
					if r.ContentLength <= 0 {
						t.Error("storage requires Content-Length, chunked uploads unsupported")
					}
					if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
						t.Error("session leaked to storage")
					}
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Fatal(err)
					}
					if r.FormValue("policy") != "fixture-secret" || r.FormValue("key") != "src/fixtureguid" {
						t.Error("missing form fields")
					}
					f, head, err := r.FormFile("file")
					if err != nil {
						t.Fatal(err)
					}
					defer f.Close()
					if head.Filename != "报告.txt" || head.Size != 14 {
						t.Error("wrong file")
					}
					w.WriteHeader(204)
				case "/api/v1/files/upload/post_policy/callback/s3":
					if !self || r.Header.Get("Cookie") != "sid=fixture" {
						t.Error("unexpected callback")
					}
					var body map[string]any
					json.NewDecoder(r.Body).Decode(&body)
					if str(body, "token") != "fixture-token" || str(body, "size") != "14" {
						t.Errorf("bad callback: %v", body)
					}
					fmt.Fprint(w, `{"guid":"registeredguid"}`)
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			origin = srv.URL
			run := func(args ...string) (*App, error) {
				a := newApp(append(args, "--json", "--no-browser"))
				a.Origin = origin
				a.evidence = &phase3EvidenceRun{}
				return a, a.Run()
			}
			a, err := run("upload", "post-policy", file, "--to", "desktop", "--out", policy)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(a.evidence.output), "fixture-secret") || strings.Contains(string(a.evidence.output), "fixture-token") {
				t.Fatal("secret output")
			}
			stat, err := os.Stat(policy)
			if err != nil || (runtime.GOOS != "windows" && stat.Mode().Perm()&0077 != 0) {
				t.Fatal("unsafe policy permissions")
			}
			_, err = run("upload", "post-policy", file, "--to", "desktop", "--out", policy)
			if err == nil || len(calls) != 1 {
				t.Fatal("existing output issued another policy")
			}
			a, err = run("upload", "send", file, "--policy", policy)
			if err != nil {
				t.Fatal(err)
			}
			if self && !strings.Contains(string(a.evidence.output), "registeredguid") {
				t.Fatal("missing registered file GUID")
			}
			if strings.Contains(string(a.evidence.output), "fixture-token") {
				t.Fatal("token output")
			}
			want := 2
			if self {
				want = 3
			}
			if len(calls) != want {
				t.Fatalf("calls %v", calls)
			}
			_, err = run("upload", "send", file, "--policy", policy)
			if err == nil || len(calls) != want {
				t.Fatal("upload replayed")
			}
		})
	}
}

func TestPhase4UploadPolicyValidation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "test.txt")
	os.WriteFile(file, []byte("fixture"), 0600)
	p := phase4PostPolicy{Origin: "https://example.test", Name: "test.txt", Size: 7, Guid: "fixtureguid"}
	p.UploadURL.URL = "https://storage.example.test/upload"
	p.UploadURL.FormData = map[string]string{"key": "src/fixtureguid"}
	for _, tc := range []struct {
		name   string
		change func(*phase4PostPolicy)
	}{
		{"no-guid", func(p *phase4PostPolicy) { p.Guid = "" }},
		{"no-form", func(p *phase4PostPolicy) { p.UploadURL.FormData = nil }},
		{"file-field", func(p *phase4PostPolicy) { p.UploadURL.FormData = map[string]string{"file": "wrong"} }},
		{"invalid-url", func(p *phase4PostPolicy) { p.UploadURL.URL = ":bad" }},
		{"unsafe-url", func(p *phase4PostPolicy) { p.UploadURL.URL = "file:///tmp/object" }},
		{"userinfo", func(p *phase4PostPolicy) { p.UploadURL.URL = "https://user:pass@storage.example.test/" }},
		{"bad-callback", func(p *phase4PostPolicy) {
			p.SelfCallback.Enable = true
			p.SelfCallback.Path = "https://evil.example/api/v1/files/upload/post_policy/callback/s3"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := p
			tc.change(&q)
			if validatePostPolicy(&q) == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
	for _, name := range []string{"missing", "empty", "directory"} {
		path := filepath.Join(dir, name)
		if name == "empty" {
			os.WriteFile(path, nil, 0600)
		}
		if name == "directory" {
			os.Mkdir(path, 0700)
		}
		if f, _, _, err := openPolicyUploadFile(path); err == nil {
			f.Close()
			t.Errorf("accepted %s", name)
		}
	}
	for _, args := range [][]string{
		{"upload", "post-policy"}, {"upload", "post-policy", file, "--to", "desktop"},
		{"upload", "post-policy", file, "--to", "desktop", "--out", filepath.Join(dir, "x.json"), "--input", "bad"},
		{"upload", "send"}, {"upload", "send", file, "--policy", filepath.Join(dir, "missing.json")},
		{"upload", file, "--out", filepath.Join(dir, "x.json")}, {"upload", file, "--policy", "x"},
	} {
		a := newApp(append(args, "--json", "--no-browser"))
		a.Origin = p.Origin
		if err := a.Run(); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	policy := filepath.Join(dir, "policy.json")
	data, _ := json.Marshal(p)
	os.WriteFile(policy, data, 0600)
	for _, origin := range []string{"https://other.test", p.Origin} {
		a := newApp([]string{"upload", "send", file, "--policy", policy, "--json", "--no-browser"})
		a.Origin = origin
		if err := a.Run(); err == nil {
			t.Fatal("origin/hash mismatch accepted")
		}
	}
}

func TestPhase4UploadPolicyFailures(t *testing.T) {
	for _, stage := range []string{"policy-http", "policy-json", "policy-incomplete", "storage-http", "storage-redirect", "callback-http", "callback-code"} {
		t.Run(stage, func(t *testing.T) {
			t.Setenv("SHIMO_NET_COOKIE", "sid=fixture")
			dir := t.TempDir()
			file := filepath.Join(dir, "test.txt")
			policy := filepath.Join(dir, "policy.json")
			os.WriteFile(file, []byte("fixture"), 0600)
			var origin string
			storageCalls, callbackCalls := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/files/upload/post_policy":
					if stage == "policy-http" {
						http.Error(w, "fixture-secret", 500)
						return
					}
					if stage == "policy-json" {
						fmt.Fprint(w, "<html>fixture-secret")
						return
					}
					if stage == "policy-incomplete" {
						fmt.Fprint(w, `{"guid":"registeredguid"}`)
						return
					}
					fmt.Fprintf(w, `{"guid":"fixtureguid","uploadUrl":{"url":%q,"formData":{"key":"src/fixtureguid"}},"selfCallback":{"enable":true,"path":%q,"contentType":"application/json","body":{"key":"src/fixtureguid","bucket":"bucket","token":"fixture-secret"}}}`, origin+"/storage", uploadCallbackPath)
				case "/storage":
					storageCalls++
					io.Copy(io.Discard, r.Body)
					if stage == "storage-http" {
						http.Error(w, "fixture-secret", 500)
						return
					}
					if stage == "storage-redirect" {
						http.Redirect(w, r, origin+"/unexpected", 307)
						return
					}
					w.WriteHeader(204)
				case uploadCallbackPath:
					callbackCalls++
					if stage == "callback-http" {
						http.Error(w, "fixture-secret", 500)
						return
					}
					fmt.Fprint(w, `{"status":1,"message":"fixture-secret"}`)
				default:
					t.Errorf("redirect followed or unexpected request: %s", r.URL.Path)
				}
			}))
			defer srv.Close()
			origin = srv.URL
			run := func(args ...string) error {
				a := newApp(append(args, "--json", "--no-browser"))
				a.Origin = origin
				a.evidence = &phase3EvidenceRun{}
				return a.Run()
			}
			err := run("upload", "post-policy", file, "--to", "desktop", "--out", policy)
			if strings.HasPrefix(stage, "policy-") {
				if err == nil {
					t.Fatal("bad policy accepted")
				}
				if _, statErr := os.Stat(policy); !os.IsNotExist(statErr) {
					t.Fatal("invalid policy retained")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				err = run("upload", "send", file, "--policy", policy)
				if err == nil {
					t.Fatal("failed upload accepted")
				}
				if storageCalls != 1 || (strings.HasPrefix(stage, "storage-") && callbackCalls != 0) {
					t.Fatalf("wrong sequence %d %d", storageCalls, callbackCalls)
				}
			}
			var detail *commandError
			if !errors.As(err, &detail) || !detail.NoReplay || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatalf("unsafe error: %v", err)
			}
		})
	}
}
