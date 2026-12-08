package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var discoveryFileTypes = map[string]int{
	"doc": -2, "document": -2, "newdoc": -2,
	"docx": -6, "documentpro": -6, "modoc": -6,
	"sheet": -4, "spreadsheet": -4, "mosheet": -4,
	"slide": -10, "presentation": -10,
	"table": -11, "form": -8, "forms": -8, "folder": 1,
	"shortcut": -12, "img": 3, "pdf": 4, "xls": 5, "ppt": 7,
	"mp3": 8, "zip": 9, "mp4": 10, "wps": 11, "xmind": 12,
}

func parseDiscoveryFileType(raw string) (int, error) {
	if n, ok := discoveryFileTypes[strings.ToLower(strings.TrimSpace(raw))]; ok {
		return n, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, usageError("--file-type 请使用文件类型别名或数字类型码")
	}
	return n, nil
}

func positiveOption(a *App, name string, fallback int) (int, error) {
	if !a.has(name) {
		return fallback, nil
	}
	n, err := strconv.Atoi(a.opt(name))
	if err != nil || n <= 0 {
		return 0, usageError("%s 必须是正整数", name)
	}
	return n, nil
}

func (a *App) isHostedDiscovery() bool {
	origin, err := url.Parse(a.Origin)
	return err == nil && strings.EqualFold(origin.Hostname(), "shimo.net")
}

func hostedSearchFileType(typ int) any {
	names := map[int]string{
		-12: "shortcut", -11: "table", -10: "presentation", -8: "form",
		-6: "documentPro", -5: "ppt", -4: "spreadsheet", -3: "xls",
		-2: "document", -1: "xls", 0: "doc", 1: "folder", 3: "img", 4: "pdf",
		5: "xls", 6: "docx", 7: "ppt", 8: "mp3", 9: "zip", 10: "mp4", 11: "wps", 12: "xmind",
	}
	if name, ok := names[typ]; ok {
		return name
	}
	return typ
}

func searchDate(value string) (time.Time, error) {
	if t, err := time.ParseInLocation("2006-01-02", value, time.Local); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, value); err == nil {
		return t, nil
	}
	return time.Time{}, usageError("创建日期请使用 YYYY-MM-DD 或 RFC3339")
}

func (a *App) searchRequest(keyword string, limit int) (map[string]any, error) {
	body := map[string]any{"keyword": keyword}
	if a.has("--page-size") && a.has("--limit") {
		return nil, usageError("--page-size 与 --limit 只能指定一个")
	}
	if a.has("--page-size") {
		size, err := positiveOption(a, "--page-size", 0)
		if err != nil {
			return nil, err
		}
		body["size"] = size
	} else if a.has("--limit") {
		body["size"] = limit
	}
	if a.has("--offset") {
		n, err := strconv.Atoi(a.opt("--offset"))
		if err != nil || n < 0 {
			return nil, usageError("--offset 必须是非负整数")
		}
		body["offset"] = n
	}
	if a.has("--file-type") {
		typ, err := parseDiscoveryFileType(a.opt("--file-type"))
		if err != nil {
			return nil, err
		}
		body["fileType"] = typ
		if a.isHostedDiscovery() {
			body["fileType"] = hostedSearchFileType(typ)
		}
	}
	if category := a.opt("--category"); a.has("--category") {
		switch category {
		case "used", "shared", "created", "starred", "tag", "trash":
			body["category"] = category
		default:
			return nil, usageError("--category 可用 used、shared、created、starred、tag、trash")
		}
	}
	if field := a.opt("--search-fields"); a.has("--search-fields") {
		if field != "name" && field != "file_name" {
			return nil, usageError("--search-fields 可用 name 或 file_name")
		}
		body["searchFields"] = field
	}
	if a.has("--desktop") {
		body["desktop"] = true
	}
	for option, key := range map[string]string{"--created-by": "createdBy", "--params": "params"} {
		if a.has(option) {
			body[key] = a.opt(option)
		}
	}
	start, end := a.opt("--created-from"), a.opt("--created-to")
	var from, to time.Time
	for _, date := range []struct {
		option, key, value string
		parsed             *time.Time
	}{
		{"--created-from", "createdAtBegin", start, &from},
		{"--created-to", "createdAtEnd", end, &to},
	} {
		if !a.has(date.option) {
			continue
		}
		parsed, err := searchDate(date.value)
		if err != nil {
			return nil, err
		}
		*date.parsed = parsed
		body[date.key] = date.value
	}
	if !to.IsZero() && len(end) == len(time.DateOnly) {
		to = to.AddDate(0, 0, 1).Add(-time.Second)
	}
	if !from.IsZero() && !to.IsZero() && to.Before(from) {
		return nil, usageError("创建结束日期不能早于开始日期")
	}
	if a.isHostedDiscovery() && (!from.IsZero() || !to.IsZero()) {
		// The hosted endpoint requires both bounds in RFC3339.
		if from.IsZero() {
			from = time.Unix(0, 0)
		}
		if to.IsZero() {
			to = time.Now()
			if from.After(to) {
				to = from
			}
		}
		body["createdAtBegin"], body["createdAtEnd"] = from.Format(time.RFC3339), to.Format(time.RFC3339)
	}
	for _, scope := range []struct{ option, key string }{
		{"--space", "spaceGuids"}, {"--folder", "ancestorGuids"},
	} {
		if !a.has(scope.option) {
			continue
		}
		items := strings.Split(a.opt(scope.option), ",")
		if scope.option == "--space" && len(items) > 20 {
			return nil, usageError("--space 最多接受 20 项")
		}
		ids := make([]string, 0, len(items))
		for _, item := range items {
			if strings.TrimSpace(item) == "" {
				return nil, usageError("%s 不接受空标识", scope.option)
			}
			id, err := a.resolveTarget(item)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id)
		}
		body[scope.key] = ids
	}
	return body, nil
}

// Scoped lists request one server page and retain the cursor even if --since
// filters some of its files. Directory traversal keeps its existing paging.
func (a *App) scopedFileList(limit int) ([]map[string]any, map[string]any, error) {
	if len(a.Pos) != 0 {
		return nil, nil, usageError("按 type 查看文件时请省略目录参数")
	}
	scope := a.opt("--type")
	if scope == "" && a.has("--tag-id") {
		scope = "fileTag"
	}
	switch scope {
	case "recent":
		scope = "used"
	case "tag", "filetag":
		scope = "fileTag"
	case "used", "shared", "fileTag":
	default:
		return nil, nil, usageError("--type 可用 used、shared、fileTag")
	}
	q := url.Values{"type": {scope}}
	if a.has("--limit") {
		q.Set("limit", strconv.Itoa(limit))
	}
	if a.has("--file-type") {
		if scope != "shared" {
			return nil, nil, usageError("--file-type 适用于 --type shared")
		}
		n, err := parseDiscoveryFileType(a.opt("--file-type"))
		if err != nil {
			return nil, nil, err
		}
		key := "FileType"
		if a.isHostedDiscovery() {
			key = "fileType"
		}
		q.Set(key, strconv.Itoa(n))
	}
	if a.has("--last-timestamp") {
		raw := a.opt("--last-timestamp")
		stamp, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || stamp < 0 || scope == "fileTag" {
			return nil, nil, usageError("--last-timestamp 仅用于 used/shared，必须是 Unix 毫秒时间戳")
		}
		q.Set("lastTimestamp", raw)
	}
	if scope == "fileTag" {
		tagID := strings.TrimSpace(a.opt("--tag-id"))
		tagType := a.opt("--tag-type")
		if tagType == "" {
			tagType = "1"
		}
		if tagID == "" || (tagType != "1" && tagType != "2") {
			return nil, nil, usageError("标签需要 --tag-id，--tag-type 可用 1（个人）或 2（企业）")
		}
		q.Set("tagId", tagID)
		q.Set("tagType", tagType)
	} else if a.has("--tag-id") || a.has("--tag-type") {
		return nil, nil, usageError("标签参数适用于 --type fileTag")
	}
	r, err := a.authRequest("/files?"+q.Encode(), "GET", nil, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	page := asMap(r.Data)
	list, ok := page["list"].([]any)
	if r.Status != 200 || !ok {
		return nil, nil, fmt.Errorf("文件列表失败：HTTP %d 或缺少 list", r.Status)
	}
	rows := make([]map[string]any, 0, len(list))
	for _, item := range list {
		f := asMap(item)
		if str(f, "guid") == "" {
			continue
		}
		row := a.listedFile(f)
		for _, key := range []string{"createdAt", "lastUsedAt", "lastAction", "userId", "role", "tags"} {
			if val, ok := f[key]; ok {
				row[key] = val
			}
		}
		rows = append(rows, row)
	}
	result := map[string]any{"type": scope}
	if cursor := str(asMap(page["nextURL"]), "lastTimestamp"); cursor != "" {
		result["nextLastTimestamp"] = cursor
	}
	if next := folderNextURL(page); next != "" {
		result["nextURL"] = next
	}
	return rows, result, nil
}

func (a *App) listedFile(f map[string]any) map[string]any {
	isFolder := boolv(f, "isFolder") || str(f, "type") == "folder"
	return map[string]any{
		"guid": str(f, "guid"), "name": str(f, "name"), "type": str(f, "type"),
		"isFolder": isFolder, "isSpace": boolv(f, "isSpace"), "isCloudFile": boolv(f, "isCloudFile"),
		"fileSize": f["fileSize"], "updatedAt": f["updatedAt"], "shareMode": str(f, "shareMode"),
		"url": a.urlOf(withFolder(f, isFolder)),
	}
}
