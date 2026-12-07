package main

import (
	"os"
	"strings"
	"testing"
)

// 段落快照在页面里是同一段表达式：按读取次数给出「写前 / 写后」两份，才能验证全篇比对。
func insertParagraphsReply(texts ...[]string) func(expr string, stub *lightDocStub) any {
	read := 0
	return func(expr string, stub *lightDocStub) any {
		switch {
		case strings.Contains(expr, "texts:ps.map"):
			read++
			index := 0
			if read > 1 {
				index = 1
			}
			if index >= len(texts) {
				index = len(texts) - 1
			}
			items := make([]any, 0, len(texts[index]))
			for _, text := range texts[index] {
				items = append(items, text)
			}
			return map[string]any{"ok": true, "texts": items, "count": len(items)}
		case strings.Contains(expr, "Math.min(20,r.width/2)"):
			return map[string]any{"ok": true, "x": 120.0, "y": 200.0}
		}
		return lightDocFlowReply(expr, stub)
	}
}

// 应答器必须只创建一次：每次新建会把读取计数清零，第二份快照就永远取不到。
func insertFlowResponder(texts ...[]string) func(string, *lightDocStub) any {
	respond := insertParagraphsReply(texts...)
	return func(expr string, stub *lightDocStub) any { return respond(expr, stub) }
}

func TestLightDocFlowInsertFillsEmptyParagraph(t *testing.T) {
	payload := `{"paragraph":1,"text":"","position":"replace","content":["今日天气","阴有小雨，5～10℃"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "今日天气\n\n阴有小雨，5～10℃\n" },
		insertFlowResponder([]string{""}, []string{"今日天气", "阴有小雨，5～10℃"}))
	if err := flow.app.cmdPhase3LightDocInsert(); err != nil {
		t.Fatalf("空文档写入应成功：%v", err)
	}
	result := readEvidenceJSON(t, flow.dir, "result.json")
	if result["verified"] != true || result["action"] != "doc-insert" {
		t.Fatalf("结果未声明已验证：%v", result)
	}
	if num(result, "paragraphsBefore") != 1 || num(result, "paragraphsAfter") != 2 || num(result, "inserted") != 2 {
		t.Fatalf("段落计数不符：%v", result)
	}
	// 空段落没有文字节点，只能点进去；这条路径不应压回车（那是 after 的做法）。
	if flow.stub.seen("Input.dispatchMouseEvent") == 0 {
		t.Fatal("空段落应通过真实鼠标点选定位")
	}
	if flow.stub.seen("Input.dispatchKeyEvent") != 0 {
		t.Fatal("replace 不应发送键盘事件")
	}
	for _, name := range []string{"before.png", "after.png", "reload.png", "request.json"} {
		if _, err := os.Stat(evidencePath(t, flow.dir, name)); err != nil {
			t.Fatalf("证据 %s 缺失：%v", name, err)
		}
	}
}

func TestLightDocFlowInsertAfterPressesEnter(t *testing.T) {
	payload := `{"paragraph":1,"text":"第一段","position":"after","content":["新增一","新增二"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "第一段\n\n新增一\n\n新增二\n" },
		insertFlowResponder([]string{"第一段"}, []string{"第一段", "新增一", "新增二"}))
	if err := flow.app.cmdPhase3LightDocInsert(); err != nil {
		t.Fatalf("段后写入应成功：%v", err)
	}
	if flow.stub.seen("Input.dispatchKeyEvent") == 0 {
		t.Fatal("after 应先在段尾回车撑出新段落")
	}
	result := readEvidenceJSON(t, flow.dir, "result.json")
	if num(result, "paragraphsBefore") != 1 || num(result, "paragraphsAfter") != 3 {
		t.Fatalf("段后写入计数不符：%v", result)
	}
}

func TestLightDocFlowInsertStopsWhenAnchorMismatches(t *testing.T) {
	payload := `{"paragraph":1,"text":"第一段","content":["新内容"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "别的内容\n" },
		insertFlowResponder([]string{"别的内容"}))
	err := flow.app.cmdPhase3LightDocInsert()
	if err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Fatalf("锚点不符应停止：%v", err)
	}
	if flow.stub.seen("Input.dispatchMouseEvent") != 0 || flow.stub.seen("Input.dispatchKeyEvent") != 0 {
		t.Fatal("核对未通过时不应触碰页面")
	}
	if _, statErr := os.Stat(evidencePath(t, flow.dir, "failure.json")); statErr != nil {
		t.Fatalf("失败必须留下 failure.json：%v", statErr)
	}
}

func TestLightDocFlowInsertStopsWhenParagraphMissing(t *testing.T) {
	payload := `{"paragraph":3,"text":"","content":["新内容"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "只有一段\n" },
		insertFlowResponder([]string{"只有一段"}))
	err := flow.app.cmdPhase3LightDocInsert()
	if err == nil || !strings.Contains(err.Error(), "目标段落不存在") {
		t.Fatalf("段落不存在应停止：%v", err)
	}
	if flow.stub.seen("Input.dispatchMouseEvent") != 0 {
		t.Fatal("段落不存在时不应点击页面")
	}
}

// 页面写入成功但服务端导出里没有新内容，说明只是本地改动，必须报失败而不是 verified。
func TestLightDocFlowInsertRequiresExportEvidence(t *testing.T) {
	payload := `{"paragraph":1,"text":"","content":["今日天气"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "旧内容\n" },
		insertFlowResponder([]string{""}, []string{"今日天气"}))
	err := flow.app.cmdPhase3LightDocInsert()
	if err == nil || !strings.Contains(err.Error(), "导出物里找不到") {
		t.Fatalf("缺少导出证据应失败：%v", err)
	}
}

// 按队列给出每次段落快照，用来构造「写后 / 刷新后」不一致等失败分支。
func queuedParagraphsReply(queues ...[]string) func(string, *lightDocStub) any {
	read := 0
	return func(expr string, stub *lightDocStub) any {
		if strings.Contains(expr, "texts:ps.map") {
			index := read
			if index >= len(queues) {
				index = len(queues) - 1
			}
			read++
			items := make([]any, 0, len(queues[index]))
			for _, text := range queues[index] {
				items = append(items, text)
			}
			return map[string]any{"ok": true, "texts": items, "count": len(items)}
		}
		if strings.Contains(expr, "Math.min(20,r.width/2)") {
			return map[string]any{"ok": true, "x": 120.0, "y": 200.0}
		}
		return lightDocFlowReply(expr, stub)
	}
}

func TestLightDocFlowInsertRejectsNonLightDocTarget(t *testing.T) {
	payload := `{"paragraph":1,"text":"","content":["x"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/sheets/abcdefgh",
		func(int) string { return "" }, lightDocFlowReply)
	if err := flow.app.cmdPhase3LightDocInsert(); err == nil || !strings.Contains(err.Error(), "轻文档") {
		t.Fatalf("非轻文档目标应被拒绝：%v", err)
	}
}

func TestLightDocFlowInsertRejectsForeignOrigin(t *testing.T) {
	payload := `{"paragraph":1,"text":"","content":["x"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "" }, lightDocFlowReply)
	flow.app.Origin = "https://other.example"
	if err := flow.app.cmdPhase3LightDocInsert(); err == nil || !strings.Contains(err.Error(), "origin") {
		t.Fatalf("跨 origin 应被拒绝：%v", err)
	}
}

func TestLightDocFlowInsertRejectsMissingTarget(t *testing.T) {
	app := newApp([]string{"phase3", "--action", "doc-insert", "--payload", `{"paragraph":1,"text":"","content":["x"]}`})
	if err := app.cmdPhase3LightDocInsert(); err == nil || !strings.Contains(err.Error(), "需要一个轻文档链接") {
		t.Fatalf("缺目标应给出用法：%v", err)
	}
}

func TestLightDocFlowInsertRejectsBrokenPayload(t *testing.T) {
	flow := newLightDocFlow(t, "doc-insert", `{"paragraph":1,`, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "" }, lightDocFlowReply)
	if err := flow.app.cmdPhase3LightDocInsert(); err == nil {
		t.Fatal("坏 payload 应被拒绝")
	}
}

// 页面写入后段落与期望不符：说明并段或丢失，必须失败且声明「可能已生效」。
func TestLightDocFlowInsertStopsWhenPasteDistortsParagraphs(t *testing.T) {
	payload := `{"paragraph":1,"text":"","content":["今日天气","阴有小雨"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "今日天气\n\n阴有小雨\n" },
		queuedParagraphsReply([]string{""}, []string{"今日天气阴有小雨"}))
	err := flow.app.cmdPhase3LightDocInsert()
	if err == nil || !strings.Contains(err.Error(), "页面段落与期望不一致") {
		t.Fatalf("并段后应报失败：%v", err)
	}
	if !strings.Contains(err.Error(), "可能已生效") {
		t.Fatalf("写入后失败必须声明可能已生效：%v", err)
	}
}

// 刷新后内容回到写前状态：本地改了但没存下来，不能算通过。
func TestLightDocFlowInsertStopsWhenReloadDropsContent(t *testing.T) {
	payload := `{"paragraph":1,"text":"","content":["今日天气"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "今日天气\n" },
		queuedParagraphsReply([]string{""}, []string{"今日天气"}, []string{""}))
	err := flow.app.cmdPhase3LightDocInsert()
	if err == nil || !strings.Contains(err.Error(), "刷新后段落与期望不一致") {
		t.Fatalf("刷新丢失应报失败：%v", err)
	}
}

func TestLightDocFlowInsertReportsParagraphReadFailure(t *testing.T) {
	payload := `{"paragraph":1,"text":"","content":["今日天气"]}`
	flow := newLightDocFlow(t, "doc-insert", payload, "https://shimo.net/docs/abcdefgh",
		func(int) string { return "" },
		func(expr string, stub *lightDocStub) any {
			if strings.Contains(expr, "texts:ps.map") {
				return map[string]any{"ok": false, "error": "正文编辑器未就绪"}
			}
			return lightDocFlowReply(expr, stub)
		})
	err := flow.app.cmdPhase3LightDocInsert()
	if err == nil || !strings.Contains(err.Error(), "正文编辑器未就绪") {
		t.Fatalf("读取失败应原样带出：%v", err)
	}
}
