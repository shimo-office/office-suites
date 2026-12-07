package main

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// confinedSandbox 探测一次当前进程是否已经处在外层沙箱/容器里，结果进程内复用。
// 启动参数在 Chrome 真正起来之前就要定下来，所以这里不能靠"试一次失败再降级"。
var confinedSandbox = sync.OnceValue(probeConfinedSandbox)

func probeConfinedSandbox() bool {
	if runtime.GOOS == "darwin" {
		// macOS 的 Seatbelt 只能套一层：进程已被约束时，再 sandbox_apply 会被内核以
		// EPERM 拒绝，sandbox-exec 以退出码 71 结束。用这条稳定的失败当探测信号，
		// 比读环境变量可靠——沙箱终端不一定有 SANDBOX_* 之类的标记。
		err := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", "/usr/bin/true").Run()
		var exitErr *exec.ExitError
		return errors.As(err, &exitErr) && exitErr.ExitCode() == 71
	}
	// Linux 容器：Chrome 的 setuid/namespace 沙箱同样建不起来。
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if b, err := os.ReadFile("/proc/1/cgroup"); err == nil {
		s := string(b)
		for _, marker := range []string{"docker", "kubepods", "containerd", "libpod", "lxc"} {
			if strings.Contains(s, marker) {
				return true
			}
		}
	}
	return strings.TrimSpace(os.Getenv("container")) != ""
}

// chromeSandboxUnavailable 表示 Chrome 自己的进程沙箱在当前环境建不起来，
// 启动时必须降级成 --no-sandbox。桌面终端里始终为 false，安全默认不变。
func chromeSandboxUnavailable() bool {
	return browserSandboxDisabled() || confinedSandbox()
}
