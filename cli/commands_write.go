package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

func (a *App) uploadFile(local, parent string) (map[string]any, error) {
	buf, err := os.ReadFile(local)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(local)
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	r, err := a.authRequest("/files/upload?encodedFileName="+url.QueryEscape(name), "POST", nil, buf,
		map[string]string{"content-type": "application/octet-stream", "x-file-parent-guid": parent,
			"x-file-size": fmt.Sprint(len(buf)), "x-file-type": ext})
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("上传失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	m, ok := r.Data.(map[string]any)
	guid, validGUID := m["guid"].(string)
	if !ok || !validGUID || strings.TrimSpace(guid) == "" {
		return nil, &commandError{Message: "上传请求已返回，但响应缺少有效文件 guid；文件可能已上传，请先核对目标目录，禁止自动重放",
			Result: map[string]any{"stage": "upload-response", "mutationAttempted": true, "mayHaveApplied": true, "noReplay": true}, NoReplay: true}
	}
	return m, nil
}

func (a *App) cmdUpload() error {
	if len(a.Pos) > 0 {
		switch a.Pos[0] {
		case "post-policy":
			return a.cmdUploadPostPolicy()
		case "send":
			return a.cmdUploadSend()
		}
	}
	if a.has("--policy") || a.has("--out") {
		return usageError("--policy 仅用于 upload send，--out 仅用于 upload post-policy")
	}
	if len(a.Pos) > 0 && a.Pos[0] == "callback" {
		return a.cmdUploadCallback()
	}
	if a.has("--input") {
		return usageError("--input 只适用于 upload callback")
	}
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net upload <本地文件> [--to desktop|空间|文件夹|@别名]")
	}
	local := expandHome(a.Pos[0])
	if _, err := os.Stat(local); err != nil {
		return fmt.Errorf("文件不存在：%s", local)
	}
	to := a.opt("--to")
	if to == "" {
		aliases := loadFav()
		lines := []string{"请指定上传位置：", "  桌面：--to desktop"}
		if len(aliases) > 0 {
			names := []string{}
			for k := range aliases {
				names = append(names, "@"+k)
			}
			lines = append(lines, "  常用位置（@别名）："+strings.Join(names, "、"))
		}
		if spaces, err := a.listSpaces(8); err == nil && len(spaces) > 0 {
			names := []string{}
			for _, s := range spaces {
				names = append(names, str(s, "name"))
			}
			lines = append(lines, "  空间（示例）："+strings.Join(names, "、"))
		}
		lines = append(lines, "  文件夹：--to <文件夹链接|guid>")
		return errors.New(strings.Join(lines, "\n"))
	}
	parent, err := a.resolveTarget(to)
	if err != nil {
		return err
	}
	data, err := a.uploadFile(local, parent)
	if err != nil {
		return err
	}
	guid := str(data, "guid")
	o := map[string]any{"ok": true, "guid": guid, "name": str(data, "name"), "type": str(data, "type"),
		"url": a.urlOf(withGUID(data, guid)), "parent": a.describeTarget(parent),
		"isCloudFile": boolv(data, "isCloudFile"), "note": "云文件（原样上传，不转换）；要转在线文档请用 import"}
	if a.JSON {
		return a.printJSON(o)
	}
	fmt.Printf("上传完成：%s\n", terminalText(str(o, "name")))
	pm := asMap(o["parent"])
	fmt.Printf("位置：%s\n", terminalText(firstNonEmpty(str(pm, "name"), str(pm, "guid"))))
	fmt.Printf("链接：%s\n", terminalText(str(o, "url")))
	fmt.Println("提示：这是原样云文件；要转成在线文档/表格/幻灯片请用 import")
	return nil
}

func (a *App) importFile(cloudGUID, typ string) (string, error) {
	r, err := a.authRequest("/files/import/"+url.PathEscape(cloudGUID), "POST", map[string]any{"type": typ}, nil, nil)
	if err != nil {
		return "", err
	}
	tid := nestedString(r.Data, "data", "taskId")
	if r.Status != 200 || tid == "" {
		return "", fmt.Errorf("导入失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	return tid, nil
}

func (a *App) importProgress(taskID string, timeout time.Duration) (map[string]any, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		r, err := a.authRequest("/files/import/progress", "POST", map[string]any{"taskId": taskID}, nil, nil)
		if err != nil {
			return nil, err
		}
		d := asMap(asMap(r.Data)["data"])
		if num(d, "progress") >= 100 {
			return d, nil
		}
		time.Sleep(700 * time.Millisecond)
	}
	return nil, errors.New("导入超时")
}

func (a *App) cmdImport() error {
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net import <本地文件> --to <桌面|文件夹链接|@别名> [--title 名称]")
	}
	shareMode := ""
	if raw := strings.TrimSpace(a.opt("--share")); raw != "" {
		mode, err := normalizeShareMode(raw)
		if err != nil {
			return err
		}
		shareMode = mode
	}
	local := expandHome(a.Pos[0])
	if _, err := os.Stat(local); err != nil {
		return fmt.Errorf("文件不存在：%s", local)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(local)), ".")
	typ := importTypes[ext]
	if typ == "" {
		return fmt.Errorf("暂不支持 .%s —— 目前只支持 md / doc(x) / xls(x) / ppt(x)", ext)
	}
	to := a.opt("--to")
	if to == "" {
		return errors.New("必须指定导入位置：--to desktop|空间|文件夹链接|@别名")
	}
	parent, err := a.resolveTarget(to)
	if err != nil {
		return err
	}
	cloud, err := a.uploadFile(local, parent)
	if err != nil {
		return &commandError{Message: "导入的上传阶段失败；请先核查目标目录，禁止自动重放：" + err.Error(), Result: map[string]any{"stage": "upload", "mutationMayHaveApplied": true}, NoReplay: true}
	}
	tid, err := a.importFile(str(cloud, "guid"), typ)
	if err != nil {
		return &commandError{Message: "文件已上传，但导入未确认完成：" + err.Error(), Result: map[string]any{"stage": "import", "uploaded": true, "cloudGuid": str(cloud, "guid")}, NoReplay: true}
	}
	done, err := a.importProgress(tid, 120*time.Second)
	if err != nil {
		return &commandError{Message: "导入任务已提交，但完成状态未确认：" + err.Error(), Result: map[string]any{"stage": "import-progress", "uploaded": true, "cloudGuid": str(cloud, "guid"), "taskId": tid}, NoReplay: true}
	}
	guid := nestedString(done, "file", "guid")
	if guid == "" {
		guid = str(cloud, "guid")
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return &commandError{Message: fmt.Sprintf("导入任务完成（guid %s），但读取文件信息失败：%v", guid, err), Result: map[string]any{"stage": "readback", "guid": guid, "taskId": tid, "cloudGuid": str(cloud, "guid")}, NoReplay: true}
	}
	if title := a.opt("--title"); title != "" {
		if _, err := a.renameFile(guid, title); err != nil {
			return &commandError{Message: fmt.Sprintf("已导入 %q（guid %s），但改名失败：%v；请核查该文件后单独重试 rename，不要重新导入", str(info, "name"), guid, err),
				Result: map[string]any{"imported": true, "renamed": false, "requestedTitle": title, "name": str(info, "name"), "guid": guid, "type": str(info, "type"), "url": a.urlOf(withGUID(info, guid)), "stage": "rename"}, NoReplay: true}
		}
		info = withGUID(info, guid)
		info["name"] = title
	}
	if shareMode != "" {
		if _, err := a.setShareMode(guid, shareMode); err != nil {
			// 导入已完成，权限可能已生效；不重放导入，只报告真实状态。
			return &commandError{Message: fmt.Sprintf("已导入 %q（guid %s），但设置权限失败：%v；请核查该文件后单独重试 share，不要重新导入", str(info, "name"), guid, err),
				Result: map[string]any{"imported": true, "shareMode": shareMode, "guid": guid, "url": a.urlOf(withGUID(info, guid)), "stage": "share"}, NoReplay: true}
		}
		info = withGUID(info, guid)
		info["shareMode"] = shareMode
	}
	result := map[string]any{"ok": true, "name": str(info, "name"), "guid": guid, "type": str(info, "type"),
		"typeLabel": typeLabel(info), "url": a.urlOf(withGUID(info, guid)), "shareMode": str(info, "shareMode"),
		"folder": a.describeTarget(parent)}
	if a.JSON {
		return a.printJSON(result)
	}
	fmt.Printf("导入完成：%s\n", terminalText(str(result, "name")))
	fmt.Printf("类型：%s（%s）\n", terminalText(str(result, "typeLabel")), terminalText(str(result, "type")))
	fmt.Printf("链接：%s\n", terminalText(str(result, "url")))
	fmt.Printf("当前权限：%s（%s）\n", terminalText(str(result, "shareMode")), shareModes[str(result, "shareMode")])
	return nil
}

func (a *App) cmdNew() error {
	if len(a.Pos) != 1 || strings.TrimSpace(a.Pos[0]) == "" {
		return usageError("用法：shimo-net new <名称> [--type <类型>] [--template <模板GUID>] [--url <网页URL>] [--form-type table|quiz] [--to <目录>]")
	}
	name := a.Pos[0]
	typ := strings.ToLower(strings.TrimSpace(a.opt("--type")))
	if typ == "weblink" || a.has("--template") || a.has("--url") || a.has("--form-type") {
		return a.createPhase4File(name, typ)
	}
	if typ == "" {
		typ = "doc"
	}
	shimoType := createTypes[typ]
	if shimoType == "" {
		return fmt.Errorf("不支持的新建类型：%s（可用：doc=文档 / docx=文稿 / sheet=电子表格 / slide=幻灯片 / table=应用表格 / form=表单 / mindmap=思维导图 / flowchart=流程图）", typ)
	}
	parent, err := a.resolveTarget(firstNonEmpty(a.opt("--to"), "desktop"))
	if err != nil {
		return err
	}
	r, err := a.authRequest("/files/create/"+shimoType+"?parentGuid="+url.QueryEscape(parent)+"&name="+url.QueryEscape(name), "GET", nil, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != 302 {
		return fmt.Errorf("新建失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	loc := r.Header.Get("location")
	m := regexp.MustCompile(`/(docs|docx|sheets|presentation|tables|forms|flowcharts|mindmaps)/([A-Za-z0-9]+)`).FindStringSubmatch(loc)
	if len(m) != 3 {
		return fmt.Errorf("新建成功但没解析到 guid：%s", loc)
	}
	guid := m[2]
	info, err := a.fileInfo(guid)
	if err != nil {
		return &commandError{Message: fmt.Sprintf("已创建文件（guid %s），但读取信息失败；请核对该文件，禁止自动重放创建：%v", guid, err),
			Result: map[string]any{"stage": "readback", "created": true, "guid": guid, "name": name,
				"mutationAttempted": true, "noReplay": true}, NoReplay: true}
	}
	o := map[string]any{"ok": true, "name": str(info, "name"), "guid": guid, "type": str(info, "type"),
		"typeLabel": typeLabel(info), "url": a.urlOf(withGUID(info, guid)), "shareMode": str(info, "shareMode")}
	if a.JSON {
		return a.printJSON(o)
	}
	fmt.Printf("新建完成：%s（%s）\n", terminalText(str(o, "name")), terminalText(str(o, "typeLabel")))
	fmt.Printf("链接：%s\n", terminalText(str(o, "url")))
	fmt.Printf("当前权限：%s\n", terminalText(str(o, "shareMode")))
	return nil
}

func (a *App) cmdMkdir() error {
	if len(a.Pos) != 1 || strings.TrimSpace(a.Pos[0]) == "" {
		return usageError("用法：shimo-net mkdir <文件夹名> [--to <父文件夹|@别名>]")
	}
	name := a.Pos[0]
	parent, err := a.resolveTarget(firstNonEmpty(a.opt("--to"), "desktop"))
	if err != nil {
		return err
	}
	r, err := a.authRequest("/files/create/folder?parentGuid="+url.QueryEscape(parent)+"&name="+url.QueryEscape(name), "GET", nil, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != 302 {
		return fmt.Errorf("新建文件夹失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	loc := r.Header.Get("location")
	m := regexp.MustCompile(`/folder/([A-Za-z0-9]+)`).FindStringSubmatch(loc)
	if len(m) != 2 {
		return fmt.Errorf("新建成功但没解析到 guid：%s", loc)
	}
	guid := m[1]
	info, err := a.fileInfo(guid)
	if err != nil {
		return &commandError{Message: fmt.Sprintf("已创建文件（guid %s），但读取信息失败；请核对该文件，禁止自动重放创建：%v", guid, err),
			Result: map[string]any{"stage": "readback", "created": true, "guid": guid, "name": name,
				"mutationAttempted": true, "noReplay": true}, NoReplay: true}
	}
	o := map[string]any{"ok": true, "name": firstNonEmpty(str(info, "name"), name), "guid": guid, "type": "folder",
		"typeLabel": "文件夹", "url": a.urlOf(withGUID(info, guid)), "parent": parent}
	if a.JSON {
		return a.printJSON(o)
	}
	fmt.Printf("已新建文件夹：%s\n", terminalText(str(o, "name")))
	fmt.Printf("链接：%s\n", terminalText(str(o, "url")))
	return nil
}

func (a *App) renameFile(guid, name string) (map[string]any, error) {
	r, err := a.authRequest("/files/"+url.PathEscape(guid), "PATCH", map[string]any{"name": name}, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("重命名失败：HTTP %d", r.Status)
	}
	m, _ := r.Data.(map[string]any)
	return m, nil
}

func (a *App) cmdRename() error {
	if len(a.Pos) < 2 {
		return errors.New("用法：shimo-net rename <链接|guid|@别名> <新名字>")
	}
	guid, err := a.resolveTarget(a.Pos[0])
	if err != nil {
		return err
	}
	if _, err := a.renameFile(guid, a.Pos[1]); err != nil {
		return err
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return err
	}
	o := map[string]any{"ok": true, "guid": guid, "name": str(info, "name"), "url": a.urlOf(withGUID(info, guid))}
	if a.JSON {
		return a.printJSON(o)
	}
	fmt.Printf("已改名：%s\n", terminalText(str(o, "name")))
	fmt.Printf("链接：%s\n", terminalText(str(o, "url")))
	return nil
}

// shareModeAliases 把用户习惯写法和中文名归一到服务端枚举。
var shareModeAliases = map[string]string{
	"private": "private", "私有": "private", "仅自己": "private",
	"readonly": "readonly", "read-only": "readonly", "read": "readonly", "只读": "readonly", "公开只读": "readonly",
	"commentable": "commentable", "comment": "commentable", "可评论": "commentable", "公开可评论": "commentable",
	"editable": "editable", "edit": "editable", "可编辑": "editable", "公开可编辑": "editable",
	"enterprise_readonly": "enterprise_readonly", "企业只读": "enterprise_readonly",
	"enterprise_commentable": "enterprise_commentable", "企业可评论": "enterprise_commentable",
	"enterprise_editable": "enterprise_editable", "企业可编辑": "enterprise_editable",
}

func normalizeShareMode(raw string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	mode, ok := shareModeAliases[key]
	if !ok {
		return "", fmt.Errorf("未知权限档位 %q；可用：private（私有）、readonly（公开只读）、commentable（公开可评论）、editable（公开可编辑）、enterprise_readonly / enterprise_commentable / enterprise_editable（企业内三档）", raw)
	}
	return mode, nil
}

// setShareMode 通过文件元数据接口更新权限，并以重新读取的结果作为验收依据。
func (a *App) setShareMode(guid, mode string) (map[string]any, error) {
	r, err := a.authRequest("/files/"+url.PathEscape(guid), "PATCH", map[string]any{"shareMode": mode}, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("设置权限失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return nil, err
	}
	got := str(info, "shareMode")
	if got != mode {
		return nil, &commandError{Message: fmt.Sprintf("权限写入后读回不一致：期望 %s，实际 %s；请刷新网页核对，禁止自动重放", mode, got),
			Result: map[string]any{"guid": guid, "requested": mode, "actual": got, "mutationAttempted": true, "mayHaveApplied": true, "noReplay": true}, NoReplay: true}
	}
	return map[string]any{"guid": guid, "shareMode": got, "shareModeLabel": shareModes[got], "verified": true}, nil
}

func (a *App) cmdShare() error {
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net share <链接|guid|@别名> <权限档位|--mode 档位>")
	}
	raw := strings.TrimSpace(a.opt("--mode"))
	if raw == "" && len(a.Pos) > 1 {
		raw = strings.TrimSpace(a.Pos[1])
	}
	if raw == "" {
		return errors.New("缺少权限档位：private / readonly / commentable / editable，或企业内三档 enterprise_*")
	}
	mode, err := normalizeShareMode(raw)
	if err != nil {
		return err
	}
	guid, err := a.resolveTarget(a.Pos[0])
	if err != nil {
		return err
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return err
	}
	if perms := asMap(info["permissions"]); perms != nil && perms["shareModeManageable"] == false {
		return fmt.Errorf("当前账号没有修改该文件分享权限的权限；未执行变更")
	}
	out, err := a.setShareMode(guid, mode)
	if err != nil {
		return err
	}
	out["name"] = str(info, "name")
	out["url"] = a.urlOf(withGUID(info, guid))
	if a.JSON {
		return a.printJSON(out)
	}
	fmt.Printf("权限已更新：%s → %s（%s）\n", terminalText(str(out, "name")), terminalText(mode), shareModes[mode])
	fmt.Printf("链接：%s\n", terminalText(str(out, "url")))
	return nil
}

func (a *App) cmdDelete() error {
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net delete <链接|guid|@别名>")
	}
	guid, err := a.resolveTarget(a.Pos[0])
	if err != nil {
		return err
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return err
	}
	r, err := a.authRequest("/files/"+url.PathEscape(guid), "DELETE", nil, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != 200 && r.Status != 204 {
		return fmt.Errorf("删除失败：HTTP %d", r.Status)
	}
	o := map[string]any{"ok": true, "guid": guid, "name": str(info, "name"), "url": a.urlOf(withGUID(info, guid)),
		"note": "已进回收站，可用 restore 恢复；彻底删除请到石墨网页手动操作"}
	if a.JSON {
		return a.printJSON(o)
	}
	fmt.Printf("已删除（进回收站，可恢复）：%s\n", terminalText(str(o, "name")))
	fmt.Printf("恢复：shimo-net restore %s\n", terminalText(guid))
	return nil
}

func (a *App) listTrash() ([]map[string]any, error) {
	r, err := a.authRequest("/files/trashes", "GET", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("读取回收站失败：HTTP %d", r.Status)
	}
	arr := asSlice(r.Data)
	if arr == nil {
		arr = asSlice(asMap(r.Data)["list"])
	}
	out := []map[string]any{}
	for _, item := range arr {
		f := asMap(item)
		u := str(f, "url")
		if strings.HasPrefix(u, "/") {
			u = a.Origin + u
		} else {
			u = a.urlOf(f)
		}
		out = append(out, map[string]any{"guid": str(f, "guid"), "name": str(f, "name"), "type": str(f, "type"),
			"url": u, "deletedAt": firstNonEmptyVal(f["deletedAt"], f["updatedAt"])})
	}
	return out, nil
}

func (a *App) cmdTrash() error {
	rows, err := a.listTrash()
	if err != nil {
		return err
	}
	if a.JSON {
		return a.printJSON(map[string]any{"count": len(rows), "files": rows})
	}
	fmt.Printf("回收站：%d 项\n\n", len(rows))
	for i, f := range rows {
		fmt.Printf("%2d. [%s] %s", i+1, terminalText(str(f, "type")), terminalText(str(f, "name")))
		if fmtTime(f["deletedAt"]) != "" {
			fmt.Printf("  删除=%s", terminalText(fmtTime(f["deletedAt"])))
		}
		fmt.Printf("\n    guid=%s\n", terminalText(str(f, "guid")))
	}
	return nil
}

func (a *App) cmdRestore() error {
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net restore <文件链接|guid>")
	}
	guid := guidFromURL(a.Pos[0])
	if guid == "" {
		guid = a.Pos[0]
	}
	r, err := a.authRequest("/files/trashes/"+url.PathEscape(guid), "PATCH", nil, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != 200 {
		return fmt.Errorf("恢复失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	o := map[string]any{"ok": true, "guid": guid}
	if info, err := a.fileInfo(guid); err == nil {
		o["name"], o["url"] = str(info, "name"), a.urlOf(withGUID(info, guid))
	}
	if a.JSON {
		return a.printJSON(o)
	}
	if str(o, "name") != "" {
		fmt.Printf("已恢复：%s\n", terminalText(str(o, "name")))
	} else {
		fmt.Println("已恢复")
	}
	if str(o, "url") != "" {
		fmt.Printf("链接：%s\n", terminalText(str(o, "url")))
	}
	return nil
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir(), p[2:])
	}
	return p
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func firstNonEmptyVal(vals ...any) any {
	for _, v := range vals {
		if v != nil && fmt.Sprint(v) != "" {
			return v
		}
	}
	return nil
}

func nestedString(v any, keys ...string) string {
	cur := v
	for _, k := range keys {
		m, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = m[k]
	}
	s, _ := cur.(string)
	return s
}
