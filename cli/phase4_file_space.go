package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (a *App) cmdCopy() error {
	guids, parent, err := a.batchFileTargets("copy")
	if err != nil {
		return err
	}
	files := make([]map[string]string, 0, len(guids))
	for _, guid := range guids {
		info, err := a.fileInfo(guid)
		if err != nil {
			return err
		}
		name := str(info, "name")
		if name == "" {
			return fmt.Errorf("源文件 %s 未返回名称，未提交复制", guid)
		}
		files = append(files, map[string]string{"guid": guid, "name": name + " 副本"})
	}
	body := map[string]any{"files": files, "folder": parent}
	r, err := a.fileSpaceMutation("/files/batch_copy", http.MethodPost, body, "批量复制")
	if err != nil {
		return err
	}
	rows, err := a.fileSpaceRows(r.Data, false)
	result := map[string]any{"parentGuid": parent}
	if err != nil || len(rows) != len(guids) {
		result["files"], result["count"] = rows, len(rows)
		result["mayHaveApplied"] = true
		return &commandError{
			Message:  fmt.Sprintf("复制响应无法确认全部 %d 个源文件的副本，请先核查目标目录", len(guids)),
			Result:   result,
			ExitCode: 1,
			NoReplay: true,
		}
	}
	result["ok"] = true
	return a.printFileSpaceRows("已创建副本", rows, result)
}

func (a *App) cmdMove() error {
	guids, parent, err := a.batchFileTargets("move")
	if err != nil {
		return err
	}
	entries := make([]map[string]string, 0, len(guids))
	for _, guid := range guids {
		entries = append(entries, map[string]string{"fileGuid": guid, "to": parent})
	}
	if _, err := a.fileSpaceMutation("/files/move_batch", http.MethodPost, map[string]any{"entries": entries}, "批量移动"); err != nil {
		return err
	}
	if a.JSON {
		return a.printJSON(map[string]any{"ok": true, "parentGuid": parent, "guids": guids, "count": len(guids)})
	}
	fmt.Printf("已移动 %d 个文件到 %s\n", len(guids), terminalLogField(parent))
	return nil
}

func (a *App) batchFileTargets(command string) ([]string, string, error) {
	if len(a.Pos) == 0 || strings.TrimSpace(a.opt("--to")) == "" {
		return nil, "", usageError("用法：shimo-net %s <文件> [更多文件…] --to <目录>", command)
	}
	parent, err := a.resolveTarget(a.opt("--to"))
	if err != nil {
		return nil, "", err
	}
	seen := map[string]bool{}
	guids := make([]string, 0, len(a.Pos))
	for _, source := range a.Pos {
		guid, err := a.resolveTarget(source)
		if err != nil {
			return nil, "", err
		}
		if guid == "Desktop" || guid == parent || seen[guid] {
			return nil, "", usageError("源文件不能是桌面、目标目录或重复 GUID：%s", guid)
		}
		seen[guid] = true
		guids = append(guids, guid)
	}
	return guids, parent, nil
}

func (a *App) cmdStar() error {
	if len(a.Pos) != 1 || a.Pos[0] != "list" {
		return a.updateFileAccess("star", "/star", "/star", http.MethodPut, "starred", "收藏", "--file-type")
	}
	var body any
	if a.has("--file-type") {
		fileType := strings.TrimSpace(a.opt("--file-type"))
		if fileType == "" {
			return usageError("--file-type 不能为空")
		}
		if canonical := createTypes[strings.ToLower(fileType)]; canonical != "" {
			fileType = canonical
		}
		body = map[string]string{"fileType": fileType}
	}
	r, err := a.authRequest("/files/starred", http.MethodGet, body, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != http.StatusOK {
		return fmt.Errorf("读取收藏列表失败：HTTP %d", r.Status)
	}
	files, err := a.fileSpaceRows(r.Data, false)
	if err != nil {
		return err
	}
	return a.printFileSpaceRows("收藏文件", files, map[string]any{})
}

func (a *App) cmdQuickAccess() error {
	if len(a.Pos) != 1 || a.Pos[0] != "list" {
		return a.updateFileAccess("quick-access", "/desktop_shortcuts", "/desktop_shortcuts/verbose",
			http.MethodPost, "quickAccess", "快速访问", "--page", "--file-type")
	}
	page := -1
	if a.has("--page") {
		var err error
		page, err = strconv.Atoi(a.opt("--page"))
		if err != nil || (page != -1 && page < 1) {
			return usageError("--page 需要正整数或 -1")
		}
	}
	query := url.Values{"page": {strconv.Itoa(page)}}
	if a.has("--file-type") {
		fileType := a.opt("--file-type")
		switch fileType {
		case "-11", "-10", "-8", "-6", "-5", "-4", "-3", "-2", "-1", "0", "1", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12":
			query.Set("fileType", fileType)
		default:
			return usageError("--file-type 需要石墨快速访问的数字类型编号")
		}
	}
	r, err := a.authRequest("/files/desktop_shortcuts?"+query.Encode(), http.MethodGet, nil, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != http.StatusOK {
		return fmt.Errorf("读取快速访问列表失败：HTTP %d", r.Status)
	}
	data := asMap(r.Data)
	files, err := a.fileSpaceRows(data["rows"], true)
	if err != nil {
		return err
	}
	fields := map[string]any{
		"total": data["count"], "page": data["page"], "pageCount": data["pageCount"], "pageSize": data["pageSize"],
	}
	if !a.JSON && page > 0 {
		fmt.Printf("第 %g / %g 页，共 %g 项\n", num(data, "page"), num(data, "pageCount"), num(data, "count"))
	}
	return a.printFileSpaceRows("快速访问", files, fields)
}

func (a *App) updateFileAccess(command, addPath, removePath, addMethod, resultKey, label string, listFlags ...string) error {
	if len(a.Pos) != 2 || (a.Pos[0] != "add" && a.Pos[0] != "remove") {
		return usageError("用法：shimo-net %s list | add <文件> | remove <文件>", command)
	}
	for _, flag := range listFlags {
		if a.has(flag) {
			return usageError("%s 仅适用于 %s list", flag, command)
		}
	}
	guid, err := a.resolveTarget(a.Pos[1])
	if err != nil {
		return err
	}
	if guid == "Desktop" {
		return usageError("请指定一个文件或目录")
	}
	add := a.Pos[0] == "add"
	method, suffix, operation := http.MethodDelete, removePath, "已移除"
	if add {
		method, suffix, operation = addMethod, addPath, "已添加"
	}
	if _, err := a.fileSpaceMutation("/files/"+url.PathEscape(guid)+suffix, method, nil, label); err != nil {
		return err
	}
	if a.JSON {
		return a.printJSON(map[string]any{"ok": true, "guid": guid, resultKey: add})
	}
	fmt.Printf("%s%s：%s\n", operation, label, terminalLogField(guid))
	return nil
}

func (a *App) fileSpaceMutation(path, method string, body any, operation string) (*Response, error) {
	r, err := a.authRequest(path, method, body, nil, nil)
	if err != nil {
		var transportErr *url.Error
		if errors.As(err, &transportErr) {
			return nil, &commandError{
				Message:  operation + "请求连接中断，请先核查当前状态",
				Result:   map[string]any{"mayHaveApplied": true},
				ExitCode: 1,
				NoReplay: true,
			}
		}
		return nil, err
	}
	if r.Status != http.StatusOK && r.Status != http.StatusCreated && r.Status != http.StatusNoContent {
		if r.Status == http.StatusRequestTimeout || r.Status >= http.StatusInternalServerError {
			return nil, &commandError{
				Message:  fmt.Sprintf("%s响应异常（HTTP %d），请先核查当前状态", operation, r.Status),
				Result:   map[string]any{"mayHaveApplied": true},
				ExitCode: 1,
				NoReplay: true,
			}
		}
		return nil, fmt.Errorf("%s失败：HTTP %d", operation, r.Status)
	}
	return r, nil
}

func (a *App) fileSpaceRows(data any, nested bool) ([]map[string]any, error) {
	rows := []map[string]any{}
	items := asSlice(data)
	if items == nil {
		return rows, errors.New("文件列表响应格式无效")
	}
	seen := map[string]bool{}
	malformed := false
	for _, item := range items {
		file := asMap(item)
		if nested {
			file = asMap(file["file"])
		}
		guid := str(file, "guid")
		if guid == "" || seen[guid] {
			malformed = true
			continue
		}
		seen[guid] = true
		rows = append(rows, map[string]any{
			"guid": guid, "name": str(file, "name"), "type": str(file, "type"),
			"typeLabel": typeLabel(file), "url": a.urlOf(file), "updatedAt": file["updatedAt"],
		})
	}
	if malformed {
		return rows, errors.New("文件列表包含缺少或重复的 GUID")
	}
	return rows, nil
}

func (a *App) printFileSpaceRows(label string, rows []map[string]any, fields map[string]any) error {
	if a.JSON {
		fields["count"], fields["files"] = len(rows), rows
		return a.printJSON(fields)
	}
	fmt.Printf("%s：%d 项\n\n", label, len(rows))
	for i, file := range rows {
		fmt.Println(fileRow(file, i))
	}
	return nil
}

func (a *App) cmdSpaces() error {
	if len(a.Pos) == 0 || (len(a.Pos) == 1 && a.Pos[0] == "list") {
		return a.cmdSpacesList()
	}
	if len(a.Pos) != 2 || (a.Pos[0] != "create" && a.Pos[0] != "pin" && a.Pos[0] != "unpin") {
		return usageError("用法：shimo-net spaces [list | create <名称> | pin <空间> | unpin <空间>]")
	}
	if a.has("--limit") || a.has("--order-by") || a.has("--pinned") {
		return usageError("--limit、--order-by 和 --pinned 仅适用于 spaces list")
	}
	if a.Pos[0] == "create" {
		return a.createSpace(a.Pos[1])
	}
	guid, err := a.resolveTarget(a.Pos[1])
	if err != nil {
		return err
	}
	if guid == "Desktop" {
		return usageError("请指定一个团队空间")
	}
	pinned, operation := a.Pos[0] == "pin", "取消置顶"
	if pinned {
		operation = "置顶"
	}
	path := "/files/spaces/" + url.PathEscape(guid) + "/action/" + a.Pos[0]
	if _, err := a.fileSpaceMutation(path, http.MethodPost, nil, operation+"团队空间"); err != nil {
		return err
	}
	spaceURL := a.urlOf(map[string]any{"guid": guid, "isSpace": true})
	if a.JSON {
		return a.printJSON(map[string]any{"ok": true, "guid": guid, "url": spaceURL, "pinned": pinned})
	}
	fmt.Printf("已%s团队空间：%s\n", operation, terminalLogField(spaceURL))
	return nil
}

func (a *App) createSpace(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return usageError("团队空间名称不能为空")
	}
	r, err := a.fileSpaceMutation("/files/spaces", http.MethodPost, map[string]string{"name": name}, "创建团队空间")
	if err != nil {
		return err
	}
	info := asMap(r.Data)
	guid := str(info, "guid")
	if guid == "" {
		return &commandError{
			Message:  "创建团队空间的响应缺少 GUID，请先核查团队空间列表",
			Result:   map[string]any{"mayHaveApplied": true, "name": name},
			ExitCode: 1,
			NoReplay: true,
		}
	}
	name = firstNonEmpty(str(info, "name"), name)
	spaceURL := a.urlOf(map[string]any{"guid": guid, "isSpace": true})
	if a.JSON {
		return a.printJSON(map[string]any{"ok": true, "guid": guid, "name": name, "url": spaceURL, "isSpace": true})
	}
	fmt.Printf("已创建团队空间：%s\n%s\n", terminalText(name), terminalLogField(spaceURL))
	return nil
}
