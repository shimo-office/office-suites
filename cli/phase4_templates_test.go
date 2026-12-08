package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

type templateRequestExpectation struct {
	method string
	target string
	body   string
	status int
	reply  string
}

func runTemplateRequests(t *testing.T, args []string, expected []templateRequestExpectation, run func(*App) error) (map[string]any, error) {
	t.Helper()
	t.Setenv("SHIMO_NET_COOKIE", "sid=template-test")
	index := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if index >= len(expected) {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		want := expected[index]
		index++
		if r.Method != want.method || r.URL.RequestURI() != "/api/v1"+want.target {
			t.Errorf("request %d = %s %s; want %s %s", index, r.Method, r.URL.RequestURI(), want.method, want.target)
		}
		if r.Header.Get("Cookie") != "sid=template-test" {
			t.Error("missing account session")
		}
		if want.body != "" {
			var got, wantBody any
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				t.Errorf("request %d invalid JSON: %v", index, err)
			}
			if err := json.Unmarshal([]byte(want.body), &wantBody); err != nil {
				t.Errorf("test format: %v", err)
			}
			if !reflect.DeepEqual(got, wantBody) {
				t.Errorf("request %d body = %#v; want %#v", index, got, wantBody)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(want.status)
		_, _ = w.Write([]byte(want.reply))
	}))
	defer server.Close()
	app := newApp(append(args, "--json"))
	app.Origin = server.URL
	app.evidence = &phase3EvidenceRun{}
	err := run(app)
	if index != len(expected) {
		t.Errorf("requests sent = %d; want %d", index, len(expected))
	}
	var output map[string]any
	if err == nil {
		if err := json.Unmarshal(app.evidence.output, &output); err != nil {
			t.Errorf("invalid output: %v", err)
		}
	}
	return output, err
}

func TestPhase4TemplatesWire(t *testing.T) {
	meta := filepath.Join(t.TempDir(), "metadata.json")
	if err := os.WriteFile(meta, []byte(`{"type":-6,"img":"https://example.com/image.png","category":"custom","extra":{"category_id":3},"templatehighlights":"易读"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		row      int
		args     []string
		requests []templateRequestExpectation
		field    string
	}{
		{13, []string{"public", "list", "--type", "docx"}, []templateRequestExpectation{
			{"GET", "/files/system_templates?page=1&pageSize=20&templateType=1&type=-6", "", 200, `{"categories":[{"id":3,"name":"分类"}],"publicTemplates":[{"guid":"template01","name":"周报","extra":{"category_id":3}}]}`},
		}, "publicTemplates"},
		{14, []string{"public", "create", "sourceguid", "--name", "周报", "--meta", meta}, []templateRequestExpectation{
			{"POST", "/files/system_templates", `{"type":-6,"guid":"sourceguid","name":"周报","img":"https://example.com/image.png","category":"custom","extra":{"category_id":3},"templatehighlights":"易读"}`, 204, ""},
		}, "submitted"},
		{15, []string{"public", "update", "18", "--name", "新周报"}, []templateRequestExpectation{
			{"PATCH", "/files/system_templates/18", `{"name":"新周报"}`, 204, ""},
		}, "submitted"},
		{16, []string{"use", "template01", "--name", "新文件", "--to", "folderguid"}, []templateRequestExpectation{
			{"POST", "/files/action/create_by_template", `{"templateGuid":"template01","parentGuid":"folderguid","name":"新文件"}`, 200, `{"guid":"fileguid01"}`},
			{"GET", "/files/fileguid01", "", 200, `{"guid":"fileguid01","name":"新文件","type":"documentPro","url":"/docx/fileguid01"}`},
		}, "type"},
		{17, []string{"categories", "list", "--lang", "zh_CN"}, []templateRequestExpectation{
			{"GET", "/files/templates/categories?language=zh_CN", "", 200, `[{"id":5,"name":"分类","language":"zh_CN"}]`},
		}, "categories"},
		{18, []string{"categories", "create", "新分类", "--lang", "zh_CN", "--order", "1"}, []templateRequestExpectation{
			{"POST", "/files/templates/categories", `{"create":[{"name":"新分类","language":"zh_CN","order":1}]}`, 200, "{}"},
		}, "submitted"},
		{19, []string{"categories", "update", "5", "--name", "新分类"}, []templateRequestExpectation{
			{"PATCH", "/files/templates/categories/5", `{"name":"新分类"}`, 200, "{}"},
		}, "submitted"},
		{20, []string{"personal", "list", "--page", "2", "--limit", "10"}, []templateRequestExpectation{
			{"GET", "/files/personal_templates?limit=10&page=2", "", 200, `{"total":12,"customTemplates":[{"guid":"template01","name":"周报"}]}`},
		}, "customTemplates"},
		{21, []string{"personal", "save", "sourceguid", "--name", "新模板"}, []templateRequestExpectation{
			{"GET", "/files/sourceguid", "", 200, `{"guid":"sourceguid","type":"spreadsheet"}`},
			{"POST", "/files/personal_templates", `{"name":"新模板","originGuid":"sourceguid","type":-4}`, 200, "{}"},
		}, "submitted"},
		{22, []string{"personal", "rename", "template01", "新名字"}, []templateRequestExpectation{
			{"PATCH", "/files/personal_templates/template01", `{"name":"新名字"}`, 200, "{}"},
		}, "submitted"},
	} {
		t.Run(strconv.Itoa(test.row), func(t *testing.T) {
			args := append([]string{"templates"}, test.args...)
			output, err := runTemplateRequests(t, args, test.requests, (*App).cmdTemplates)
			if err != nil || output[test.field] == nil {
				t.Fatalf("result = %#v, err = %v", output, err)
			}
		})
	}
}

func TestPhase4NewFileWire(t *testing.T) {
	for _, test := range []struct {
		name     string
		flags    []string
		requests []templateRequestExpectation
	}{
		{"template", []string{"--template", "template01", "--to", "folderguid"}, []templateRequestExpectation{
			{"GET", "/files/template01", "", 200, `{"guid":"template01","type":"documentPro"}`},
			{"POST", "/files", `{"type":"documentPro","name":"新文件","folder":"folderguid","templateGuid":"template01"}`, 200, `{"guid":"fileguid01","name":"新文件","type":"documentPro"}`},
		}},
		{"weblink", []string{"--type", "weblink", "--url", "https://example.com/path"}, []templateRequestExpectation{
			{"POST", "/files", `{"type":"weblink","name":"新文件","webLinkUrl":"https://example.com/path"}`, 200, `{"guid":"fileguid01","name":"新文件","type":"weblink","url":"/files/fileguid01","webLinkUrl":"https://example.com/path"}`},
		}},
		{"quiz", []string{"--type", "form", "--form-type", "quiz"}, []templateRequestExpectation{
			{"POST", "/files", `{"type":"form","name":"新文件","formType":"quiz"}`, 200, `{"guid":"fileguid01","name":"新文件","type":"form"}`},
		}},
		{"table form", []string{"--type", "form", "--form-type", "table"}, []templateRequestExpectation{
			{"POST", "/files", `{"type":"form","name":"新文件","formType":"table"}`, 200, `{"guid":"fileguid01","name":"新文件","type":"form"}`},
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			output, err := runTemplateRequests(t, append([]string{"new", "新文件"}, test.flags...), test.requests, (*App).cmdNew)
			if err != nil || output["guid"] != "fileguid01" || output["url"] == "" {
				t.Fatalf("result = %#v, err = %v", output, err)
			}
		})
	}
}

func TestPhase4LinkSetURLReadback(t *testing.T) {
	patch := templateRequestExpectation{"PATCH", "/files/weblink001", `{"webLinkUrl":"https://example.com/new"}`, 204, ""}
	readback := templateRequestExpectation{"GET", "/files/weblink001", "", 200, `{"guid":"weblink001","type":"weblink","webLinkUrl":"https://example.com/new"}`}
	args := []string{"link", "set-url", "weblink001", "https://example.com/new"}
	output, err := runTemplateRequests(t, args, []templateRequestExpectation{patch, readback}, (*App).cmdLink)
	if err != nil || output["verified"] != true {
		t.Fatalf("result = %#v, err = %v", output, err)
	}
	readback.reply = `{"guid":"weblink001","type":"weblink","webLinkUrl":"https://example.com/old"}`
	_, err = runTemplateRequests(t, args, []templateRequestExpectation{patch, readback}, (*App).cmdLink)
	var detail *commandError
	if !errors.As(err, &detail) || !detail.NoReplay {
		t.Fatalf("mismatch err = %#v", err)
	}
}

func TestPhase4TemplateListDeploymentVariants(t *testing.T) {
	output, err := runTemplateRequests(t, []string{"templates", "public", "list"}, []templateRequestExpectation{
		{"GET", "/files/system_templates?page=1&pageSize=20&templateType=1", "", 200, `{"total":27,"list":[{"guid":"template01","name":"项目模板","category":"public","extra":{"template_id":7,"category_id":2}}]}`},
		{"GET", "/files/templates/categories?templateType=1", "", 200, `[{"id":2,"name":"项目管理"}]`},
	}, (*App).Run)
	if err != nil || len(asSlice(output["publicTemplates"])) != 1 || len(asSlice(output["categories"])) != 1 || num(output, "total") != 27 {
		t.Fatalf("public templates = %#v, err = %v", output, err)
	}
	output, err = runTemplateRequests(t, []string{"templates", "categories", "list", "--lang", "zh_CN"}, []templateRequestExpectation{
		{"GET", "/files/templates/categories?language=zh_CN", "", 200, "null"},
		{"GET", "/files/templates/categories?language=zh-CN", "", 200, `[{"id":2,"name":"项目管理"}]`},
	}, (*App).Run)
	if err != nil || len(asSlice(output["categories"])) != 1 {
		t.Fatalf("categories = %#v, err = %v", output, err)
	}
}

func TestPhase4TemplateMutationValidationAndUnconfirmedResult(t *testing.T) {
	for _, test := range []struct {
		args []string
		run  func(*App) error
	}{
		{[]string{"templates", "categories", "create", "新分类", "--order", "no"}, (*App).cmdTemplates},
		{[]string{"templates", "categories", "update", "5"}, (*App).cmdTemplates},
		{[]string{"templates", "public", "list", "--name", "wrong"}, (*App).cmdTemplates},
		{[]string{"templates", "public", "create", "sourceguid", "--name", "周报", "--meta", filepath.Join(t.TempDir(), "absent.json")}, (*App).cmdTemplates},
		{[]string{"templates", "personal", "list", "--page", "0"}, (*App).cmdTemplates},
		{[]string{"new", "新文件", "--type", "sheet", "--form-type", "quiz"}, (*App).cmdNew},
		{[]string{"new", "新文件", "--type", "weblink", "--url", "javascript:alert(1)"}, (*App).cmdNew},
		{[]string{"link", "set-url", "weblink001", "https://user:secret@example.com"}, (*App).cmdLink},
	} {
		_, err := runTemplateRequests(t, test.args, nil, test.run)
		var detail *commandError
		if !errors.As(err, &detail) || detail.ExitCode != 2 {
			t.Errorf("%v validation err = %v", test.args, err)
		}
	}
	_, err := runTemplateRequests(t, []string{"templates", "use", "template01", "--name", "新文件"}, []templateRequestExpectation{
		{"POST", "/files/action/create_by_template", `{"name":"新文件","parentGuid":"0","templateGuid":"template01"}`, 200, "{}"},
	}, (*App).cmdTemplates)
	var detail *commandError
	if !errors.As(err, &detail) || !detail.NoReplay {
		t.Fatalf("undetermined create err = %v", err)
	}
}

func TestPhase4WikiLinkTargets(t *testing.T) {
	for _, item := range []struct{ target, guid string }{
		{"https://shimo.net/wiki/PkpobBGmvgig9vqO", "PkpobBGmvgig9vqO"},
		{"https://shimo.net/wiki/space/lArQbpL2ENsw8Ok2?from=folder", "lArQbpL2ENsw8Ok2"},
		{"https://shimo.net/wiki/space/", ""},
	} {
		if got := guidFromURL(item.target); got != item.guid {
			t.Errorf("guidFromURL(%q) = %q, want %q", item.target, got, item.guid)
		}
	}
	const guid = "testlink01"
	const site = "https://example.com/after"
	result, err := runTemplateRequests(t, []string{"link", "set-url", "https://shimo.net/wiki/" + guid, site}, []templateRequestExpectation{
		{"PATCH", "/files/" + guid, `{"webLinkUrl":"https://example.com/after"}`, 204, ""},
		{"GET", "/files/" + guid, "", 200, `{"guid":"testlink01","type":"weblink","webLinkUrl":"https://example.com/after","url":"/wiki/testlink01"}`},
	}, (*App).Run)
	if err != nil || result["verified"] != true {
		t.Fatalf("link retest = %v, %v", result, err)
	}
}

func TestPhase4HostedPublicTemplateCatalog(t *testing.T) {
	issueFileTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v1/files/system_templates?categoryId=65&language=zh-CN&page=2&pageSize=3&templateType=2&type=-2" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		return phase3Response(200, `{"categories":[{"id":65,"name":"测试"}],"list":[{"extra":{"template_id":50000662},"guid":"template01","name":"测试模板"}],"total":4}`), nil
	})
	got := releaseRun(t, "templates", "public", "list", "--template-type", "2", "--category-id", "65", "--type", "doc", "--page", "2", "--limit", "3", "--lang", "zh-CN")
	rows := asSlice(got["publicTemplates"])
	if len(rows) != 1 || str(asMap(asMap(rows[0])["extra"]), "template_id") != "50000662" || num(got, "total") != 4 {
		t.Fatalf("unexpected hosted catalog: %#v", got)
	}
}

func TestPhase4TemplateSourceAndPagination(t *testing.T) {
	for _, source := range []string{"1", "2", "3"} {
		got, err := runTemplateRequests(t, []string{"templates", "public", "list", "--template-type", source, "--limit", "100"}, []templateRequestExpectation{
			{"GET", "/files/system_templates?page=1&pageSize=100&templateType=" + source, "", 200, `{"list":[],"total":0}`},
		}, (*App).Run)
		if err != nil || len(asSlice(got["publicTemplates"])) != 0 || num(got, "total") != 0 {
			t.Fatalf("source %s: %v %v", source, got, err)
		}
	}
	for _, flags := range [][]string{
		{"--template-type", "0"}, {"--template-type", "4"}, {"--template-type", "abc"},
		{"--template-type", "3", "--category-id", "1"}, {"--category-id", "0"}, {"--category-id", "x"},
		{"--limit", "101"}, {"--limit", "0"}, {"--page", "0"},
	} {
		_, err := runTemplateRequests(t, append([]string{"templates", "public", "list"}, flags...), nil, (*App).Run)
		var detail *commandError
		if !errors.As(err, &detail) || detail.ExitCode != 2 {
			t.Errorf("flags %v: %v", flags, err)
		}
	}
}
