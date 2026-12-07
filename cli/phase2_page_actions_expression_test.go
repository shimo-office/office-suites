package main

import (
	"strings"
	"testing"
)

func TestPhase2SDKCallExpressionCoversEveryAction(t *testing.T) {
	for _, kind := range []string{"history-show", "history-hide", "comments-show", "comments-hide", "save-version", "print"} {
		expr := phase2SDKCallExpression(kind, map[string]any{"message": "版本说明"})
		if !strings.HasPrefix(expr, "(async()=>{") || !strings.Contains(expr, "return") {
			t.Fatalf("%s 未生成可执行的异步表达式：%q", kind, expr)
		}
		if !strings.Contains(expr, "roots") {
			t.Fatalf("%s 未复用 SDK 根探测：%q", kind, expr)
		}
	}
	if expr := phase2SDKCallExpression("save-version", nil); !strings.Contains(expr, "createRevision") {
		t.Fatalf("创建版本缺少接口：%q", expr)
	}
	if expr := phase2SDKCallExpression("nope", nil); !strings.Contains(expr, "未知 SDK 动作") {
		t.Fatalf("未知动作应显式失败：%q", expr)
	}
}

func TestPhase2ReadyExpressionMatchesExecutedMethod(t *testing.T) {
	for _, method := range []string{"sdk.history.show", "sdk.history.hide", "sdk.comments.show", "sdk.comments.hide", "sdk.print", "sdk.version.createRevision", "sdk.cellHistory"} {
		expr := phase2ReadyExpression(method)
		if expr == "false" || !strings.Contains(expr, "roots") {
			t.Fatalf("%s 的就绪判定不应为空：%q", method, expr)
		}
	}
	if expr := phase2ReadyExpression("actions.copy"); !strings.Contains(expr, "roots.some") {
		t.Fatalf("actions.* 应逐层探测 SDK 根：%q", expr)
	}
	if expr := phase2ReadyExpression("unknown.method"); expr != "false" {
		t.Fatalf("无法识别的就绪判定应恒为 false，实际 %q", expr)
	}
}
