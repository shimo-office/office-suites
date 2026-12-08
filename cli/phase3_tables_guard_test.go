package main

import "testing"

func TestPhase3TableTargetURLKeepsTableSelection(t *testing.T) {
	got, err := phase3TableTargetURL("https://shimo.net/tables/abc?view=v1&from=link", "t2")
	if err != nil {
		t.Fatalf("构造表格地址失败：%v", err)
	}
	if got != "https://shimo.net/tables/abc?from=link&table=t2" {
		t.Fatalf("切换表格时清 view、带 table，实际 %q", got)
	}
	kept, err := phase3TableTargetURL("https://shimo.net/tables/abc?view=v1", "")
	if err != nil || kept != "https://shimo.net/tables/abc?view=v1" {
		t.Fatalf("未指定表格时应原样返回：%q %v", kept, err)
	}
	if _, err := phase3TableTargetURL("http://[::1", ""); err == nil {
		t.Fatal("非法地址应失败")
	}
}
