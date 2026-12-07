package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) downloadRecentOption() (string, error) {
	if value, exists := a.Flags["--write-to-recent"]; exists {
		switch value {
		case "true", "false":
			return value, nil
		default:
			return "", usageError("参数 --write-to-recent 只接受 true 或 false")
		}
	}
	if a.Bool["--write-to-recent"] {
		return "true", nil
	}
	return "", nil
}

func (a *App) downloadCloudURLWithRecent(guid, recent string) (string, error) {
	fields := url.Values{"requestResourceURL": {"true"}, "writeToRecent": {recent}}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	for _, field := range []string{"requestResourceURL", "writeToRecent"} {
		if err := form.WriteField(field, fields.Get(field)); err != nil {
			return "", err
		}
	}
	if err := form.Close(); err != nil {
		return "", err
	}
	// Private deployments document a multipart GET. Some deployments also
	// read these settings from the query, as legacy cloud downloads already do.
	path := "/files/" + url.PathEscape(guid) + "/download?" + fields.Encode()
	r, err := a.authRequest(path, http.MethodGet, nil, body.Bytes(), map[string]string{"Content-Type": form.FormDataContentType()})
	if err != nil {
		return "", &commandError{Message: err.Error(), NoReplay: true}
	}
	link := ""
	switch {
	case r.Status == http.StatusOK:
		link, _ = asMap(r.Data)["resourceURL"].(string)
	case r.Status >= 300 && r.Status < 400:
		link = r.Header.Get("Location")
	default:
		return "", fmt.Errorf("获取云文件下载地址失败：HTTP %d", r.Status)
	}
	return resolveArtifactDownloadURL(a.apiURL(path), link)
}

func resolveArtifactDownloadURL(base, link string) (string, error) {
	link = strings.TrimSpace(link)
	if link == "" {
		return "", errors.New("服务器未返回下载地址")
	}
	origin, err := url.Parse(base)
	if err == nil {
		if u, err := origin.Parse(link); err == nil && u.Host != "" && u.User == nil &&
			(u.Scheme == "http" || u.Scheme == "https") {
			return u.String(), nil
		}
	}
	return "", errors.New("服务器返回的下载地址无效")
}

func (a *App) cmdTable() error {
	if len(a.Pos) != 2 || a.Pos[0] != "export" || strings.TrimSpace(a.Pos[1]) == "" {
		return usageError("用法：shimo-net table export <应用表格链接|guid|@别名> [--out <目录>]")
	}
	guid, err := a.resolveTarget(a.Pos[1])
	if err != nil {
		return err
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return err
	}
	if str(info, "type") != "table" || boolv(info, "isFolder") || boolv(info, "isCloudFile") {
		return usageError("table export 只接受石墨应用表格")
	}
	out := firstNonEmpty(a.opt("--out"), "./shimo-pull")
	out, err = filepath.Abs(expandHome(out))
	if err != nil {
		return err
	}
	name := firstNonEmpty(str(info, "name"), guid)
	file, size, err := a.exportTableWorkbook(guid, out, name)
	if err != nil {
		return err
	}
	if a.JSON {
		return a.printJSON(map[string]any{
			"ok": true, "name": name, "guid": guid, "type": "table", "exportType": "xlsx",
			"file": file, "bytes": size, "url": a.urlOf(withGUID(info, guid)),
			"verified": true, "verificationScope": "package-structure",
		})
	}
	fmt.Printf("应用表格已导出为 XLSX：%s（%d bytes，结构已核验）\n", terminalLogField(file), size)
	return nil
}

func (a *App) exportTableWorkbook(guid, out, name string) (string, int64, error) {
	var resource string
	var err error
	if sameCredentialOrigin(a.Origin, "https://shimo.net") {
		resource, err = a.exportHostedTableURL(guid)
	} else {
		resource, err = a.exportPrivateTableURL(guid)
	}
	if err != nil {
		return "", 0, err
	}
	return fetchToUniqueFile(resource, out, name+".xlsx", func(path string) error {
		if err := verifyTableExportWorkbook(path); err != nil {
			return fmt.Errorf("应用表格导出文件未通过 XLSX 结构核验：%w", err)
		}
		return nil
	})
}

func verifyTableExportWorkbook(path string) error {
	archive, entries, err := openArtifact(path)
	if err != nil {
		return err
	}
	defer archive.Close()
	const workbookPart = "xl/workbook.xml"
	if err := validateArtifactPackage(entries, workbookPart); err != nil {
		return err
	}
	workbook, err := artifactPart(entries, workbookPart, artifactSheetNS, "workbook")
	if err != nil {
		return err
	}
	rels, err := artifactRelations(entries, "xl/_rels/workbook.xml.rels", "xl")
	if err != nil {
		return err
	}
	sheets := workbook.child("sheets")
	if sheets == nil || len(sheets.children("sheet")) == 0 {
		return errors.New("工作簿没有工作表")
	}
	// Styles are optional in an XLSX package. Check the actual worksheets
	// and their relationships even when the exporter omits the style part.
	for _, sheet := range sheets.children("sheet") {
		rel, ok := rels[relationID(sheet)]
		if !ok || rel.Kind != artifactOfficeRelNS+"/worksheet" {
			return errors.New("工作表的关系不存在或类型错误")
		}
		worksheet, err := artifactPart(entries, rel.Target, artifactSheetNS, "worksheet")
		if err != nil {
			return err
		}
		if len(worksheet.children("sheetData")) != 1 {
			return errors.New("工作表缺少唯一的 sheetData 节点")
		}
	}
	return nil
}

func (a *App) exportPrivateTableURL(guid string) (string, error) {
	path := "/files/export/table/" + url.PathEscape(guid)
	response, err := a.authRequest(path, http.MethodPost, nil, nil, nil)
	if err != nil {
		return "", err
	}
	if response.Status != http.StatusOK {
		return "", fmt.Errorf("应用表格导出请求失败：HTTP %d", response.Status)
	}
	result := asMap(response.Data)
	status, ok := result["status"].(float64)
	if !ok || status != 0 {
		return "", errors.New("服务器未接受应用表格导出")
	}
	link, _ := result["downloadUrl"].(string)
	return resolveArtifactDownloadURL(a.apiURL(path), link)
}

func (a *App) exportHostedTableURL(guid string) (string, error) {
	const exportPath = "/sdk/v2/api/files/v1/export/"
	editorPath := "/tables/" + url.PathEscape(guid)
	page, err := a.authRequestPath(editorPath, http.MethodGet, nil, nil, nil)
	if err != nil {
		return "", err
	}
	if page.Status != http.StatusOK {
		return "", fmt.Errorf("读取应用表格编辑器鉴权失败：HTTP %d", page.Status)
	}
	sdk, err := phase3ParseSDKRuntime(page.Raw)
	if err != nil {
		return "", err
	}
	sdk.headers["referer"] = a.originURL(editorPath)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	start, err := a.tableExportTaskRequest(ctx, exportPath+url.PathEscape(guid), map[string]any{
		"fileGuid": guid, "target": "table", "type": "xlsx", "isMotable": true, "flag": "new",
	}, sdk.headers)
	if err != nil {
		return "", fmt.Errorf("创建应用表格导出任务：%w", err)
	}
	taskID, _ := start["taskId"].(string)
	if strings.TrimSpace(taskID) == "" {
		return "", errors.New("应用表格导出接口未返回任务 ID")
	}
	progressPath := exportPath + "progress"
	ticker := time.NewTicker(800 * time.Millisecond)
	defer ticker.Stop()
	for {
		task, err := a.tableExportTaskRequest(ctx, progressPath, map[string]string{"taskId": taskID}, sdk.headers)
		if err != nil {
			return "", fmt.Errorf("查询应用表格导出进度：%w", err)
		}
		progress, ok := task["progress"].(float64)
		if !ok || progress < 0 || progress > 100 {
			return "", errors.New("应用表格导出接口返回无效进度")
		}
		if progress == 100 {
			link, _ := task["downloadUrl"].(string)
			return resolveArtifactDownloadURL(a.originURL(progressPath), link)
		}
		select {
		case <-ctx.Done():
			return "", errors.New("等待应用表格导出超时")
		case <-ticker.C:
		}
	}
}

func (a *App) tableExportTaskRequest(ctx context.Context, path string, body any, headers map[string]string) (map[string]any, error) {
	endpoint := a.originURL(path)
	cookie, err := a.requestCookieFor(parseURLOrNil(endpoint))
	if err != nil {
		return nil, err
	}
	response, err := a.requestURLContext(ctx, endpoint, http.MethodPost, body, nil, headers, cookie)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, errors.New("应用表格导出请求超时")
	}
	if err != nil {
		return nil, err
	}
	if response.Status != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", response.Status)
	}
	result := asMap(response.Data)
	status, ok := result["status"].(float64)
	if !ok || status != 0 {
		return nil, errors.New("服务器未接受应用表格导出请求")
	}
	return asMap(result["data"]), nil
}
