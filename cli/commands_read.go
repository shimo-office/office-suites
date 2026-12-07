package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"sync"
)

func (a *App) probeOrigin(origin string) (int, error) {
	o, err := normalizeOrigin(origin)
	if err != nil {
		return 0, err
	}
	// /users/me 未登录时在 shimo.net 返回 404（找不到该用户），不能用来判断站点。
	// 用无需登录的 auth/register/is_new 探测，避免把正常实例误判成官网。
	req, _ := http.NewRequest("GET", o+"/api/v1/auth/register/is_new", nil)
	req.Header.Set("x-requested-with", "XMLHttpRequest")
	req.Header.Set("user-agent", "shimo-net/"+version)
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("连不上 %s：%w", origin, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == http.StatusOK {
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		trimmed := strings.TrimSpace(string(body))
		if strings.Contains(ct, "json") || strings.HasPrefix(trimmed, "{") {
			return http.StatusOK, nil
		}
		return 0, fmt.Errorf("网址可达但接口返回 HTML，请确认是石墨办公套件地址：%s", origin)
	}
	return resp.StatusCode, nil
}

func (a *App) cmdInit() error {
	origin := a.opt("--origin")
	if origin == "" {
		origin = a.Origin
	}
	status, err := a.validateAndSaveOrigin(origin)
	if err != nil {
		return err
	}
	if a.JSON && !a.has("--login") {
		return a.printJSON(map[string]any{"ok": true, "origin": a.Origin, "status": status, "configFile": configPath()})
	}
	fmt.Printf("产品网址：%s\n", terminalText(a.Origin))
	fmt.Printf("配置已保存：%s\n", terminalText(configPath()))
	fmt.Printf("接口可达（HTTP %d）。下一步：shimo-net login\n", status)
	if a.has("--login") {
		return a.cmdLogin()
	}
	return nil
}

func (a *App) validateAndSaveOrigin(value string) (int, error) {
	origin, err := normalizeOrigin(value)
	if err != nil {
		return 0, err
	}
	status, err := a.probeOrigin(origin)
	if err != nil {
		return status, err
	}
	if status != 200 && status != 401 && status != 403 {
		return status, fmt.Errorf("网址可达但接口返回 HTTP %d，请确认是石墨办公套件地址：%s", status, origin)
	}
	return status, a.setOrigin(origin)
}

func (a *App) cmdConfig() error {
	sub := "show"
	if len(a.Pos) > 0 {
		sub = a.Pos[0]
	}
	switch sub {
	case "show", "get", "list":
		o := map[string]any{"origin": a.Origin, "source": a.OriginSource, "configFile": configPath(),
			"savedAt": readConfig()["savedAt"]}
		if os.Getenv("SHIMO_NET_ORIGIN") != "" {
			o["envOverride"] = "SHIMO_NET_ORIGIN"
		}
		if a.JSON {
			return a.printJSON(o)
		}
		fmt.Printf("产品网址：%s（来源：%s）\n", terminalText(a.Origin), terminalText(a.OriginSource))
		fmt.Printf("配置文件：%s\n", terminalText(configPath()))
		if os.Getenv("SHIMO_NET_ORIGIN") != "" {
			fmt.Printf("环境变量：SHIMO_NET_ORIGIN=%s（优先级最高）\n", terminalText(a.Origin))
		}
		return nil
	case "set", "use":
		v := ""
		if len(a.Pos) > 1 {
			v = a.Pos[1]
		}
		if v == "" {
			v = a.opt("--origin")
		}
		if v == "" {
			return errors.New("用法：shimo-net config set <https://产品域名>")
		}
		status, err := a.validateAndSaveOrigin(v)
		if err != nil {
			return err
		}
		if a.JSON {
			return a.printJSON(map[string]any{"ok": true, "origin": a.Origin, "status": status, "configFile": configPath()})
		}
		fmt.Printf("已保存：%s（HTTP %d）\n", terminalText(a.Origin), status)
		return nil
	case "clear", "reset":
		cfg := readConfig()
		delete(cfg, "origin")
		b, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.MkdirAll(stateDir(), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(configPath(), append(b, '\n'), 0o600); err != nil {
			return err
		}
		fmt.Println("已清除 config.json 里的 origin；如设置了 SHIMO_NET_ORIGIN，仍以环境变量为准")
		return nil
	default:
		return errors.New("用法：shimo-net config [show|set <url>|clear]")
	}
}

func (a *App) cmdWhoami() error {
	me, err := a.usersMe()
	if err != nil {
		return err
	}
	me = deepRepairMojibake(me).(map[string]any)
	if a.JSON {
		return a.printJSON(me)
	}
	fmt.Printf("%s <%s>（id %s）\n", terminalText(str(me, "name")), terminalText(str(me, "email")), terminalText(str(me, "id")))
	return nil
}

func (a *App) usersMe() (map[string]any, error) {
	r, err := a.authRequest("/users/me", "GET", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("登录已过期或不可用（HTTP %d）", r.Status)
	}
	m, _ := r.Data.(map[string]any)
	return m, nil
}

func (a *App) cmdDoctor() error {
	// Resolve the effective session first.  On a machine that only has a Chrome
	// login, this triggers the browser bridge before the checks are built.
	_, _ = a.requestCookie()
	chrome, _ := findChrome()
	storageLabel := "macOS Keychain"
	if runtime.GOOS == "windows" {
		storageLabel = "Windows Credential Manager"
	}
	storage := map[string]string{"keychain": storageLabel, "file": "本机文件 0600", "env": "环境变量 SHIMO_NET_COOKIE", "session": "共享会话（本机多 Agent 共用）"}[credSource()]
	if storage == "" {
		storage = "未登录"
	}
	agentBrowser, _ := exec.LookPath("agent-browser")
	o := map[string]any{"version": version, "runtime": runtime.Version(), "chrome": chrome, "agentBrowser": agentBrowser, "home": stateDir(),
		"origin": a.Origin, "originSource": a.OriginSource, "configFile": nil, "credentialsFile": nil, "storage": storage}
	if _, err := os.Stat(configPath()); err == nil {
		o["configFile"] = configPath()
	}
	if _, err := os.Stat(credPath()); err == nil {
		o["credentialsFile"] = credPath()
	}

	checks := []map[string]any{}
	add := func(name string, ok bool, detail string) {
		checks = append(checks, map[string]any{"name": name, "ok": ok, "detail": detail})
	}
	add("runtime", runtime.Version() != "", runtime.Version())
	add("chrome", chrome != "", chrome)
	_, originErr := normalizeOrigin(a.Origin)
	add("origin", originErr == nil, a.Origin)
	add("credentials", storage != "未登录", storage)
	account := ""
	if me, err := a.usersMe(); err == nil {
		account = fmt.Sprintf("%s <%s>（id %s）", str(me, "name"), str(me, "email"), str(me, "id"))
		add("account", true, account)
	} else {
		account = err.Error()
		add("account", false, account)
	}
	o["account"] = account

	ok := true
	for _, c := range checks {
		if !boolv(c, "ok") {
			ok = false
		}
	}
	o["ok"] = ok
	o["checks"] = checks

	if a.JSON {
		if !ok {
			return &commandError{Message: "doctor: 有检查项未通过", Result: o, NoReplay: true}
		}
		return a.printJSON(o)
	}
	for _, k := range []string{"version", "runtime", "chrome", "agentBrowser", "home", "origin", "originSource", "configFile", "credentialsFile", "storage", "account"} {
		if v := o[k]; v != nil {
			fmt.Printf("%s: %s\n", k, terminalText(fmt.Sprint(v)))
		}
	}
	fmt.Println("检查项：")
	for _, c := range checks {
		mark := "🟢"
		if !boolv(c, "ok") {
			mark = "🔴"
		}
		fmt.Printf("  %s   %-12s  %s\n", mark, terminalText(str(c, "name")), terminalText(str(c, "detail")))
	}
	if !ok {
		fmt.Println("结果： 🔴 doctor: FAIL")
		return errors.New("doctor: 有检查项未通过")
	}
	fmt.Println("结果： 🟢 doctor: OK")
	return nil
}

func (a *App) cmdSearch() error {
	if len(a.Pos) != 1 || strings.TrimSpace(a.Pos[0]) == "" {
		return usageError("用法：shimo-net search <关键词> [--limit 20]")
	}
	keyword := a.Pos[0]
	limit, err := positiveOption(a, "--limit", 20)
	if err != nil {
		return err
	}
	body, err := a.searchRequest(keyword, limit)
	if err != nil {
		return err
	}
	r, err := a.authRequest("/search/files", "POST", body, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != 200 {
		return fmt.Errorf("搜索失败：HTTP %d %s", r.Status, snippet(r.Raw))
	}
	dm := asMap(r.Data)
	results, ok := dm["results"].([]any)
	if !ok {
		return errors.New("搜索响应缺少 results 列表")
	}
	out := []map[string]any{}
	truncated := false
	for _, item := range results {
		im := asMap(item)
		s := asMap(im["source"])
		if str(s, "guid") == "" {
			continue
		}
		isFolder := boolv(s, "isFolder") || str(s, "type") == "folder"
		f := map[string]any{
			"guid": str(s, "guid"), "name": str(s, "name"), "type": str(s, "type"),
			"isFolder": isFolder, "isSpace": boolv(s, "isSpace"), "shareMode": str(s, "shareMode"),
			"updatedAt": s["updatedAt"], "path": joinAncestors(asSlice(s["ancestors"])),
		}
		f["url"] = str(im, "url")
		f["url"] = a.urlOf(withFolder(f, isFolder))
		for _, key := range []string{"createdAt", "userId"} {
			if value, ok := s[key]; ok {
				f[key] = value
			}
		}
		if !a.has("--page-size") && len(out) >= limit {
			truncated = true
			break
		}
		out = append(out, f)
	}
	if a.JSON {
		return a.printJSON(map[string]any{"keyword": keyword, "count": len(out), "results": out, "next": str(dm, "next"), "truncated": truncated})
	}
	fmt.Printf("搜索「%s」：%d 条\n\n", terminalText(keyword), len(out))
	for i, f := range out {
		fmt.Println(fileRow(f, i))
	}
	if truncated {
		fmt.Println("已达到本地返回上限。使用 --page-size 保留服务器整页结果。")
	}
	if next := str(dm, "next"); next != "" {
		fmt.Printf("下一页参数 --params %q\n", terminalText(next))
	}
	return nil
}

func (a *App) listSpaces(limit int) ([]map[string]any, error) {
	return a.spaceList(limit, "", false)
}

func (a *App) spaceList(limit int, orderBy string, pinned bool) ([]map[string]any, error) {
	out := []map[string]any{}
	const spaces = "/files/spaces"
	endpoint := spaces
	if pinned {
		endpoint = "/files/pinned_spaces"
	}
	query := url.Values{}
	cursors := map[string]bool{}
	for i := 0; i < 1000; i++ {
		if orderBy != "" {
			query.Set("orderBy", orderBy)
			query.Set("limit", "100")
		}
		path := endpoint
		if len(query) != 0 {
			path += "?" + query.Encode()
		}
		r, err := a.authRequest(path, "GET", nil, nil, nil)
		if err != nil {
			return nil, err
		}
		if r.Status != 200 {
			return nil, fmt.Errorf("读取空间列表失败：HTTP %d", r.Status)
		}
		j := asMap(r.Data)
		items := asSlice(j["spaces"])
		if items == nil {
			return nil, errors.New("空间列表响应格式无效")
		}
		for _, item := range items {
			s := asMap(item)
			guid := str(s, "guid")
			if guid == "" {
				return nil, errors.New("空间列表缺少空间 GUID")
			}
			out = append(out, map[string]any{"guid": guid, "name": str(s, "name"),
				"url":     a.urlOf(map[string]any{"guid": guid, "isSpace": true}),
				"isSpace": true, "role": str(s, "role"),
				"updatedAt": firstNonEmptyVal(s["updatedAt"], asMap(s["updated"])["time"]), "fileSize": s["fileSize"]})
			if limit > 0 && len(out) >= limit {
				return out, nil
			}
		}
		next := str(j, "next")
		if pinned || next == "" {
			return out, nil
		}
		if cursors[next] {
			return nil, errors.New("空间列表返回重复分页游标，扫描未完成")
		}
		cursors[next] = true
		// 兼容旧部署返回的查询参数串。私有部署 1.8 返回需单独编码的游标。
		legacy := strings.TrimPrefix(next, "?")
		if strings.HasPrefix(legacy, "page=") || strings.HasPrefix(legacy, "pageParam=") {
			query, err = url.ParseQuery(legacy)
			if err != nil {
				return nil, errors.New("空间列表分页参数无效")
			}
		} else {
			query = url.Values{"pageParam": {next}}
		}
	}
	return out, errors.New("空间列表分页超过安全上限，扫描未完成")
}

func (a *App) cmdSpacesList() error {
	limit := intArg(a.opt("--limit"), 300)
	orderBy, pinned := a.opt("--order-by"), a.has("--pinned")
	if pinned && a.has("--order-by") {
		return usageError("已置顶空间列表不支持 --order-by")
	}
	if a.has("--order-by") {
		switch orderBy {
		case "sharedAt", "sharedAt+asc", "sharedAt+desc", "updatedAt", "updatedAt+asc", "updatedAt+desc",
			"createdAt", "createdAt+asc", "createdAt+desc", "name", "name+asc", "name+desc", "admin", "admin+asc", "admin+desc":
		default:
			return usageError("--order-by 需要团队空间 API 支持的排序字段")
		}
	}
	out, err := a.spaceList(limit, orderBy, pinned)
	if err != nil {
		return err
	}
	if a.JSON {
		return a.printJSON(map[string]any{"count": len(out), "spaces": out})
	}
	label := "我参与的空间"
	if pinned {
		label = "已置顶的空间"
	}
	fmt.Printf("%s：%d 个\n\n", label, len(out))
	for i, s := range out {
		fmt.Printf("%3d. %s\n     %s\n     guid=%s", i+1, terminalText(str(s, "name")), terminalText(str(s, "url")), terminalText(str(s, "guid")))
		if str(s, "role") != "" {
			fmt.Printf("  角色=%s", terminalText(str(s, "role")))
		}
		if fmtTime(s["updatedAt"]) != "" {
			fmt.Printf("  更新=%s", terminalText(fmtTime(s["updatedAt"])))
		}
		fmt.Println()
	}
	return nil
}

func (a *App) fileInfo(guid string) (map[string]any, error) {
	r, err := a.authRequest("/files/"+url.PathEscape(guid), "GET", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("读取文件信息失败：HTTP %d", r.Status)
	}
	m, _ := r.Data.(map[string]any)
	return m, nil
}

func (a *App) ancestors(guid string) ([]map[string]any, error) {
	r, err := a.authRequest("/files/"+url.PathEscape(guid)+"/ancestors", "GET", nil, nil, nil)
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("读取所在路径失败：HTTP %d", r.Status)
	}
	m := asMap(r.Data)
	out := []map[string]any{}
	for _, it := range asSlice(m["ancestors"]) {
		x := asMap(it)
		u := str(x, "url")
		if strings.HasPrefix(u, "/") {
			u = a.Origin + u
		} else {
			u = a.urlOf(withFolder(x, true))
		}
		out = append(out, map[string]any{"guid": str(x, "guid"), "name": str(x, "name"),
			"isFolder": boolv(x, "isFolder"), "isSpace": boolv(x, "isSpace"), "url": u})
	}
	return out, nil
}

func (a *App) listFolder(target string, limit int) ([]map[string]any, error) {
	out := []map[string]any{}
	_, err := a.walkFolder(target, func(row map[string]any) bool {
		out = append(out, row)
		return limit <= 0 || len(out) < limit
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func folderNextURL(page map[string]any) string {
	switch next := page["nextURL"].(type) {
	case string:
		return next
	case map[string]any:
		return firstNonEmpty(str(next, "url"), str(next, "nextURL"))
	}
	return ""
}

// walkFolder reports whether every page was visited. The visitor can stop at a
// file budget without treating intervening folders as scanned files.
func (a *App) walkFolder(target string, visit func(map[string]any) bool) (bool, error) {
	guid, err := a.resolveTarget(target)
	if err != nil {
		return false, err
	}
	if guid == "" {
		guid = "Desktop"
	}
	path := "/files?folder=" + url.QueryEscape(guid)
	for i := 0; i < 1000; i++ {
		r, err := a.authRequest(path, "GET", nil, nil, nil)
		if err != nil {
			return false, err
		}
		if r.Status != 200 {
			return false, fmt.Errorf("读取文件夹失败：HTTP %d", r.Status)
		}
		j := asMap(r.Data)
		rows := asSlice(j["list"])
		for index, item := range rows {
			row := a.listedFile(asMap(item))
			if !visit(row) {
				return index == len(rows)-1 && folderNextURL(j) == "", nil
			}
		}
		next := folderNextURL(j)
		if next == "" {
			return true, nil
		}
		base, _ := url.Parse(strings.TrimRight(a.Origin, "/") + "/api/v1" + path)
		ref, err := url.Parse(next)
		if err != nil {
			return false, fmt.Errorf("文件夹分页链接无效：%w", err)
		}
		resolved := base.ResolveReference(ref)
		if resolved.User != nil || resolved.Fragment != "" || !sameCredentialOrigin(resolved.String(), a.Origin) {
			return false, errors.New("文件夹分页链接必须属于当前登录站点")
		}
		originURL, _ := url.Parse(a.Origin)
		nextPath := strings.TrimPrefix(resolved.Path, strings.TrimRight(originURL.Path, "/"))
		nextPath = strings.TrimPrefix(nextPath, "/api/v1")
		if nextPath != "/files" {
			return false, errors.New("文件夹分页链接不是文件列表接口")
		}
		path = nextPath
		if resolved.RawQuery != "" {
			path += "?" + resolved.RawQuery
		}
	}
	return false, errors.New("文件夹分页超过安全上限，扫描未完成")
}

func (a *App) cmdLs() error {
	since, err := parseSince(a.opt("--since"))
	if err != nil {
		return err
	}
	limit, err := positiveOption(a, "--limit", 200)
	if err != nil {
		return err
	}
	result := map[string]any{"since": a.opt("--since")}
	var rows []map[string]any
	if a.has("--type") || a.has("--file-type") || a.has("--last-timestamp") || a.has("--tag-id") || a.has("--tag-type") {
		var page map[string]any
		rows, page, err = a.scopedFileList(limit)
		for key, value := range page {
			result[key] = value
		}
	} else {
		if len(a.Pos) != 1 {
			return usageError("用法：shimo-net ls <文件夹|空间> 或 ls --type used|shared|fileTag")
		}
		rows, err = a.listFolder(a.Pos[0], limit)
		result["target"] = a.Pos[0]
	}
	if err != nil {
		return err
	}
	if since > 0 {
		filtered := rows[:0]
		for _, f := range rows {
			if timeOf(f["updatedAt"]) >= since {
				filtered = append(filtered, f)
			}
		}
		rows = filtered
	}
	if a.JSON {
		result["count"], result["files"] = len(rows), rows
		return a.printJSON(result)
	}
	fmt.Printf("共 %d 项：\n\n", len(rows))
	for i, f := range rows {
		fmt.Println(fileRow(f, i))
	}
	if next := str(result, "nextLastTimestamp"); next != "" {
		fmt.Printf("下一页参数 --last-timestamp %s\n", terminalText(next))
	}
	return nil
}

func (a *App) cmdInfo() error {
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net info <文件/文件夹链接|guid|@别名>")
	}
	guid, err := a.resolveTarget(a.Pos[0])
	if err != nil {
		return err
	}
	if guid == "Desktop" {
		if a.JSON {
			return a.printJSON(map[string]any{"guid": "Desktop", "name": "我的桌面", "kind": "desktop"})
		}
		fmt.Println("我的桌面")
		return nil
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return err
	}
	chain, _ := a.ancestors(guid)
	path := []string{}
	for _, x := range chain {
		path = append(path, str(x, "name"))
	}
	o := map[string]any{"guid": guid, "name": str(info, "name"), "type": str(info, "type"),
		"typeLabel": typeLabel(info), "isFolder": boolv(info, "isFolder"), "isCloudFile": boolv(info, "isCloudFile"),
		"shareMode": str(info, "shareMode"), "updatedAt": info["updatedAt"], "fileSize": info["fileSize"],
		"url": a.urlOf(withGUID(info, guid)), "path": strings.Join(path, " / "), "ancestors": chain}
	if a.JSON {
		return a.printJSON(o)
	}
	fmt.Printf("名称：%s\n", terminalText(str(o, "name")))
	fmt.Printf("类型：%s（%s）%s\n", terminalText(str(o, "typeLabel")), terminalText(str(o, "type")), map[bool]string{true: " · 云文件", false: ""}[boolv(o, "isCloudFile")])
	fmt.Printf("链接：%s\n", terminalText(str(o, "url")))
	fmt.Printf("权限：%s（%s）\n", terminalText(str(o, "shareMode")), shareModes[str(o, "shareMode")])
	if str(o, "path") != "" {
		fmt.Printf("路径：%s\n", terminalText(str(o, "path")))
	}
	if fmtTime(o["updatedAt"]) != "" {
		fmt.Printf("更新：%s\n", terminalText(fmtTime(o["updatedAt"])))
	}
	return nil
}

func (a *App) cmdAudit() error {
	if len(a.Pos) == 0 {
		return errors.New("用法：shimo-net audit <文件夹/空间链接|guid|@别名> [--limit 200]")
	}
	limit := intArg(a.opt("--limit"), 200)
	files, err := a.listFolder(a.Pos[0], limit)
	if err != nil {
		return err
	}
	items := []map[string]any{}
	for _, f := range files {
		if !boolv(f, "isFolder") && !boolv(f, "isSpace") {
			items = append(items, f)
		}
	}
	results := make([]map[string]any, len(items))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, f := range items {
		wg.Add(1)
		go func(i int, f map[string]any) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			info, err := a.fileInfo(str(f, "guid"))
			if err != nil {
				results[i] = map[string]any{"guid": str(f, "guid"), "name": str(f, "name"), "type": str(f, "type"), "url": str(f, "url"), "shareMode": "unknown", "error": err.Error()}
				return
			}
			results[i] = map[string]any{"guid": str(f, "guid"), "name": str(info, "name"), "type": str(info, "type"),
				"url": a.urlOf(withGUID(info, str(f, "guid"))), "shareMode": str(info, "shareMode")}
		}(i, f)
	}
	wg.Wait()
	sort.Slice(results, func(i, j int) bool { return str(results[i], "name") < str(results[j], "name") })
	groups := map[string][]map[string]any{"public": {}, "enterprise": {}, "private": {}, "unknown": {}}
	for _, r := range results {
		mode := str(r, "shareMode")
		switch {
		case mode == "readonly" || mode == "commentable" || mode == "editable":
			groups["public"] = append(groups["public"], r)
		case mode == "enterprise_readonly" || mode == "enterprise_commentable" || mode == "enterprise_editable":
			groups["enterprise"] = append(groups["enterprise"], r)
		case mode == "private":
			groups["private"] = append(groups["private"], r)
		default:
			groups["unknown"] = append(groups["unknown"], r)
		}
	}
	truncated := limit > 0 && len(files) >= limit
	o := map[string]any{"target": a.Pos[0], "count": len(results), "limit": limit, "truncated": truncated, "groups": groups, "results": results, "complete": !truncated && len(groups["unknown"]) == 0}
	var incomplete error
	if len(groups["unknown"]) > 0 || truncated {
		incomplete = &commandError{Message: fmt.Sprintf("权限巡检不完整：未知 %d 项，截断=%t；不能将未核实权限视为私有", len(groups["unknown"]), truncated), Result: o, NoReplay: true}
	}
	if a.JSON {
		if incomplete != nil {
			return incomplete
		}
		return a.printJSON(o)
	}
	fmt.Printf("权限巡检：%d 个文件\n", len(results))
	if truncated {
		fmt.Printf("注意：已达到 --limit %d，结果可能被截断；需要完整巡检请调大 --limit。\n", limit)
	}
	fmt.Printf("  公开链接：%d   企业内：%d   私有：%d   未知：%d\n\n", len(groups["public"]), len(groups["enterprise"]), len(groups["private"]), len(groups["unknown"]))
	if len(groups["public"]) > 0 {
		fmt.Println("公开可访问（建议收回或确认）：")
		for _, f := range groups["public"] {
			fmt.Printf("  ! %s  [%s]  %s\n", terminalText(str(f, "name")), terminalText(str(f, "shareMode")), terminalText(str(f, "url")))
		}
		fmt.Println()
	}
	fmt.Println("全部：")
	for _, f := range results {
		mark := "·"
		mode := str(f, "shareMode")
		if mode == "readonly" || mode == "commentable" || mode == "editable" {
			mark = "!"
		}
		fmt.Printf("  %s %s  [%s]\n", mark, terminalText(str(f, "name")), terminalText(mode))
	}
	if len(groups["public"]) > 0 {
		links := []string{}
		for _, f := range groups["public"] {
			links = append(links, `"`+str(f, "url")+`"`)
		}
		fmt.Printf("\n权限变更禁止由 CLI 执行，请打开石墨网页逐项确认并收回：%s\n", terminalText(strings.Join(links, " ")))
	}
	return incomplete
}

func (a *App) resolveTarget(spec string) (string, error) {
	s := strings.TrimSpace(spec)
	if s == "" {
		return "Desktop", nil
	}
	if strings.EqualFold(s, "desktop") || s == "桌面" || s == "我的桌面" {
		return "Desktop", nil
	}
	alias := strings.TrimPrefix(s, "@")
	favs := loadFav()
	if v, ok := favs[alias]; ok {
		if g := guidFromURL(str(v, "url")); g != "" {
			return g, nil
		}
	}
	if g := guidFromURL(s); g != "" {
		return g, nil
	}
	spaces, err := a.listSpaces(3000)
	if err == nil {
		for _, sp := range spaces {
			if str(sp, "name") == s {
				return str(sp, "guid"), nil
			}
		}
	}
	return "", fmt.Errorf("认不出这个位置：%s（可传链接、guid、desktop 或 @别名；用 `shimo-net fav list` 看已有别名）", s)
}

func (a *App) describeTarget(guid string) map[string]any {
	if guid == "" || guid == "Desktop" {
		return map[string]any{"guid": "Desktop", "name": "我的桌面", "kind": "desktop"}
	}
	info, err := a.fileInfo(guid)
	if err != nil {
		return map[string]any{"guid": guid, "name": nil, "kind": "unknown"}
	}
	kind := str(info, "type")
	if boolv(info, "isSpace") {
		kind = "space"
	} else if boolv(info, "isFolder") {
		kind = "folder"
	}
	return map[string]any{"guid": guid, "name": str(info, "name"), "kind": kind, "url": a.urlOf(withGUID(info, guid))}
}

func withGUID(f map[string]any, guid string) map[string]any {
	out := map[string]any{}
	for k, v := range f {
		out[k] = v
	}
	out["guid"] = guid
	return out
}

func withFolder(f map[string]any, isFolder bool) map[string]any {
	out := map[string]any{}
	for k, v := range f {
		out[k] = v
	}
	out["isFolder"] = isFolder
	return out
}

func intArg(v string, def int) int {
	if v == "" {
		return def
	}
	var n int
	_, err := fmt.Sscanf(v, "%d", &n)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func snippet(b []byte) string {
	s := string(b)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func fileRow(f map[string]any, i int) string {
	badge := typeLabel(f)
	path := ""
	if p := str(f, "path"); p != "" {
		path = "  （" + p + "）"
	}
	extra := ""
	if fmtTime(f["updatedAt"]) != "" {
		extra += "  更新=" + fmtTime(f["updatedAt"])
	}
	if str(f, "shareMode") != "" {
		extra += "  权限=" + str(f, "shareMode")
	}
	return fmt.Sprintf("%2d. [%s] %s%s\n    %s\n    guid=%s%s", i+1, terminalText(badge), terminalText(str(f, "name")), terminalText(path), terminalText(str(f, "url")), terminalText(str(f, "guid")), terminalText(extra))
}

func joinAncestors(arr []any) string {
	names := []string{}
	for _, x := range arr {
		if n := str(asMap(x), "name"); n != "" {
			names = append(names, n)
		}
	}
	return strings.Join(names, " / ")
}
