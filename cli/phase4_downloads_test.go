package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPhase4TableExport(t *testing.T) {
	fixture, err := os.ReadFile("examples/接口验证.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	workbook := string(fixture)
	for _, scenario := range []string{"xlsx", "invalid-workbook", "business-error", "download-error", "wrong-type"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			existing := filepath.Join(dir, "台账.xlsx")
			if err := os.WriteFile(existing, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			exportCalls, fetchCalls := 0, 0
			issueFileTransport(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/files/recordbase":
					if scenario == "wrong-type" {
						return phase3Response(200, `{"name":"台账","type":"spreadsheet"}`), nil
					}
					return phase3Response(200, `{"name":"台账","type":"table"}`), nil
				case "/api/v1/files/export/table/recordbase":
					exportCalls++
					if r.Method != http.MethodPost || r.Body != nil {
						t.Errorf("unexpected export request %s, body=%v", r.Method, r.Body != nil)
					}
					if scenario == "business-error" {
						return phase3Response(200, `{"status":2,"message":"private details","downloadUrl":"https://example.invalid/table?sig=export-secret"}`), nil
					}
					return phase3Response(200, `{"status":0,"downloadUrl":"https://example.invalid/table?sig=export-secret"}`), nil
				case "/table":
					fetchCalls++
					if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
						t.Error("credential reached the artifact host")
					}
					if scenario == "invalid-workbook" {
						return phase3Response(200, "not an XLSX"), nil
					}
					if scenario == "download-error" {
						return nil, errors.New(r.URL.String())
					}
					return phase3Response(200, workbook), nil
				}
				return nil, errors.New("unexpected request " + r.URL.Path)
			})
			t.Setenv("SHIMO_NET_ORIGIN", "https://private.invalid")
			raw, err := issueCapture(t, newApp([]string{"table", "export", "recordbase", "--out", dir, "--json"}).Run)
			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if b, readErr := os.ReadFile(existing); readErr != nil || string(b) != "keep" {
				t.Fatalf("prior download changed: %q, %v", b, readErr)
			}
			if scenario != "xlsx" {
				if err == nil || strings.Contains(raw+err.Error(), "export-secret") || len(entries) != 1 {
					t.Fatalf("wrong failure or leaked details/artifact: %v %q %v", err, raw, entries)
				}
				wantExport, wantFetch := 1, 1
				switch scenario {
				case "wrong-type":
					wantExport, wantFetch = 0, 0
				case "business-error":
					wantFetch = 0
				}
				if exportCalls != wantExport || fetchCalls != wantFetch {
					t.Fatalf("unexpected calls: export=%d fetch=%d", exportCalls, fetchCalls)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var out map[string]any
			if err = json.Unmarshal([]byte(raw), &out); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(str(out, "file"))
			if err != nil || string(data) != workbook || out["verified"] != true ||
				out["exportType"] != "xlsx" || out["verificationScope"] != "package-structure" ||
				filepath.Base(str(out, "file")) != "台账 (2).xlsx" || exportCalls != 1 || fetchCalls != 1 {
				t.Fatalf("wrong export evidence: %v %s", err, raw)
			}
		})
	}
}

func TestPhase4TableExportSDK(t *testing.T) {
	entries := artifactWorkbookEntries(`<worksheet xmlns="` + artifactSheetNS + `"><sheetData><row r="1"><c r="A1"><v>42</v></c></row></sheetData></worksheet>`)
	delete(entries, "xl/styles.xml")
	workbook, err := os.ReadFile(artifactTestZip(t, entries))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name             string
		createStatus     int
		create, progress string
		polls, downloads int
	}{
		{"success", 200, `{"status":0,"data":{"taskId":"job-from-create"}}`, `{"status":0,"data":{"progress":100,"downloadUrl":"https://download.invalid/table?token=artifact-secret"}}`, 2, 1},
		{"missing-task", 200, `{"status":0,"data":{}}`, "", 0, 0},
		{"create-rejected", 200, `{"status":9,"data":{"taskId":"job-from-create"}}`, "", 0, 0},
		{"progress-rejected", 200, `{"status":0,"data":{"taskId":"job-from-create"}}`, `{"status":3,"data":{"progress":100,"downloadUrl":"https://download.invalid/table?token=artifact-secret"}}`, 2, 0},
		{"missing-url", 200, `{"status":0,"data":{"taskId":"job-from-create"}}`, `{"status":0,"data":{"progress":100}}`, 2, 0},
		{"sdk-404", 404, `{}`, "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			creations, polls, downloads := 0, 0, 0
			issueFileTransport(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/files/recordbase":
					return phase3Response(200, `{"name":"台账","type":"table"}`), nil
				case "/tables/recordbase":
					return phase3Response(200, editorReadRuntimeFixture), nil
				case "/sdk/v2/api/files/v1/export/recordbase":
					creations++
					assertTableExportSDKRequest(t, r, map[string]any{
						"fileGuid": "recordbase", "target": "table", "type": "xlsx", "isMotable": true, "flag": "new",
					})
					return phase3Response(tc.createStatus, tc.create), nil
				case "/sdk/v2/api/files/v1/export/progress":
					polls++
					assertTableExportSDKRequest(t, r, map[string]any{"taskId": "job-from-create"})
					if polls == 1 {
						return phase3Response(200, `{"status":0,"data":{"progress":40}}`), nil
					}
					return phase3Response(200, tc.progress), nil
				case "/table":
					downloads++
					for _, key := range []string{"Cookie", "Authorization", "X-Weboffice-Token", "X-Weboffice-Signature"} {
						if r.Header.Get(key) != "" {
							t.Errorf("%s reached the artifact host", key)
						}
					}
					return phase3Response(200, string(workbook)), nil
				}
				return nil, errors.New("unexpected request " + r.URL.Path)
			})
			out := t.TempDir()
			raw, err := issueCapture(t, newApp([]string{"table", "export", "https://shimo.net/tables/recordbase", "--out", out, "--json"}).Run)
			if creations != 1 || polls != tc.polls || downloads != tc.downloads {
				t.Fatalf("wrong request counts: creations=%d polls=%d downloads=%d: %v", creations, polls, downloads, err)
			}
			if tc.downloads == 0 {
				if err == nil || strings.Contains(err.Error()+raw, "artifact-secret") {
					t.Fatalf("expected a safe export failure: %q, %v", raw, err)
				}
				return
			}
			if err != nil || !strings.Contains(raw, `"verified": true`) || strings.Contains(raw, "artifact-secret") {
				t.Fatalf("expected a verified workbook without credentials: %q, %v", raw, err)
			}
		})
	}
}

func assertTableExportSDKRequest(t *testing.T, r *http.Request, expected map[string]any) {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Host != "shimo.net" || r.Header.Get("Cookie") == "" {
		t.Errorf("request must be an authenticated same-origin POST: %s %s", r.Method, r.URL.Host)
	}
	if r.Header.Get("X-Weboffice-Token") != "synthetic-token" || r.Header.Get("X-Weboffice-Signature") != "synthetic-signature" ||
		r.Header.Get("Referer") != "https://shimo.net/tables/recordbase" {
		t.Error("SDK request must use the current editor session and referer")
	}
	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !reflect.DeepEqual(expected, body) {
		t.Errorf("wrong request body: %v (%v)", body, err)
	}
}

func TestPhase4GetWriteToRecent(t *testing.T) {
	for _, scenario := range []struct{ name, flag, value string }{
		{"on", "--write-to-recent", "true"},
		{"off", "--write-to-recent=false", "false"},
		{"redirect", "--write-to-recent=true", "true"},
		{"no-replay", "--write-to-recent", "true"},
		{"no-fallback", "--write-to-recent", "true"},
		{"invalid", "--write-to-recent=maybe", ""},
		{"extra-argument", "--write-to-recent", ""},
		{"online", "--write-to-recent", ""},
		{"legacy-default", "", ""},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			downloads, metadata := 0, 0
			issueFileTransport(t, func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/api/v1/files/abcdefgh":
					metadata++
					if scenario.name == "online" {
						return phase3Response(200, `{"guid":"abcdefgh","name":"在线","type":"document"}`), nil
					}
					return phase3Response(200, `{"guid":"abcdefgh","name":"附件.txt","isCloudFile":true}`), nil
				case "/api/v1/files/abcdefgh/download":
					downloads++
					assertPhase4RecentRequest(t, r, scenario.value)
					if scenario.name == "no-replay" {
						return phase3Response(401, `{}`), nil
					}
					if scenario.name == "no-fallback" {
						return phase3Response(200, `{}`), nil
					}
					if scenario.name == "redirect" {
						resp := phase3Response(302, `{}`)
						resp.Header.Set("Location", "/attachment.txt")
						return resp, nil
					}
					return phase3Response(200, `{"resourceURL":"https://download.invalid/attachment.txt"}`), nil
				case "/attachment.txt":
					return phase3Response(200, "活动物料"), nil
				}
				return nil, errors.New("unexpected request " + r.URL.Path)
			})
			args := []string{"get", "abcdefgh", "--out", t.TempDir(), "--json"}
			if scenario.flag != "" {
				args = append(args, scenario.flag)
			}
			if scenario.name == "no-replay" {
				args = append(args, "--relogin")
			}
			if scenario.name == "extra-argument" {
				args = append(args, "unexpected")
			}
			out, err := issueCapture(t, newApp(args).Run)
			switch scenario.name {
			case "invalid", "online", "extra-argument":
				if err == nil || downloads != 0 || (scenario.name != "online" && metadata != 0) {
					t.Fatalf("invalid operation proceeded: %v, metadata=%d downloads=%d", err, metadata, downloads)
				}
			case "no-replay":
				var commandErr *commandError
				if !errors.As(err, &commandErr) || !commandErr.NoReplay || downloads != 1 {
					t.Fatalf("download may have replayed: %v, downloads=%d", err, downloads)
				}
			case "no-fallback":
				if err == nil || downloads != 1 {
					t.Fatalf("download fell back to another request: %v, downloads=%d", err, downloads)
				}
			default:
				if err != nil || downloads != 1 {
					t.Fatalf("download failed: %v, downloads=%d", err, downloads)
				}
				var result map[string]any
				if err := json.Unmarshal([]byte(out), &result); err != nil {
					t.Fatal(err)
				}
				if str(result, "writeToRecentRequested") != scenario.value {
					t.Fatalf("incorrect recent-history metadata: %s", out)
				}
			}
		})
	}
}

func TestPhase4PullWriteToRecent(t *testing.T) {
	downloads := 0
	issueFileTransport(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/files":
			return phase3Response(200, `{"list":[{"guid":"cloud0001","name":"附件.txt","isCloudFile":true},{"guid":"folder0001","name":"目录","isFolder":true}]}`), nil
		case "/api/v1/files/cloud0001/download":
			downloads++
			assertPhase4RecentRequest(t, r, "false")
			return phase3Response(200, `{"resourceURL":"https://download.invalid/attachment.txt"}`), nil
		case "/attachment.txt":
			return phase3Response(200, "物料"), nil
		}
		return nil, errors.New("unexpected request " + r.URL.Path)
	})
	out, err := issueCapture(t, newApp([]string{"pull", "desktop", "--write-to-recent=false", "--out", t.TempDir(), "--json"}).Run)
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	manifest := issue2ReadManifest(t, str(result, "manifest"))
	if downloads != 1 || str(manifest, "writeToRecentRequested") != "false" ||
		str(manifest, "writeToRecentScope") != "cloud-files" || num(manifest, "skipped") != 1 || num(manifest, "downloaded") != 1 {
		t.Fatalf("wrong recent-history control: %s", out)
	}
}

func assertPhase4RecentRequest(t *testing.T, req *http.Request, value string) {
	t.Helper()
	if req.Method != http.MethodGet || req.URL.Query().Get("requestResourceURL") != "true" ||
		req.URL.Query().Get("writeToRecent") != value {
		t.Errorf("unexpected download request: %s %s", req.Method, req.URL.Path)
	}
	if value == "" {
		if req.Body != nil {
			t.Error("legacy download sent a new body")
		}
		return
	}
	reader, err := req.MultipartReader()
	if err != nil {
		t.Fatal(err)
	}
	fields := map[string]string{}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		fields[part.FormName()] = string(b)
	}
	if fields["requestResourceURL"] != "true" || fields["writeToRecent"] != value {
		t.Errorf("wrong multipart fields: %v", fields)
	}
}
