package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestPhase4SearchWire(t *testing.T) {
	const guid = "space12345678901"
	want := map[string]any{
		"keyword": "交付", "fileType": float64(-4), "category": "created",
		"createdBy": "18,19", "createdAtBegin": "2026-12-01", "createdAtEnd": "2026-12-07",
		"searchFields": "name", "desktop": true, "spaceGuids": []any{guid},
		"ancestorGuids": []any{"folder1234567890"}, "size": float64(2), "offset": float64(2), "params": "cursor/+=",
	}
	releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
		var got map[string]any
		err := json.NewDecoder(r.Body).Decode(&got)
		if err != nil || r.Method != "POST" || r.URL.Path != "/api/v1/search/files" || !reflect.DeepEqual(got, want) {
			t.Errorf("unexpected search request: %s %s %v (%v)", r.Method, r.URL, got, err)
		}
		return phase3Response(200, `{"next":"next+/=","results":[{"source":{"guid":"file123456789012","name":"交付表","type":"spreadsheet","userId":18,"createdAt":"2026-12-02"},"url":"/sheets/file123456789012"}]}`), nil
	})
	got := releaseRun(t, "search", "交付", "--file-type", "sheet", "--category", "created", "--created-by", "18,19",
		"--created-from", "2026-12-01", "--created-to", "2026-12-07", "--search-fields", "name", "--desktop",
		"--space", guid, "--folder", "folder1234567890", "--limit", "2", "--offset", "2", "--params", "cursor/+=")
	if got["next"] != "next+/=" || got["count"] != float64(1) {
		t.Fatalf("unexpected search response: %v", got)
	}
	file := asMap(asSlice(got["results"])[0])
	if file["url"] != "https://release.invalid/sheets/file123456789012" || file["userId"] != float64(18) || file["createdAt"] != "2026-12-02" {
		t.Fatalf("unexpected search file: %v", file)
	}
}

func TestPhase4FileListScopes(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		raw  string
	}{
		{"shared", []string{"--type", "shared", "--file-type", "sheet", "--limit", "20"}, "FileType=-4&limit=20&type=shared"},
		{"recent", []string{"--type", "used", "--last-timestamp", "1796632337123"}, "lastTimestamp=1796632337123&type=used"},
		{"tag", []string{"--type", "fileTag", "--tag-id", "tag+1", "--tag-type", "2"}, "tagId=tag%2B1&tagType=2&type=fileTag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || r.URL.Path != "/api/v1/files" || r.URL.RawQuery != tc.raw {
					t.Errorf("unexpected list request %s %s", r.Method, r.URL)
				}
				return phase3Response(200, `{"list":[{"guid":"file123456789012","type":"spreadsheet","name":"交付表","lastUsedAt":1796632000000,"password":"omit-me"}],"nextURL":{"lastTimestamp":"1796632000000"}}`), nil
			})
			got := releaseRun(t, append([]string{"ls"}, tc.args...)...)
			if got["count"] != float64(1) || got["nextLastTimestamp"] != "1796632000000" {
				t.Fatalf("unexpected list result %v", got)
			}
			file := asMap(asSlice(got["files"])[0])
			if file["password"] != nil || file["lastUsedAt"] != float64(1796632000000) {
				t.Fatalf("unexpected file output %v", file)
			}
		})
	}
}

func TestPhase4DiscoveryRejectsInvalidInputs(t *testing.T) {
	for _, args := range [][]string{
		{"search", "x", "--file-type", "invalid"}, {"search", "x", "--offset", "-1"},
		{"search", "x", "--created-from", "2026-12-08", "--created-to", "2026-12-07"},
		{"ls", "desktop", "--type", "used"}, {"ls", "--type", "fileTag"}, {"ls", "--tag-type", "3", "--tag-id", "x"},
		{"ls", "--type", "shared", "--last-timestamp", "-1"},
	} {
		a := newApp(args)
		if err := a.Run(); err == nil {
			t.Errorf("expected usage error for %v", args)
		}
	}
}

func TestPhase4HostedDiscoveryWire(t *testing.T) {
	issueFileTransport(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/api/v1/search/files":
			var got map[string]any
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if got["fileType"] != "spreadsheet" || got["size"] != float64(1) ||
				!strings.HasPrefix(str(got, "createdAtBegin"), "2026-12-07T00:00:00") ||
				!strings.HasPrefix(str(got, "createdAtEnd"), "2026-12-07T23:59:59") {
				t.Errorf("unexpected hosted search wire: %v", got)
			}
			return phase3Response(200, `{"results":[{"source":{"guid":"abcd1234"}},{"source":{"guid":"efgh1234"}}],"next":"n"}`), nil
		case "/api/v1/files":
			if r.URL.Query().Get("fileType") != "-4" || r.URL.Query().Has("FileType") {
				t.Errorf("unexpected hosted list wire: %s", r.URL)
			}
			return phase3Response(200, `{"list":[]}`), nil
		default:
			t.Fatalf("unexpected route %s", r.URL)
			return nil, nil
		}
	})
	got := releaseRun(t, "search", "交付", "--file-type", "sheet", "--page-size", "1", "--created-from", "2026-12-07", "--created-to", "2026-12-07")
	if got["count"] != float64(2) || got["next"] != "n" || got["truncated"] != false {
		t.Errorf("server page lost rows: %v", got)
	}
	releaseRun(t, "ls", "--type", "shared", "--file-type", "sheet")
}

func TestPhase4ScopedListRetainsWholeServerPage(t *testing.T) {
	releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("limit") != "1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		return phase3Response(200, `{"list":[{"guid":"abcd1234"},{"guid":"efgh1234"}],"nextURL":{"lastTimestamp":"1000"}}`), nil
	})
	result := releaseRun(t, "ls", "--type", "shared", "--limit", "1")
	if result["count"] != float64(2) || result["nextLastTimestamp"] != "1000" {
		t.Fatalf("server page lost files: %v", result)
	}
}
