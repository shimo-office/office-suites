package main

import (
	"os"
	"strings"
	"testing"
)

// 别名是纯本地状态：把状态目录指到临时目录后，list/show/rm 与参数校验都能离线跑，
// 不触碰服务端。这些分支此前没有测试，失败时只能靠线上复现。
func TestFavListShowRemoveOffline(t *testing.T) {
	t.Setenv("SHIMO_NET_STATE_DIR", t.TempDir())
	if err := saveFav(map[string]map[string]any{
		"周报": {"name": "周报", "url": "https://shimo.net/folder/abc", "note": "每周五写", "kind": "folder"},
	}); err != nil {
		t.Fatalf("准备别名失败：%v", err)
	}

	if err := newApp([]string{"fav", "list"}).cmdFav(); err != nil {
		t.Fatalf("列出别名应成功：%v", err)
	}
	jsonApp := newApp([]string{"fav", "list"})
	jsonApp.JSON = true
	if err := jsonApp.cmdFav(); err != nil {
		t.Fatalf("JSON 列出别名应成功：%v", err)
	}
	if err := newApp([]string{"fav", "show", "@周报"}).cmdFav(); err != nil {
		t.Fatalf("查看别名应成功：%v", err)
	}
	showJSON := newApp([]string{"fav", "show", "周报"})
	showJSON.JSON = true
	if err := showJSON.cmdFav(); err != nil {
		t.Fatalf("JSON 查看别名应成功：%v", err)
	}

	if err := newApp([]string{"fav", "show", "不存在"}).cmdFav(); err == nil || !strings.Contains(err.Error(), "没有这个别名") {
		t.Fatalf("缺失别名应报错：%v", err)
	}
	if err := newApp([]string{"fav", "rm", "不存在"}).cmdFav(); err == nil || !strings.Contains(err.Error(), "没有这个别名") {
		t.Fatalf("删除缺失别名应报错：%v", err)
	}

	removeJSON := newApp([]string{"fav", "rm", "@周报"})
	removeJSON.JSON = true
	if err := removeJSON.cmdFav(); err != nil {
		t.Fatalf("删除别名应成功：%v", err)
	}
	if _, err := os.Stat(favPath()); err != nil {
		t.Fatalf("别名文件应被写回：%v", err)
	}
	if err := newApp([]string{"fav", "list"}).cmdFav(); err != nil {
		t.Fatalf("空列表应给出引导而不是报错：%v", err)
	}

	if err := newApp([]string{"fav", "add", "只给名字"}).cmdFav(); err == nil || !strings.Contains(err.Error(), "用法") {
		t.Fatalf("缺参数应给出用法：%v", err)
	}
	if err := newApp([]string{"fav", "rm"}).cmdFav(); err == nil || !strings.Contains(err.Error(), "用法") {
		t.Fatalf("缺别名应给出用法：%v", err)
	}
	if err := newApp([]string{"fav", "show"}).cmdFav(); err == nil || !strings.Contains(err.Error(), "用法") {
		t.Fatalf("缺别名应给出用法：%v", err)
	}
	if err := newApp([]string{"fav", "weird"}).cmdFav(); err == nil || !strings.Contains(err.Error(), "用法") {
		t.Fatalf("未知子命令应给出用法：%v", err)
	}
}

func TestEnsureAliasValidation(t *testing.T) {
	if name, err := ensureAlias(" @周报 "); err != nil || name != "周报" {
		t.Fatalf("别名应去掉 @ 与空白：%q %v", name, err)
	}
	if name, err := ensureAlias("Q4-report_1"); err != nil || name != "Q4-report_1" {
		t.Fatalf("合法字符被拒：%q %v", name, err)
	}
	for _, bad := range []string{"", "  ", "@", "带 空格", "emoji😀", strings.Repeat("长", 41)} {
		if _, err := ensureAlias(bad); err == nil {
			t.Fatalf("非法别名 %q 未被拒绝", bad)
		}
	}
}
