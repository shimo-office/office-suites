package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// 浏览器会话复用依赖这些路径枚举：它们没有网络与 UI，纯本地推导，
// 漏测时只能靠「抓不到登录态」间接暴露。这里钉住形状与平台分支。
func TestBrowserRootsAreAbsolutePerPlatform(t *testing.T) {
	roots := browserRoots()
	if len(roots) != 5 {
		t.Fatalf("应枚举 5 种浏览器，实际 %d", len(roots))
	}
	seen := map[string]bool{}
	for _, root := range roots {
		if root.Kind == "" || !filepath.IsAbs(root.Dir) {
			t.Fatalf("根目录必须绝对且带类型：%+v", root)
		}
		if seen[root.Kind] {
			t.Fatalf("浏览器类型重复：%s", root.Kind)
		}
		seen[root.Kind] = true
	}
	for _, kind := range []string{"chrome", "chromium", "edge", "brave", "vivaldi"} {
		if !seen[kind] {
			t.Fatalf("缺少 %s 的会话来源", kind)
		}
	}
}

// 机器上可能一个浏览器都没装：这里只要求「不 panic、每项字段齐全」，
// 不假定某个 profile 一定存在，否则 CI 与开发机会给出相反结论。
func TestBrowserProfilesAreWellFormed(t *testing.T) {
	for _, p := range browserProfiles() {
		if p.Kind == "" || p.Label == "" || !filepath.IsAbs(p.Root) || !filepath.IsAbs(p.Dir) {
			t.Fatalf("profile 字段不完整：%+v", p)
		}
		if !strings.HasPrefix(p.Dir, p.Root) {
			t.Fatalf("profile 目录应在根目录下：%+v", p)
		}
	}
}

func TestHarvestDisabledHonoursExplicitOptOut(t *testing.T) {
	for _, value := range []string{"1", "true", "YES", " true "} {
		t.Setenv("SHIMO_NET_DISABLE_HARVEST", value)
		if !harvestDisabled() {
			t.Fatalf("%q 应关闭浏览器抓取", value)
		}
	}
	for _, value := range []string{"", "0", "no", "off"} {
		t.Setenv("SHIMO_NET_DISABLE_HARVEST", value)
		if harvestDisabled() {
			t.Fatalf("%q 不应关闭浏览器抓取", value)
		}
	}
}

func TestResetHarvestCacheClearsCachedResult(t *testing.T) {
	harvestMu.Lock()
	harvestDone, harvestCookie, harvestOrigin, harvestErr = true, "sid=x", "https://shimo.net", nil
	harvestMu.Unlock()
	resetHarvestCache()
	harvestMu.Lock()
	defer harvestMu.Unlock()
	if harvestDone || harvestCookie != "" || harvestOrigin != "" || harvestErr != nil {
		t.Fatal("缓存未被清空")
	}
}
