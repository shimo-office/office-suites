package main

import (
	"strings"
	"testing"
)

func TestLightDocInsertSpecAllowsEmptyAnchor(t *testing.T) {
	spec, err := prepareLightDocInsert(map[string]any{
		"paragraph": 1,
		"text":      "",
		"content":   []any{"第一段", "第二段"},
	})
	if err != nil {
		t.Fatalf("空段落作为目标被拒：%v", err)
	}
	if spec.Anchor != "" || spec.Position != "replace" || len(spec.Content) != 2 {
		t.Fatalf("解析结果不符：%+v", spec)
	}
	if spec.Content[1] != "第二段" {
		t.Fatalf("段落顺序被改动：%+v", spec.Content)
	}
}

func TestLightDocInsertSpecRejectsMalformedRequests(t *testing.T) {
	bad := []map[string]any{
		{"paragraph": 0, "text": "", "content": []any{"x"}},
		{"paragraph": 1, "content": []any{"x"}},                                     // 缺 text：空串与缺字段必须区分
		{"paragraph": 1, "text": nil, "content": []any{"x"}},                        // text 不是字符串
		{"paragraph": 1, "text": "a\nb", "content": []any{"x"}},                     // 锚点跨行
		{"paragraph": 1, "text": "", "content": []any{1}},                           // content 项非字符串
		{"paragraph": 1, "text": "", "content": []any{}},                            // 空数组
		{"paragraph": 1, "text": "", "content": []any{"x\ny"}},                      // 单段内含换行
		{"paragraph": 1, "text": "", "content": []any{"   "}},                       // 全空白
		{"paragraph": 1, "text": "", "content": []any{"x"}, "position": "before"},   // 未实现的方位
		{"paragraph": 1, "text": "", "content": []any{"x"}, "position": "sideways"}, // 未知方位
	}
	for i, m := range bad {
		if _, err := prepareLightDocInsert(m); err == nil {
			t.Fatalf("第 %d 个非法请求未被拒绝：%v", i, m)
		}
	}
}

func TestLightDocInsertSpecAcceptsSingleStringContent(t *testing.T) {
	spec, err := prepareLightDocInsert(map[string]any{"paragraph": 2, "text": "原文", "content": "新的一段", "position": "after"})
	if err != nil {
		t.Fatalf("单段字符串 content 被拒：%v", err)
	}
	if len(spec.Content) != 1 || spec.Content[0] != "新的一段" || spec.Position != "after" {
		t.Fatalf("解析结果不符：%+v", spec)
	}
}

func TestLightDocInsertExpectedKeepsOtherParagraphs(t *testing.T) {
	before := []string{"标题", "正文一", "正文二"}
	replace := lightDocInsertExpected(before, lightDocInsertSpec{Paragraph: 2, Position: "replace", Content: []string{"新正文"}})
	if strings.Join(replace, "|") != "标题|新正文|正文二" {
		t.Fatalf("replace 期望不符：%v", replace)
	}
	after := lightDocInsertExpected(before, lightDocInsertSpec{Paragraph: 2, Position: "after", Content: []string{"插入一", "插入二"}})
	if strings.Join(after, "|") != "标题|正文一|插入一|插入二|正文二" {
		t.Fatalf("after 期望不符：%v", after)
	}
	empty := lightDocInsertExpected([]string{""}, lightDocInsertSpec{Paragraph: 1, Position: "replace", Content: []string{"A", "B"}})
	if strings.Join(empty, "|") != "A|B" {
		t.Fatalf("空文档 replace 期望不符：%v", empty)
	}
}

func TestDiffParagraphTextsReportsFirstMismatch(t *testing.T) {
	diff := diffParagraphTexts([]string{"A", "B"}, []string{"A", "C"})
	if !strings.Contains(diff, "第2段") {
		t.Fatalf("未指出首个不一致段落：%s", diff)
	}
	if diff := diffParagraphTexts([]string{"A"}, []string{"A", "B"}); !strings.Contains(diff, "段落数") {
		t.Fatalf("未报告段落数差异：%s", diff)
	}
	if diff := diffParagraphTexts([]string{"A"}, []string{"A"}); diff != "" {
		t.Fatalf("一致时应返回空：%s", diff)
	}
}
