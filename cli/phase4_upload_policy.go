package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const uploadCallbackPath = "/api/v1/files/upload/post_policy/callback/s3"

type phase4PostPolicy struct {
	Origin    string `json:"origin"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	Guid      string `json:"guid"`
	UploadURL struct {
		URL      string            `json:"url"`
		FormData map[string]string `json:"formData"`
	} `json:"uploadUrl"`
	SelfCallback struct {
		Enable      bool   `json:"enable"`
		Path        string `json:"path"`
		ContentType string `json:"contentType"`
		Body        struct {
			Key    string `json:"key"`
			Bucket string `json:"bucket"`
			Token  string `json:"token"`
		} `json:"body"`
	} `json:"selfCallback"`
}

func openPolicyUploadFile(path string) (*os.File, os.FileInfo, string, error) {
	root, name, err := openPhase4PathParent(expandHome(path))
	if err != nil {
		return nil, nil, "", err
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, "", err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		file.Close()
		return nil, nil, "", usageError("上传文件必须是非空普通文件")
	}
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil {
		file.Close()
		return nil, nil, "", err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, nil, "", err
	}
	return file, info, hex.EncodeToString(hash.Sum(nil)), nil
}

func validatePostPolicy(p *phase4PostPolicy) error {
	u, err := url.Parse(p.UploadURL.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") || len(p.UploadURL.FormData) == 0 || p.Guid == "" {
		return usageError("上传策略缺少有效 guid、uploadUrl.url 或 formData")
	}
	if _, ok := p.UploadURL.FormData["file"]; ok {
		return usageError("上传策略的 formData 不能包含 file 字段")
	}
	if p.SelfCallback.Enable {
		b := p.SelfCallback.Body
		callbackURL, callbackErr := url.Parse(p.SelfCallback.Path)
		validPath := callbackErr == nil && callbackURL.Path == uploadCallbackPath && callbackURL.RawQuery == "" && callbackURL.Fragment == "" && callbackURL.User == nil && (p.SelfCallback.Path == uploadCallbackPath || (callbackURL.IsAbs() && sameCredentialOrigin(p.SelfCallback.Path, p.Origin)))
		if !validPath || p.SelfCallback.ContentType != "application/json" || strings.TrimSpace(b.Key) == "" || strings.TrimSpace(b.Bucket) == "" || strings.TrimSpace(b.Token) == "" {
			return usageError("上传策略的 selfCallback 参数不完整或路径不支持")
		}
	}
	return nil
}

func (a *App) cmdUploadPostPolicy() error {
	if len(a.Pos) != 2 || a.opt("--to") == "" || a.opt("--out") == "" {
		return usageError("用法：shimo-net upload post-policy <本地文件> --to <位置> --out <新策略.json>")
	}
	if err := a.templateOptions("--to --out"); err != nil {
		return err
	}
	file, info, hash, err := openPolicyUploadFile(a.Pos[1])
	if err != nil {
		return err
	}
	defer file.Close()
	parent, err := a.resolveTarget(a.opt("--to"))
	if err != nil {
		return err
	}
	root, name, err := openPhase4PathParent(expandHome(a.opt("--out")))
	if err != nil {
		return err
	}
	defer root.Close()
	output, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("无法创建上传策略文件：%w", err)
	}
	saved := false
	defer func() {
		output.Close()
		if !saved {
			root.Remove(name)
		}
	}()
	headers := map[string]string{"x-file-parent-guid": parent, "x-file-size": strconv.FormatInt(info.Size(), 10), "x-file-type": strings.TrimPrefix(strings.ToLower(filepath.Ext(info.Name())), ".")}
	r, err := a.authRequest("/files/upload/post_policy?encodedFileName="+url.QueryEscape(info.Name()), http.MethodPost, nil, nil, headers)
	if err != nil {
		return phase4PolicyFailure("申请上传未获得有效响应", "upload-policy")
	}
	if r.Status != http.StatusOK {
		return phase4PolicyFailure(fmt.Sprintf("申请上传失败（HTTP %d）", r.Status), "upload-policy")
	}
	var p phase4PostPolicy
	if err := decodePhase4JSON(r.Raw, &p, false); err != nil {
		return phase4PolicyFailure("申请上传返回格式无效", "upload-policy")
	}
	p.Origin = a.Origin
	if err := validatePostPolicy(&p); err != nil {
		return phase4PolicyFailure("申请上传返回的策略不完整", "upload-policy")
	}
	p.Origin, p.Name, p.Size, p.SHA256 = a.Origin, info.Name(), info.Size(), hash
	if err := json.NewEncoder(output).Encode(p); err != nil {
		return phase4PolicyFailure("策略已申请，保存失败", "upload-policy-save")
	}
	if err := output.Close(); err != nil {
		return phase4PolicyFailure("策略已申请，保存失败", "upload-policy-save")
	}
	saved = true
	return a.printJSON(map[string]any{"ok": true, "uploadGuid": p.Guid, "size": p.Size, "policyFile": a.opt("--out"), "selfCallback": p.SelfCallback.Enable, "uploaded": false, "next": "upload send <同一文件> --policy <本策略文件>"})
}

func phase4PolicyFailure(message, stage string) error {
	return &commandError{Message: message + "；请核对上传状态，避免重复操作", NoReplay: true, Result: map[string]any{"stage": stage, "mutationAttempted": true, "mayHaveApplied": true, "noReplay": true}}
}

func (a *App) cmdUploadSend() error {
	if len(a.Pos) != 2 || a.opt("--policy") == "" {
		return usageError("用法：shimo-net upload send <本地文件> --policy <策略.json>")
	}
	if err := a.templateOptions("--policy"); err != nil {
		return err
	}
	var p phase4PostPolicy
	if err := readPhase4IntegrationJSON(a.opt("--policy"), &p); err != nil {
		return err
	}
	if !sameCredentialOrigin(p.Origin, a.Origin) {
		return usageError("上传策略与 CLI 当前部署不一致")
	}
	if err := validatePostPolicy(&p); err != nil {
		return err
	}
	file, info, hash, err := openPolicyUploadFile(a.Pos[1])
	if err != nil {
		return err
	}
	defer file.Close()
	if p.Name != info.Name() || p.Size != info.Size() || p.SHA256 != hash {
		return usageError("文件与申请上传时不一致，请使用原文件")
	}
	// Claim once before the first storage write. Keep the marker after errors so an
	// uncertain upload cannot be replayed by simply rerunning this command.
	root, name, err := openPhase4PathParent(expandHome(a.opt("--policy")))
	if err != nil {
		return err
	}
	defer root.Close()
	marker, err := root.OpenFile(name+".sent", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return usageError("此策略已尝试上传或无法创建状态标记；请先核对文件登记状态")
	}
	marker.Close()
	// Buffer only multipart headers and fields; stream the file with a known
	// Content-Length because S3-compatible stores may reject chunked POST bodies.
	var envelope bytes.Buffer
	multipartWriter := multipart.NewWriter(&envelope)
	keys := make([]string, 0, len(p.UploadURL.FormData))
	for key := range p.UploadURL.FormData {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := multipartWriter.WriteField(key, p.UploadURL.FormData[key]); err != nil {
			return phase4PolicyFailure("无法构造上传表单", "upload-storage")
		}
	}
	if _, err := multipartWriter.CreateFormFile("file", p.Name); err != nil {
		return phase4PolicyFailure("无法构造上传文件字段", "upload-storage")
	}
	prefixSize := envelope.Len()
	if err := multipartWriter.Close(); err != nil {
		return phase4PolicyFailure("无法构造上传表单", "upload-storage")
	}
	data := envelope.Bytes()
	body := io.MultiReader(bytes.NewReader(data[:prefixSize]), io.LimitReader(file, p.Size), bytes.NewReader(data[prefixSize:]))
	req, err := http.NewRequest(http.MethodPost, p.UploadURL.URL, body)
	if err != nil {
		return phase4PolicyFailure("无法构造上传请求", "upload-storage")
	}
	req.ContentLength = int64(len(data)) + p.Size
	req.Header.Set("Content-Type", multipartWriter.FormDataContentType())
	client := *httpClient
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, sendErr := client.Do(req)
	if sendErr != nil {
		return phase4PolicyFailure("文件上传未获得响应", "upload-storage")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return phase4PolicyFailure(fmt.Sprintf("文件上传未确认（HTTP %d）", response.StatusCode), "upload-storage")
	}
	io.Copy(io.Discard, io.LimitReader(response.Body, 1<<20))
	result := map[string]any{"ok": true, "uploadGuid": p.Guid, "uploaded": true, "callbackSubmitted": p.SelfCallback.Enable, "providerCallback": !p.SelfCallback.Enable, "verified": false, "next": "按文件名查询目标目录，确认登记"}
	if p.SelfCallback.Enable {
		b := p.SelfCallback.Body
		input := phase4UploadCallbackInput{Key: b.Key, Bucket: b.Bucket, Token: b.Token, Size: json.RawMessage(strconv.Quote(strconv.FormatInt(p.Size, 10)))}
		response, err := a.submitUploadCallback(input)
		if err != nil {
			return err
		}
		if guid := str(asMap(response.Data), "guid"); guid != "" {
			result["guid"] = guid
			result["next"] = "info " + guid
		}
	}
	return a.printJSON(result)
}
