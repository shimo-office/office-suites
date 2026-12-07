package main

import (
	"strings"
	"testing"
)

// 页面宽度动作此前没有任何离线测试：把纸张容器状态、入口图标与菜单项都收敛成桩，
// 才能覆盖「点击真实控件 → 读回类名」的主路径与两个失败分支。
func pageWidthReply(states []string, control map[string]any, item map[string]any) func(string, *lightDocStub) any {
	index := 0
	return func(expr string, stub *lightDocStub) any {
		switch {
		case strings.Contains(expr, "paperClass:String"):
			state := states[len(states)-1]
			if index < len(states) {
				state = states[index]
			}
			index++
			return map[string]any{"ok": true, "paperClass": state, "width": 900.0}
		case strings.Contains(expr, "SvgMainPaper"):
			return control
		case strings.Contains(expr, "menu-item."):
			return item
		case strings.Contains(expr, "r.x+r.width/2,y:r.y+30"):
			return map[string]any{"x": 250.0, "y": 120.0}
		}
		return lightDocFlowReply(expr, stub)
	}
}

func TestLightDocFlowPageWidthSwitchesMode(t *testing.T) {
	payload := `{"width":"wide"}`
	states := []string{"has-editor-toolbar page-width-standard", "has-editor-toolbar page-width-wide"}
	flow := newLightDocFlow(t, "doc-page-width", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "第一段\n" },
		pageWidthReply(states, map[string]any{"ok": true, "x": 200.0, "y": 100.0}, map[string]any{"ok": true, "x": 210.0, "y": 150.0, "text": "加宽"}))
	if err := flow.app.cmdPhase3LightDocPageWidth(); err != nil {
		t.Fatalf("切换页宽应成功：%v", err)
	}
	result := readEvidenceJSON(t, flow.dir, "result.json")
	if result["verified"] != true || result["width"] != "wide" {
		t.Fatalf("结果不符：%v", result)
	}
	if flow.stub.seen("Input.dispatchMouseEvent") < 6 {
		t.Fatalf("打开菜单与选择菜单项都应发真实鼠标事件，实际 %d", flow.stub.seen("Input.dispatchMouseEvent"))
	}
}

func TestLightDocFlowPageWidthReportsAlreadySet(t *testing.T) {
	payload := `{"width":"full"}`
	flow := newLightDocFlow(t, "doc-page-width", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "第一段\n" },
		pageWidthReply([]string{"page-width-full"}, map[string]any{"ok": true, "x": 200.0, "y": 100.0}, map[string]any{"ok": true, "x": 210.0, "y": 150.0}))
	if err := flow.app.cmdPhase3LightDocPageWidth(); err != nil {
		t.Fatalf("已设置时不应失败：%v", err)
	}
	result := readEvidenceJSON(t, flow.dir, "result.json")
	if result["alreadySet"] != true {
		t.Fatalf("应标记 alreadySet：%v", result)
	}
	// 已生效时仍会做一次 hover（入口只在标题上方悬停时出现），但不应点开菜单。
	if flow.stub.seen("Input.dispatchMouseEvent") > 1 {
		t.Fatalf("已生效时不应再点菜单，实际鼠标事件 %d 个", flow.stub.seen("Input.dispatchMouseEvent"))
	}
}

func TestLightDocFlowPageWidthStopsWithoutControl(t *testing.T) {
	payload := `{"width":"wide"}`
	flow := newLightDocFlow(t, "doc-page-width", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "第一段\n" },
		pageWidthReply([]string{"page-width-standard"}, map[string]any{"ok": false, "error": "未找到页面宽度入口"}, map[string]any{"ok": true}))
	err := flow.app.cmdPhase3LightDocPageWidth()
	if err == nil || !strings.Contains(err.Error(), "未找到页面宽度入口") {
		t.Fatalf("入口缺失应报错：%v", err)
	}
}

func TestLightDocFlowPageWidthDetectsNoEffect(t *testing.T) {
	payload := `{"width":"wide"}`
	flow := newLightDocFlow(t, "doc-page-width", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "第一段\n" },
		pageWidthReply([]string{"page-width-standard", "page-width-standard"}, map[string]any{"ok": true, "x": 200.0, "y": 100.0}, map[string]any{"ok": true, "x": 210.0, "y": 150.0}))
	err := flow.app.cmdPhase3LightDocPageWidth()
	if err == nil || !strings.Contains(err.Error(), "页面宽度未生效") {
		t.Fatalf("类名未变化应报失败：%v", err)
	}
}

func TestLightDocFlowPageWidthStopsWhenMenuItemMissing(t *testing.T) {
	payload := `{"width":"wide"}`
	flow := newLightDocFlow(t, "doc-page-width", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "第一段\n" },
		pageWidthReply([]string{"page-width-standard"}, map[string]any{"ok": true, "x": 200.0, "y": 100.0}, map[string]any{"ok": false, "error": "页面宽度菜单项未出现"}))
	err := flow.app.cmdPhase3LightDocPageWidth()
	if err == nil || !strings.Contains(err.Error(), "页面宽度菜单项未出现") {
		t.Fatalf("菜单项缺失应报错：%v", err)
	}
	if !strings.Contains(err.Error(), "可能已生效") {
		t.Fatalf("点击入口后失败应声明可能已生效：%v", err)
	}
}

func TestLightDocPageWidthRejectsUnknownMode(t *testing.T) {
	if _, err := prepareLightDocPageWidth("giant"); err == nil || !strings.Contains(err.Error(), "未知页面宽度") {
		t.Fatalf("未知宽度应被拒绝：%v", err)
	}
	if _, err := prepareLightDocPageWidth("  "); err == nil || !strings.Contains(err.Error(), "需要 width") {
		t.Fatalf("空宽度应给出用法：%v", err)
	}
	if mode := lightDocPageWidthMode("自适应页面"); mode != "full" {
		t.Fatalf("中文别名应映射到 full，实际 %s", mode)
	}
}
