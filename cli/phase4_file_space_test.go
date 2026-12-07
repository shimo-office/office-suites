package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPhase4FileSpaceContract(t *testing.T) {
	type request struct {
		method, uri, body string
		status            int
		result            string
	}
	for _, tc := range []struct {
		name  string
		args  []string
		wire  []request
		check []string
	}{
		{
			name: "01 copy",
			args: []string{"copy", "source001", "https://release.invalid/sheets/source002", "--to", "folder001"},
			wire: []request{
				{"GET", "/api/v1/files/source001", "", 200, `{"name":"交付文档"}`},
				{"GET", "/api/v1/files/source002", "", 200, `{"name":"发布台账"}`},
				{"POST", "/api/v1/files/batch_copy", `{"files":[{"guid":"source001","name":"交付文档 副本"},{"guid":"source002","name":"发布台账 副本"}],"folder":"folder001"}`, 200,
					`[{"guid":"copy00001","name":"交付文档 副本","url":"/docs/copy00001"},{"guid":"copy00002","name":"发布台账 副本","url":"/sheets/copy00002"}]`},
			},
			check: []string{`"count": 2`, `"parentGuid": "folder001"`, `https://release.invalid/docs/copy00001`, `https://release.invalid/sheets/copy00002`},
		},
		{
			name: "02 move",
			args: []string{"move", "source001", "source002", "--to", "folder001"},
			wire: []request{
				{"POST", "/api/v1/files/move_batch", `{"entries":[{"fileGuid":"source001","to":"folder001"},{"fileGuid":"source002","to":"folder001"}]}`, 204, ""},
			},
			check: []string{`"count": 2`, `"parentGuid": "folder001"`, `"source001"`, `"source002"`},
		},
		{
			name:  "03 star list",
			args:  []string{"star", "list"},
			wire:  []request{{"GET", "/api/v1/files/starred", "", 200, `[{"guid":"source001","name":"武汉初心","url":"/docs/source001","starred":true}]`}},
			check: []string{`"count": 1`, `"name": "武汉初心"`, `https://release.invalid/docs/source001`},
		},
		{
			name:  "03 star list filtered",
			args:  []string{"star", "list", "--file-type", "sheet"},
			wire:  []request{{"GET", "/api/v1/files/starred", `{"fileType":"spreadsheet"}`, 200, `[]`}},
			check: []string{`"count": 0`, `"files": []`},
		},
		{
			name:  "04 star add",
			args:  []string{"star", "add", "source001"},
			wire:  []request{{"PUT", "/api/v1/files/source001/star", "", 204, ""}},
			check: []string{`"guid": "source001"`, `"starred": true`},
		},
		{
			name:  "05 star remove",
			args:  []string{"star", "remove", "source001"},
			wire:  []request{{"DELETE", "/api/v1/files/source001/star", "", 200, "{}"}},
			check: []string{`"guid": "source001"`, `"starred": false`},
		},
		{
			name: "06 quick access list",
			args: []string{"quick-access", "list"},
			wire: []request{{"GET", "/api/v1/files/desktop_shortcuts?page=-1", "", 200,
				`{"count":1,"page":1,"pageCount":1,"pageSize":1,"rows":[{"fileId":501,"file":{"guid":"folder001","name":"发布物料","url":"/folder/folder001"}}]}`}},
			check: []string{`"count": 1`, `"name": "发布物料"`, `https://release.invalid/folder/folder001`},
		},
		{
			name: "06 quick access page and type",
			args: []string{"quick-access", "list", "--page", "2", "--file-type", "-11"},
			wire: []request{{"GET", "/api/v1/files/desktop_shortcuts?fileType=-11&page=2", "", 200,
				`{"count":12,"page":2,"pageCount":3,"pageSize":5,"rows":[{"fileId":601,"file":{"guid":"table001","name":"发布台账","type":"table","url":"/tables/table001"}}]}`}},
			check: []string{`"count": 1`, `"total": 12`, `"page": 2`, `"pageCount": 3`, `https://release.invalid/tables/table001`},
		},
		{
			name:  "07 quick access add",
			args:  []string{"quick-access", "add", "folder001"},
			wire:  []request{{"POST", "/api/v1/files/folder001/desktop_shortcuts", "", 204, ""}},
			check: []string{`"guid": "folder001"`, `"quickAccess": true`},
		},
		{
			name:  "08 quick access remove",
			args:  []string{"quick-access", "remove", "folder001"},
			wire:  []request{{"DELETE", "/api/v1/files/folder001/desktop_shortcuts/verbose", "", 200, "{}"}},
			check: []string{`"guid": "folder001"`, `"quickAccess": false`},
		},
		{
			name:  "09 spaces create",
			args:  []string{"spaces", "create", "武汉初心"},
			wire:  []request{{"POST", "/api/v1/files/spaces", `{"name":"武汉初心"}`, 200, `{"guid":"space001","name":"武汉初心"}`}},
			check: []string{`"ok": true`, `"name": "武汉初心"`, `https://release.invalid/space/space001`},
		},
		{
			name:  "10 spaces pinned list",
			args:  []string{"spaces", "list", "--pinned"},
			wire:  []request{{"GET", "/api/v1/files/pinned_spaces", "", 200, `{"spaces":[{"guid":"space001","name":"新品发布","role":"editor"}]}`}},
			check: []string{`"count": 1`, `"name": "新品发布"`, `https://release.invalid/space/space001`},
		},
		{
			name:  "11 spaces pin",
			args:  []string{"spaces", "pin", "space001"},
			wire:  []request{{"POST", "/api/v1/files/spaces/space001/action/pin", "", 204, ""}},
			check: []string{`"pinned": true`, `https://release.invalid/space/space001`},
		},
		{
			name:  "12 spaces unpin",
			args:  []string{"spaces", "unpin", "space001"},
			wire:  []request{{"POST", "/api/v1/files/spaces/space001/action/unpin", "", 204, ""}},
			check: []string{`"pinned": false`, `https://release.invalid/space/space001`},
		},
		{
			name: "36 spaces order with opaque next",
			args: []string{"spaces", "--order-by", "name+asc", "--limit", "2"},
			wire: []request{
				{"GET", "/api/v1/files/spaces?limit=100&orderBy=name%2Basc", "", 200, `{"spaces":[{"guid":"space001","name":"Alpha","updated":{"time":123}}],"next":"a+/=x"}`},
				{"GET", "/api/v1/files/spaces?limit=100&orderBy=name%2Basc&pageParam=a%2B%2F%3Dx", "", 200, `{"spaces":[{"guid":"space002","name":"Beta"}]}`},
			},
			check: []string{`"count": 2`, `"name": "Alpha"`, `"name": "Beta"`, `"updatedAt": 123`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
				if calls >= len(tc.wire) {
					t.Fatalf("unexpected extra API call %s %s", r.Method, r.URL.RequestURI())
				}
				want := tc.wire[calls]
				calls++
				if r.Method != want.method || r.URL.RequestURI() != want.uri {
					t.Fatalf("request = %s %s, want %s %s", r.Method, r.URL.RequestURI(), want.method, want.uri)
				}
				var raw []byte
				if r.Body != nil {
					var err error
					raw, err = io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
				}
				if string(raw) != want.body {
					t.Fatalf("request body = %q, want %q", raw, want.body)
				}
				return phase3Response(want.status, want.result), nil
			})
			args := append(tc.args, "--json")
			out, err := issueCapture(t, newApp(args).Run)
			if err != nil || !json.Valid([]byte(out)) || calls != len(tc.wire) {
				t.Fatalf("calls %d/%d, output %s, error %v", calls, len(tc.wire), out, err)
			}
			for _, fragment := range tc.check {
				if !strings.Contains(out, fragment) {
					t.Errorf("result missing %s: %s", fragment, out)
				}
			}
		})
	}
}

func TestPhase4FileSpaceRejectsInvalidOptionsBeforeHTTP(t *testing.T) {
	releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
		t.Fatalf("invalid command sent %s %s", r.Method, r.URL.RequestURI())
		return nil, nil
	})
	for _, args := range [][]string{
		{"copy", "source001"},
		{"move", "source001", "source001", "--to", "folder001"},
		{"move", "folder001", "--to", "folder001"},
		{"star", "add"},
		{"quick-access", "remove", "folder001", "--page", "2"},
		{"quick-access", "list", "--page", "0"},
		{"spaces", "list", "--order-by", "unknown"},
		{"spaces", "list", "--order-by", "name+asc", "--pinned"},
		{"spaces", "create", "   "},
		{"spaces", "pin", "space001", "--limit", "2"},
	} {
		if err := newApp(args).Run(); err == nil {
			t.Errorf("accepted invalid command: %v", args)
		}
	}
}

func TestPhase4FileSpaceNoReplayAfterIncompleteCopy(t *testing.T) {
	calls := 0
	releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return phase3Response(200, `{"name":"材料"}`), nil
		}
		calls++
		return phase3Response(200, `[{"guid":"copy00001","name":"材料 副本","url":"/docs/copy00001"}]`), nil
	})
	a := newApp([]string{"copy", "source001", "source002", "--to", "folder001", "--json", "--relogin"})
	out, err := issueCapture(t, a.Run)
	var detail *commandError
	if out != "" || !errors.As(err, &detail) || !detail.NoReplay || calls != 1 {
		t.Fatalf("unexpected result %q, %#v, calls=%d", out, err, calls)
	}
	if detail.Result["count"] != 1 || detail.Result["mayHaveApplied"] != true {
		t.Fatalf("partial result = %+v", detail.Result)
	}
}

func TestPhase4FileSpaceTransportFailureAfterMove(t *testing.T) {
	calls := 0
	releaseCommandTransport(t, func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("simulated connection reset after batch submission")
	})
	a := newApp([]string{"move", "source001", "--to", "folder001", "--json", "--relogin"})
	_, err := issueCapture(t, a.Run)
	var detail *commandError
	if !errors.As(err, &detail) || !detail.NoReplay || detail.Result["mayHaveApplied"] != true || calls != 1 {
		t.Fatalf("unexpected failure %#v, calls=%d", err, calls)
	}
}
