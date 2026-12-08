package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	publicTemplatesPath   = "/files/system_templates"
	personalTemplatesPath = "/files/personal_templates"
	templateCategoryPath  = "/files/templates/categories"
)

var templateTypes = map[string]int{
	"document": -2, "spreadsheet": -4, "documentPro": -6, "form": -8,
	"presentation": -10, "table": -11,
}

func templateFileType(typ string) string {
	if typ == "newdoc" {
		return "document"
	}
	return createTypes[strings.ToLower(typ)]
}

func templateTypeOption(value string, allowAll bool) (int, error) {
	if number, err := strconv.Atoi(value); err == nil {
		if number == 0 && allowAll {
			return 0, nil
		}
		for _, typ := range templateTypes {
			if typ == number {
				return number, nil
			}
		}
	}
	if typ := templateTypes[templateFileType(value)]; typ != 0 {
		return typ, nil
	}
	return 0, usageError("模板类型 %q 不支持，可用 doc、docx、sheet、form、slide、table 或对应编号", value)
}

func (a *App) cmdTemplates() error {
	if len(a.Pos) == 2 && a.Pos[0] == "use" {
		if err := a.templateOptions("--name --to"); err != nil {
			return err
		}
		name := strings.TrimSpace(a.opt("--name"))
		if name == "" {
			return usageError("用法：shimo-net templates use <模板GUID> --name <名称> [--to <目录>]")
		}
		return a.createUsingTemplate(a.Pos[1], name, a.opt("--to"))
	}
	if len(a.Pos) >= 2 {
		switch a.Pos[0] {
		case "public":
			return a.publicTemplates(a.Pos[1], a.Pos[2:])
		case "categories":
			return a.templateCategories(a.Pos[1], a.Pos[2:])
		case "personal":
			return a.personalTemplates(a.Pos[1], a.Pos[2:])
		}
	}
	return usageError("用法：shimo-net templates public|categories|personal <操作>，或 templates use <模板GUID>")
}

func (a *App) templateOptions(allowed string) error {
	for option := range a.Flags {
		if !strings.Contains(" "+allowed+" ", " "+option+" ") {
			return usageError("此模板操作不支持 %s", option)
		}
	}
	return nil
}

func (a *App) publicTemplates(action string, args []string) error {
	switch action {
	case "list":
		if len(args) != 0 {
			return usageError("用法：shimo-net templates public list [--type <类型>] [--template-type 1|2|3 --category-id ID --page N --limit N --lang <语言>]")
		}
		if err := a.templateOptions("--type --template-type --category-id --page --limit --lang"); err != nil {
			return err
		}
		return a.listTemplates(publicTemplatesPath, "publicTemplates", false)
	case "create", "update":
		if len(args) != 1 || strings.TrimSpace(a.opt("--name")) == "" {
			return usageError("用法：shimo-net templates public %s <源文件GUID或模板ID> --name <名称> [--meta <模板资料.json>]", action)
		}
		if err := a.templateOptions("--name --meta"); err != nil {
			return err
		}
	default:
		return usageError("公共模板操作可用 list、create、update")
	}

	body, err := publicTemplateMetadata(a.opt("--meta"), action == "create")
	if err != nil {
		return err
	}
	body["name"] = a.opt("--name")
	if action == "create" {
		guid, err := a.resolveTemplateFile(args[0])
		if err != nil {
			return err
		}
		body["guid"] = guid
		return a.submitTemplateChange(publicTemplatesPath, http.MethodPost, body)
	}
	id, err := templatePathID(args[0])
	if err != nil {
		return err
	}
	return a.submitTemplateChange(publicTemplatesPath+"/"+id, http.MethodPatch, body)
}

func publicTemplateMetadata(path string, create bool) (map[string]any, error) {
	body := map[string]any{}
	if path != "" {
		buf, err := readPhase4LocalJSON(path)
		if err != nil {
			return nil, usageError("读取模板资料失败：%v", err)
		}
		if err := json.Unmarshal(buf, &body); err != nil || body == nil {
			return nil, usageError("模板资料必须是 JSON 对象")
		}
	}
	for key, value := range body {
		switch key {
		case "img", "category", "templatehighlights", "usageinstructions", "guid", "name":
			if _, ok := value.(string); !ok {
				return nil, usageError("模板资料字段 %s 必须是字符串", key)
			}
		case "type":
			if !create {
				return nil, usageError("公共模板更新不支持修改 type")
			}
			if _, ok := value.(float64); !ok {
				return nil, usageError("模板资料的 type 必须是接口支持的整数")
			}
			if _, err := templateTypeOption(str(body, key), false); err != nil {
				return nil, err
			}
		case "extra":
			extra, ok := value.(map[string]any)
			if !ok || len(extra) != 1 {
				return nil, usageError("模板资料的 extra 必须包含 category_id")
			}
			_, isNumber := extra["category_id"].(float64)
			if id, err := strconv.Atoi(str(extra, "category_id")); !isNumber || err != nil || id < 1 {
				return nil, usageError("category_id 必须是正整数")
			}
		default:
			return nil, usageError("无法识别模板资料字段 %q", key)
		}
	}
	if create && (body["type"] == nil || strings.TrimSpace(str(body, "img")) == "") {
		return nil, usageError("创建公共模板需要 --meta，资料至少含 type 和 img")
	}
	if raw := str(body, "img"); raw != "" {
		if _, err := templateWebURL(raw); err != nil {
			return nil, err
		}
	}
	if category := str(body, "category"); category != "" && category != "public" && category != "custom" {
		return nil, usageError("模板资料的 category 可用 public 或 custom")
	}
	return body, nil
}

func (a *App) templateCategories(action string, args []string) error {
	switch action {
	case "list":
		if len(args) != 0 {
			return usageError("用法：shimo-net templates categories list [--lang <语言>]")
		}
		if err := a.templateOptions("--lang"); err != nil {
			return err
		}
		return a.listTemplates(templateCategoryPath, "categories", false)
	case "create", "update":
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return usageError("用法：shimo-net templates categories %s <分类名或ID>", action)
		}
	default:
		return usageError("模板分类操作可用 list、create、update")
	}

	allowed := "--lang --order --desc"
	if action == "update" {
		allowed = "--lang --order --name"
	}
	if err := a.templateOptions(allowed); err != nil {
		return err
	}
	body := map[string]any{}
	if lang := strings.TrimSpace(a.opt("--lang")); lang != "" {
		body["language"] = lang
	}
	if a.has("--order") {
		order, err := strconv.Atoi(a.opt("--order"))
		if err != nil || order < 0 {
			return usageError("--order 必须是非负整数")
		}
		body["order"] = order
	}
	if action == "create" {
		body["name"] = args[0]
		if a.has("--desc") {
			body["desc"] = a.opt("--desc")
		}
		return a.submitTemplateChange(templateCategoryPath, http.MethodPost, map[string]any{"create": []any{body}})
	}
	id, err := templatePathID(args[0])
	if err != nil {
		return err
	}
	if name := strings.TrimSpace(a.opt("--name")); name != "" {
		body["name"] = name
	}
	if len(body) == 0 {
		return usageError("模板分类更新需要 --name、--lang 或 --order")
	}
	return a.submitTemplateChange(templateCategoryPath+"/"+id, http.MethodPatch, body)
}

func (a *App) personalTemplates(action string, args []string) error {
	switch action {
	case "list":
		if len(args) != 0 {
			return usageError("用法：shimo-net templates personal list [--page <页码>] [--limit <条数>] [--type <类型>]")
		}
		if err := a.templateOptions("--type --page --limit"); err != nil {
			return err
		}
		return a.listTemplates(personalTemplatesPath, "customTemplates", true)
	case "save":
		if len(args) != 1 || strings.TrimSpace(a.opt("--name")) == "" {
			return usageError("用法：shimo-net templates personal save <源文件GUID> --name <名称> [--type <类型>]")
		}
		if err := a.templateOptions("--name --type"); err != nil {
			return err
		}
		return a.savePersonalTemplate(args[0], a.opt("--name"))
	case "rename":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return usageError("用法：shimo-net templates personal rename <模板GUID> <新名>")
		}
		if err := a.templateOptions(""); err != nil {
			return err
		}
		guid, err := a.resolveTemplateFile(args[0])
		if err != nil {
			return err
		}
		return a.submitTemplateChange(personalTemplatesPath+"/"+url.PathEscape(guid), http.MethodPatch, map[string]any{"name": args[1]})
	default:
		return usageError("个人模板操作可用 list、save、rename")
	}
}

func (a *App) savePersonalTemplate(source, name string) error {
	guid, err := a.resolveTemplateFile(source)
	if err != nil {
		return err
	}
	typ := a.opt("--type")
	if typ == "" {
		info, err := a.fileInfo(guid)
		if err != nil {
			return fmt.Errorf("读取源文件类型失败：%w", err)
		}
		typ = str(info, "type")
	}
	code, err := templateTypeOption(typ, false)
	if err != nil {
		return err
	}
	body := map[string]any{"name": name, "originGuid": guid, "type": code}
	return a.submitTemplateChange(personalTemplatesPath, http.MethodPost, body)
}

func (a *App) listTemplates(path, key string, paginated bool) error {
	query := url.Values{}
	for _, field := range []string{"page", "limit"} {
		if a.has("--" + field) {
			n, err := strconv.Atoi(a.opt("--" + field))
			if err != nil || n < 1 {
				return usageError("--%s 必须是正整数", field)
			}
			query.Set(field, strconv.Itoa(n))
		}
	}
	if a.has("--type") {
		typ, err := templateTypeOption(a.opt("--type"), paginated)
		if err != nil {
			return err
		}
		query.Set("type", strconv.Itoa(typ))
	}
	if a.has("--lang") {
		query.Set("language", a.opt("--lang"))
	}
	if path == publicTemplatesPath {
		source := firstNonEmpty(a.opt("--template-type"), "1")
		if source != "1" && source != "2" && source != "3" {
			return usageError("--template-type 可用 1（系统）、2（当前企业）、3（我的模板）")
		}
		if a.has("--category-id") {
			if source == "3" {
				return usageError("我的模板不支持 --category-id")
			}
			id, err := positiveOption(a, "--category-id", 0)
			if err != nil {
				return err
			}
			query.Set("categoryId", strconv.Itoa(id))
		}
		limit, err := positiveOption(a, "--limit", 20)
		if err != nil {
			return err
		}
		if limit > 100 {
			return usageError("--limit 最多 100 条")
		}
		query.Set("templateType", source)
		query.Set("page", firstNonEmpty(query.Get("page"), "1"))
		query.Set("pageSize", strconv.Itoa(limit))
		query.Del("limit")
	}
	response, err := a.templateListRequest(path, query)
	if err != nil {
		return err
	}
	if key == "categories" && strings.TrimSpace(string(response.Raw)) == "null" {
		// Private deployment documents zh_CN. Some deployments store zh-CN.
		if lang := query.Get("language"); strings.Contains(lang, "_") {
			query.Set("language", strings.ReplaceAll(lang, "_", "-"))
			response, err = a.templateListRequest(path, query)
			if err != nil {
				return err
			}
		}
	}
	data := asMap(response.Data)
	items := templateListItems(response.Data, key)
	if items == nil {
		emptyCategories := key == "categories" && ((data != nil && len(data) == 0) || strings.TrimSpace(string(response.Raw)) == "null")
		if !emptyCategories {
			return fmt.Errorf("模板列表响应缺少 %s", key)
		}
		items = []any{}
	}
	result := map[string]any{}
	for field, value := range data {
		result[field] = value
	}
	result["ok"] = true
	result[key] = items
	if key == "publicTemplates" && query.Get("templateType") != "3" && len(items) != 0 && len(asSlice(result["categories"])) == 0 {
		categoryQuery := url.Values{"templateType": {query.Get("templateType")}}
		if query.Has("language") {
			categoryQuery.Set("language", query.Get("language"))
		}
		if categories, err := a.templateListRequest(templateCategoryPath, categoryQuery); err == nil {
			if rows := templateListItems(categories.Data, "categories"); rows != nil {
				result["categories"] = rows
			}
		}
	}
	if a.JSON {
		return a.printJSON(result)
	}
	categoryNames := map[string]string{}
	if key == "publicTemplates" {
		for _, category := range asSlice(result["categories"]) {
			item := asMap(category)
			categoryNames[str(item, "id")] = str(item, "name")
		}
	}
	for _, raw := range items {
		item := asMap(raw)
		extra := asMap(item["extra"])
		id := firstNonEmpty(str(item, "id"), str(extra, "template_id"))
		guid := str(item, "guid")
		categoryID := str(extra, "category_id")
		category := firstNonEmpty(categoryNames[categoryID], str(item, "category"))
		fmt.Printf("%s\t%s", terminalText(firstNonEmpty(guid, id)), terminalText(str(item, "name")))
		if category != "" {
			fmt.Printf("\t%s", terminalText(category))
		}
		if id != "" && guid != "" {
			fmt.Printf("\tID %s", terminalText(id))
		}
		fmt.Println()
	}
	fmt.Printf("本页 %d 条\n", len(items))
	if total := str(result, "total"); total != "" {
		fmt.Printf("共 %s 条\n", terminalText(total))
	}
	return nil
}

func (a *App) templateListRequest(path string, query url.Values) (*Response, error) {
	if len(query) != 0 {
		path += "?" + query.Encode()
	}
	return a.templateRequest(path, http.MethodGet, nil)
}

func templateListItems(data any, key string) []any {
	obj := asMap(data)
	for _, field := range []string{key, "list"} {
		if items := asSlice(obj[field]); items != nil {
			return items
		}
	}
	if key == "categories" {
		if items := asSlice(data); items != nil {
			return items
		}
		return asSlice(obj["data"])
	}
	return nil
}

func templatePathID(raw string) (string, error) {
	id := strings.TrimSpace(raw)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return "", usageError("无效的模板或分类 ID")
	}
	return url.PathEscape(id), nil
}

func (a *App) resolveTemplateFile(spec string) (string, error) {
	guid, err := a.resolveTarget(spec)
	if err != nil {
		return "", err
	}
	if guid == "Desktop" {
		return "", usageError("请指定文件或模板的 GUID，不能使用桌面")
	}
	return guid, nil
}

func templateWebURL(raw string) (string, error) {
	value := strings.TrimSpace(raw)
	parsed, err := url.Parse(value)
	if err != nil || parsed == nil || parsed.Hostname() == "" || parsed.User != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", usageError("网页地址必须是完整的 HTTP(S) URL，且不能包含登录信息")
	}
	return value, nil
}

func (a *App) templateRequest(path, method string, body any) (*Response, error) {
	response, err := a.authRequest(path, method, body, nil, nil)
	if err != nil {
		if method == http.MethodGet {
			return nil, err
		}
		return nil, templateWriteUnconfirmed("模板或文件操作未确认："+err.Error(), "request", nil)
	}
	if response.Status < 200 || response.Status >= 300 {
		message := fmt.Sprintf("模板或文件操作失败：HTTP %d %s", response.Status, snippet(response.Raw))
		if method != http.MethodGet && response.Status >= 500 {
			return nil, templateWriteUnconfirmed(message, "request", nil)
		}
		return nil, fmt.Errorf("%s", message)
	}
	return response, nil
}

func templateWriteUnconfirmed(message, stage string, result map[string]any) *commandError {
	data := map[string]any{"stage": stage, "mutationMayHaveApplied": true, "noReplay": true}
	for field, value := range result {
		data[field] = value
	}
	return &commandError{Message: message + "；请先核对目标状态，避免重复操作", Result: data, NoReplay: true}
}

func (a *App) submitTemplateChange(path, method string, body any) error {
	response, err := a.templateRequest(path, method, body)
	if err != nil {
		return err
	}
	if a.JSON {
		return a.printJSON(map[string]any{"ok": true, "submitted": true, "verified": false, "status": response.Status, "response": response.Data})
	}
	fmt.Printf("模板操作已受理（HTTP %d）\n", response.Status)
	return nil
}

func (a *App) createUsingTemplate(template, name, to string) error {
	templateGUID, err := a.resolveTemplateFile(template)
	if err != nil {
		return err
	}
	parent, err := a.resolveTarget(to)
	if err != nil {
		return err
	}
	if parent == "Desktop" {
		parent = "0"
	}
	body := map[string]any{"templateGuid": templateGUID, "parentGuid": parent, "name": name}
	response, err := a.templateRequest("/files/action/create_by_template", http.MethodPost, body)
	if err != nil {
		return err
	}
	return a.printCreatedFile(response, name)
}

func (a *App) createPhase4File(name, typ string) error {
	body := map[string]any{"name": name}
	if a.has("--url") || typ == "weblink" {
		if (typ != "" && typ != "weblink") || a.has("--template") || a.has("--form-type") {
			return usageError("--url 只能用于网页链接")
		}
		value, err := templateWebURL(a.opt("--url"))
		if err != nil {
			return err
		}
		typ, body["webLinkUrl"] = "weblink", value
	}
	if a.has("--form-type") {
		formType := strings.ToLower(strings.TrimSpace(a.opt("--form-type")))
		if (typ != "" && typ != "form") || (formType != "table" && formType != "quiz") {
			return usageError("--form-type 只能用于表单，取值 table 或 quiz")
		}
		typ, body["formType"] = "form", formType
	}
	if a.has("--template") {
		template := strings.TrimSpace(a.opt("--template"))
		if template == "" {
			return usageError("--template 需要模板 GUID")
		}
		guid, err := a.resolveTemplateFile(template)
		if err != nil {
			return err
		}
		body["templateGuid"] = guid
		if typ == "" {
			info, err := a.fileInfo(guid)
			if err != nil {
				return fmt.Errorf("无法读取模板文件类型，使用 --type 指定文件类型：%w", err)
			}
			typ = str(info, "type")
		}
	}
	if typ != "weblink" {
		typ = templateFileType(typ)
	}
	switch typ {
	case "document", "documentPro", "spreadsheet", "presentation", "form", "weblink":
		body["type"] = typ
	default:
		return usageError("此新建方式的类型可用 doc、docx、sheet、slide、form 或 weblink")
	}
	parent, err := a.resolveTarget(a.opt("--to"))
	if err != nil {
		return err
	}
	if parent != "Desktop" {
		body["folder"] = parent
	}
	response, err := a.templateRequest("/files", http.MethodPost, body)
	if err != nil {
		return err
	}
	return a.printCreatedFile(response, name)
}

func (a *App) printCreatedFile(response *Response, name string) error {
	raw := asMap(response.Data)
	data := asMap(raw["data"])
	var file map[string]any
	var guid string
	for _, candidate := range []map[string]any{raw, asMap(raw["file"]), data, asMap(data["file"])} {
		if guid = guidFromURL(firstNonEmpty(str(candidate, "guid"), str(candidate, "fileGuid"))); guid != "" {
			file = candidate
			break
		}
	}
	if guid == "" {
		if location := response.Header.Get("Location"); location != "" {
			guid = guidFromURL(location)
		}
	}
	if guid == "" {
		return templateWriteUnconfirmed("创建请求已受理，响应缺少新文件 GUID", "create-response", map[string]any{"name": name, "status": response.Status})
	}
	if str(file, "name") == "" || str(file, "type") == "" {
		info, err := a.fileInfo(guid)
		if err != nil || str(info, "name") == "" || str(info, "type") == "" {
			message := "创建接口返回了新文件 GUID，但未能读回文件名称和类型"
			if err != nil {
				message += "：" + err.Error()
			}
			return templateWriteUnconfirmed(message, "readback", map[string]any{"guid": guid, "name": name, "created": true})
		}
		file = info
	}
	gotName := str(file, "name")
	if gotName != name {
		return templateWriteUnconfirmed("创建返回的文件名称与请求不一致", "create-response", map[string]any{"guid": guid, "name": gotName, "requestedName": name})
	}
	typ := str(file, "type")
	label := typeLabel(map[string]any{"type": typ})
	if typ == "weblink" {
		label = "网页链接"
	}
	out := map[string]any{"ok": true, "guid": guid, "name": gotName, "type": typ,
		"typeLabel": label, "url": a.urlOf(withGUID(file, guid)), "shareMode": str(file, "shareMode")}
	if a.JSON {
		return a.printJSON(out)
	}
	fmt.Printf("新建完成：%s（%s）\n链接：%s\n", terminalText(str(out, "name")), terminalText(label), terminalText(str(out, "url")))
	return nil
}

func (a *App) cmdLink() error {
	if len(a.Pos) != 3 || a.Pos[0] != "set-url" {
		return usageError("用法：shimo-net link set-url <文件GUID> <新URL>")
	}
	webURL, err := templateWebURL(a.Pos[2])
	if err != nil {
		return err
	}
	guid, err := a.resolveTemplateFile(a.Pos[1])
	if err != nil {
		return err
	}
	path := "/files/" + url.PathEscape(guid)
	response, err := a.templateRequest(path, http.MethodPatch, map[string]any{"webLinkUrl": webURL})
	if err != nil {
		return err
	}
	file, err := a.fileInfo(guid)
	if err != nil {
		return templateWriteUnconfirmed("网页链接修改已受理，但读取结果失败："+err.Error(), "readback", map[string]any{"guid": guid})
	}
	actual := str(file, "webLinkUrl")
	if actual != "" && actual != webURL {
		return templateWriteUnconfirmed("读到的网页地址与请求不一致", "readback", map[string]any{"guid": guid, "webLinkUrl": actual})
	}
	if a.JSON {
		out := map[string]any{"ok": true, "submitted": true, "verified": actual == webURL, "status": response.Status,
			"guid": guid, "url": a.urlOf(withGUID(file, guid)), "requestedWebLinkUrl": webURL}
		if actual != "" {
			out["webLinkUrl"] = actual
		}
		return a.printJSON(out)
	}
	if actual == webURL {
		fmt.Printf("已更新并核对网页地址：%s\n", terminalText(webURL))
	} else {
		fmt.Println("修改已受理，文件详情未返回网页地址")
	}
	return nil
}
