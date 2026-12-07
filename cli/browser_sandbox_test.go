package main

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// 受限环境（已被外层沙箱约束 / 跑在容器里）应当自动降级，用户不必设置任何变量。
func TestChromeLaunchArgsAutoDowngradesInsideSandbox(t *testing.T) {
	previous := confinedSandbox
	confinedSandbox = func() bool { return true }
	t.Cleanup(func() { confinedSandbox = previous })
	t.Setenv("SHIMO_NET_NO_SANDBOX", "")

	joined := strings.Join(chromeLaunchArgs("about:blank"), " ")
	for _, want := range []string{"--no-sandbox", "--test-type", "--disable-gpu"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("受限环境缺少 %s：%s", want, joined)
		}
	}
}

// 桌面终端里不能无脑关掉 Chrome 沙箱：探测为假时仍保留默认沙箱。
func TestChromeLaunchArgsKeepsSandboxOnDesktop(t *testing.T) {
	previous := confinedSandbox
	confinedSandbox = func() bool { return false }
	t.Cleanup(func() { confinedSandbox = previous })
	t.Setenv("SHIMO_NET_NO_SANDBOX", "")

	if joined := strings.Join(chromeLaunchArgs("about:blank"), " "); strings.Contains(joined, "--no-sandbox") {
		t.Fatalf("桌面终端不应降级：%s", joined)
	}
}

// 探测漏判时（例如未知容器运行时）仍能靠错误类型触发一次自动重试。
func TestSandboxDeniedErrorIsRetryable(t *testing.T) {
	previous := confinedSandbox
	confinedSandbox = func() bool { return false }
	t.Cleanup(func() { confinedSandbox = previous })

	denied := explainBrowserFailure(errors.New("EOF"), writeBrowserLogForTest(t,
		"aperitif: Failed to initialize sandbox\nsandbox initialization failed: Operation not permitted\n"))
	if !errors.Is(denied, errChromeSandboxDenied) {
		t.Fatalf("沙箱失败未被识别：%v", denied)
	}
	if !shouldRetryWithoutChromeSandbox(denied) {
		t.Fatal("沙箱失败应当允许降级重试")
	}
	if shouldRetryWithoutChromeSandbox(errors.New("连接超时")) {
		t.Fatal("无关错误不应触发降级重试")
	}
}

// 已经降级过就不再重试，避免重复拉起浏览器。
func TestSandboxDeniedNotRetriedWhenAlreadyDowngraded(t *testing.T) {
	previous := confinedSandbox
	confinedSandbox = func() bool { return true }
	t.Cleanup(func() { confinedSandbox = previous })

	denied := explainBrowserFailure(errors.New("EOF"), writeBrowserLogForTest(t,
		"sandbox initialization failed: Operation not permitted\n"))
	if shouldRetryWithoutChromeSandbox(denied) {
		t.Fatal("已降级的环境不应再次重试")
	}
}

func writeBrowserLogForTest(t *testing.T, body string) string {
	t.Helper()
	path := t.TempDir() + "/browser.log"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
