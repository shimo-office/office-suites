package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

func (a *App) cmdCollaborators() error {
	if len(a.Pos) != 2 || a.Pos[0] != "list" {
		return usageError("用法：shimo-net collaborators list <文件链接|GUID>")
	}
	guid := guidFromURL(a.Pos[1])
	if guid == "" {
		return usageError("请提供有效的文件链接或 GUID")
	}
	query := url.Values{"includeInherited": {"false"}, "includeAdmin": {"true"}}
	for _, filter := range []struct{ option, key string }{
		{"--include-inherited", "includeInherited"}, {"--include-admin", "includeAdmin"},
	} {
		if a.has(filter.option) {
			value := a.opt(filter.option)
			if value != "true" && value != "false" {
				return usageError("%s 仅接受 true 或 false", filter.option)
			}
			query.Set(filter.key, value)
		}
	}
	return a.phase4EnterpriseObject("/files/" + guid + "/collaborators?" + query.Encode())
}

func (a *App) cmdPermissions() error {
	if len(a.Pos) != 2 || a.Pos[0] != "get" {
		return usageError("用法：shimo-net permissions get <文件链接|GUID>")
	}
	guid := guidFromURL(a.Pos[1])
	if guid == "" {
		return usageError("请提供有效的文件链接或 GUID")
	}
	return a.phase4EnterpriseObject("/files/" + guid + "/permissions")
}

func (a *App) cmdPermissionRequests() error {
	if len(a.Pos) != 2 || a.Pos[0] != "show" {
		return usageError("用法：shimo-net permission-requests show <申请 ID>")
	}
	id := strings.TrimSpace(a.Pos[1])
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\?#%") {
		return usageError("请提供有效的申请 ID")
	}
	return a.phase4EnterpriseObject("/files/role_applies/" + url.PathEscape(id))
}

func (a *App) cmdHandover() error {
	if len(a.Pos) != 1 || a.Pos[0] != "list" {
		return usageError("用法：shimo-net handover list --user <用户 ID>")
	}
	id := a.opt("--user")
	if !phase4PositiveID(id) {
		return usageError("--user 必须是正整数")
	}
	var files []map[string]any
	if err := a.phase4EnterpriseGet("/teams/handover/user/"+id, &files); err != nil {
		return err
	}
	if files == nil {
		return fmt.Errorf("交接接口未返回文件列表")
	}
	for _, file := range files {
		if str(file, "guid") != "" && str(file, "url") == "" {
			file["url"] = a.urlOf(withFolder(file, boolv(file, "isFolder") || str(file, "type") == "folder"))
		}
	}
	return a.printJSON(map[string]any{"userId": id, "files": files})
}

func (a *App) cmdAuditLog() error {
	if len(a.Pos) != 1 {
		return usageError("用法：shimo-net audit-log list --from <时间> --to <时间> | types")
	}
	switch a.Pos[0] {
	case "types":
		if len(a.Flags) != 0 {
			return usageError("audit-log types 不接受列表筛选参数")
		}
		return a.phase4EnterpriseObject("/teams/audits/classification")
	case "list":
		query, err := a.phase4AuditQuery()
		if err != nil {
			return err
		}
		return a.phase4AuditLogList(query)
	default:
		return usageError("用法：shimo-net audit-log list --from <时间> --to <时间> | types")
	}
}

func (a *App) phase4AuditLogList(query url.Values) error {
	err := a.phase4EnterpriseObject("/teams/audits/logs?" + query.Encode())
	var rejection *phase4EnterpriseHTTPError
	if !errors.As(err, &rejection) || !a.phase4AuditDenied(rejection) {
		return err
	}
	const message = "当前账号没有查看企业操作日志的权限。"
	if a.JSON {
		return a.printJSON(map[string]any{
			"ok": true, "permitted": false, "code": "AUDIT_LOG_FORBIDDEN",
			"httpStatus": rejection.status, "message": message,
		})
	}
	fmt.Println(message)
	return nil
}

func (a *App) phase4AuditDenied(rejection *phase4EnterpriseHTTPError) bool {
	if rejection.status == http.StatusForbidden {
		return true
	}
	// The hosted service can return its generic bad-request code to ordinary
	// team members. Verify their role before treating that response as denial.
	if rejection.status != http.StatusBadRequest || rejection.code != "2" || !sameCredentialOrigin(a.Origin, "https://shimo.net") {
		return false
	}
	me, err := a.usersMe()
	return err == nil && str(me, "teamRole") == "member"
}

func (a *App) phase4AuditQuery() (url.Values, error) {
	from, err := phase4AuditTimestamp(a.opt("--from"), false)
	if err != nil {
		return nil, usageError("--from 请输入 YYYY-MM-DD、RFC3339 或 Unix 秒时间戳")
	}
	to, err := phase4AuditTimestamp(a.opt("--to"), true)
	if err != nil || to < from {
		return nil, usageError("--to 请输入不早于 --from 的 YYYY-MM-DD、RFC3339 或 Unix 秒时间戳")
	}
	query := url.Values{
		"startTimestamp": {strconv.FormatInt(from, 10)},
		"endTimestamp":   {strconv.FormatInt(to, 10)},
		"limit":          {"50"},
	}
	for _, filter := range []struct{ option, key string }{
		{"--limit", "limit"}, {"--last-id", "lastId"}, {"--operator", "operatorId"}, {"--action-id", "actionId"},
	} {
		if a.has(filter.option) {
			value := a.opt(filter.option)
			if !phase4PositiveID(value) {
				return nil, usageError("%s 必须是正整数", filter.option)
			}
			query.Set(filter.key, value)
		}
	}
	if a.has("--file") {
		guid := guidFromURL(a.opt("--file"))
		if guid == "" {
			return nil, usageError("--file 需要有效的文件链接或 GUID")
		}
		query.Set("targetFileId", guid)
	}
	return query, nil
}

func phase4AuditTimestamp(value string, endOfDay bool) (int64, error) {
	if date, err := time.ParseInLocation(time.DateOnly, value, time.Local); err == nil {
		if endOfDay {
			return date.AddDate(0, 0, 1).Unix() - 1, nil
		}
		return date.Unix(), nil
	}
	if timestamp, err := time.Parse(time.RFC3339, value); err == nil {
		return timestamp.Unix(), nil
	}
	return strconv.ParseInt(value, 10, 64)
}

func phase4PositiveID(value string) bool {
	n, err := strconv.ParseUint(value, 10, 64)
	return err == nil && n > 0
}

func (a *App) phase4EnterpriseObject(path string) error {
	var result map[string]any
	if err := a.phase4EnterpriseGet(path, &result); err != nil {
		return err
	}
	if result == nil {
		return fmt.Errorf("接口未返回 JSON 对象")
	}
	return a.printJSON(result)
}

type phase4EnterpriseHTTPError struct {
	status int
	code   string
}

func (e *phase4EnterpriseHTTPError) Error() string {
	return fmt.Sprintf("查询失败（HTTP %d）", e.status)
}

func (a *App) phase4EnterpriseGet(path string, result any) error {
	r, err := a.authRequest(path, http.MethodGet, nil, nil, nil)
	if err != nil {
		return err
	}
	if r.Status != http.StatusOK {
		return &phase4EnterpriseHTTPError{status: r.Status, code: str(asMap(r.Data), "code")}
	}
	if err := decodePhase4JSON(r.Raw, result, false); err != nil {
		return fmt.Errorf("查询接口返回的 JSON 格式不正确")
	}
	return nil
}

type phase4OAuthProfile struct {
	Origin       string `json:"origin"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	APIKey       string `json:"api_key"`
	Scope        string `json:"scope"`
}

type phase4OAuthToken struct {
	TokenType    string      `json:"token_type"`
	AccessToken  string      `json:"access_token"`
	RefreshToken string      `json:"refresh_token,omitempty"`
	ExpiresIn    json.Number `json:"expires_in"`
	Scope        string      `json:"scope"`
}

func (a *App) cmdOAuth() error {
	if len(a.Pos) != 1 || a.Pos[0] != "token" || strings.TrimSpace(a.opt("--profile")) == "" {
		return usageError("用法：shimo-net oauth token --profile <配置文件.json> --user <用户 ID> [--out <令牌文件>]")
	}
	id, err := strconv.ParseInt(a.opt("--user"), 10, 64)
	if err != nil || id <= 0 {
		return usageError("--user 必须是正整数")
	}
	var profile phase4OAuthProfile
	if err := readPhase4IntegrationJSON(a.opt("--profile"), &profile); err != nil {
		return err
	}
	if strings.TrimSpace(profile.ClientID) == "" || strings.TrimSpace(profile.ClientSecret) == "" {
		return usageError("OAuth 配置需要 client_id 与 client_secret")
	}
	profile.Scope = firstNonEmpty(profile.Scope, "read")
	if profile.Scope != "read" && profile.Scope != "write" {
		return usageError("OAuth scope 仅接受 read 或 write")
	}
	if profile.Origin != "" && !sameCredentialOrigin(profile.Origin, a.Origin) {
		return usageError("OAuth 配置的 origin 与 CLI 当前部署不一致")
	}
	if _, err := canonicalCredentialOrigin(a.Origin); err != nil {
		return err
	}
	return a.phase4OAuthIssue(profile, id)
}

func (a *App) phase4OAuthIssue(profile phase4OAuthProfile, id int64) error {
	result := map[string]any{"ok": true}
	var output *os.File
	var saved bool
	if a.has("--out") {
		path := expandHome(a.opt("--out"))
		root, name, err := openPhase4PathParent(path)
		if err != nil {
			return fmt.Errorf("无法打开令牌文件目录：%w", err)
		}
		defer root.Close()
		output, err = root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return fmt.Errorf("无法创建令牌文件：%w", err)
		}
		defer func() {
			if !saved {
				_ = output.Close()
				_ = root.Remove(name)
			}
		}()
		result["path"] = path
	}
	body := map[string]any{"client_id": profile.ClientID, "client_secret": profile.ClientSecret,
		"grant_type": "super_admin", "scope": profile.Scope, "user_id": id}
	headers := map[string]string{"Cookie": ""}
	if profile.APIKey != "" {
		headers["X-Weboffice-Api-Key"] = profile.APIKey
	}
	r, err := a.request("/auth/oauth/token", http.MethodPost, body, nil, headers, "")
	if err != nil {
		return &commandError{Message: "OAuth 请求未获得响应，请先核对签发状态", NoReplay: true}
	}
	if r.Status != http.StatusOK {
		return &commandError{Message: fmt.Sprintf("OAuth 请求失败（HTTP %d）", r.Status), NoReplay: true}
	}
	var token phase4OAuthToken
	if err := decodePhase4JSON(r.Raw, &token, false); err != nil || strings.TrimSpace(token.AccessToken) == "" || !phase4PositiveID(string(token.ExpiresIn)) {
		return &commandError{Message: "OAuth 接口返回的令牌或有效期无效，请先核对签发状态", NoReplay: true}
	}
	if output != nil {
		if err := json.NewEncoder(output).Encode(token); err != nil {
			return &commandError{Message: "令牌已签发，写入令牌文件失败", NoReplay: true}
		}
		if err := output.Close(); err != nil {
			return &commandError{Message: "令牌已签发，保存令牌文件失败", NoReplay: true}
		}
		saved = true
	}
	result["token_type"], result["expires_in"], result["scope"] = token.TokenType, token.ExpiresIn, token.Scope
	return a.printJSON(result)
}

type phase4UploadCallbackInput struct {
	Key    string          `json:"key"`
	Bucket string          `json:"bucket"`
	Token  string          `json:"token"`
	Size   json.RawMessage `json:"size"`
}

func (a *App) cmdUploadCallback() error {
	if len(a.Pos) != 1 || a.Pos[0] != "callback" || strings.TrimSpace(a.opt("--input")) == "" || a.has("--to") {
		return usageError("用法：shimo-net upload callback --input <回调参数.json>")
	}
	var input phase4UploadCallbackInput
	if err := readPhase4IntegrationJSON(a.opt("--input"), &input); err != nil {
		return err
	}
	if strings.TrimSpace(input.Key) == "" || strings.TrimSpace(input.Bucket) == "" || strings.TrimSpace(input.Token) == "" {
		return usageError("回调 JSON 需要 key、bucket 和 token")
	}
	size := string(input.Size)
	if len(size) > 0 && size[0] == '"' {
		_ = json.Unmarshal(input.Size, &size)
	}
	if _, err := strconv.ParseUint(size, 10, 64); err != nil {
		return usageError("回调 JSON 的 size 必须是非负整数或对应的数字字符串")
	}
	response, err := a.submitUploadCallback(input)
	if err != nil {
		return err
	}
	result := map[string]any{"ok": true, "httpStatus": response.Status, "key": input.Key, "bucket": input.Bucket}
	if guid := str(asMap(response.Data), "guid"); guid != "" {
		result["guid"] = guid
	}
	return a.printJSON(result)
}

func (a *App) submitUploadCallback(input phase4UploadCallbackInput) (*Response, error) {
	r, err := a.request("/files/upload/post_policy/callback/s3", http.MethodPost, input, nil, nil, "")
	if err != nil {
		return nil, phase4UploadCallbackFailure("上传回调未获得响应")
	}
	if r.Status != http.StatusOK {
		failure := phase4UploadCallbackFailure(fmt.Sprintf("上传回调失败（HTTP %d）", r.Status))
		if detail, ok := failure.(*commandError); ok {
			if code := str(asMap(r.Data), "code"); phase4PositiveID(code) {
				detail.Result["serverCode"] = code
			}
		}
		return nil, failure
	}
	if len(bytes.TrimSpace(r.Raw)) != 0 {
		result := asMap(r.Data)
		if result == nil {
			return nil, phase4UploadCallbackFailure("上传回调返回的 JSON 格式不正确")
		}
		for _, field := range []string{"code", "status"} {
			if code := str(result, field); code != "" && code != "0" {
				return nil, phase4UploadCallbackFailure("服务器拒绝上传回调")
			}
		}
	}
	return r, nil
}

func phase4UploadCallbackFailure(message string) error {
	return &commandError{
		Message: message + "，请核对对象登记状态",
		Result: map[string]any{
			"stage": "upload-callback", "mutationAttempted": true, "mayHaveApplied": true, "noReplay": true,
		},
		NoReplay: true,
	}
}

func readPhase4IntegrationJSON(path string, dest any) error {
	data, err := readPhase4LocalJSON(path)
	if err != nil {
		return fmt.Errorf("无法读取集成配置文件：%w", err)
	}
	if err := decodePhase4JSON(data, dest, true); err != nil {
		return usageError("集成配置文件的 JSON 格式或字段无效")
	}
	return nil
}

func decodePhase4JSON(data []byte, dest any, strict bool) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if strict {
		decoder.DisallowUnknownFields()
	}
	if err := decoder.Decode(dest); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("预期单个 JSON 值")
	}
	return nil
}
