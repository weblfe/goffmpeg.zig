//go:build windows

package deps

import (
	"os/exec"
	"syscall"
)

// shellCommand 用 cmd.exe 执行命令行。
//
// 必须通过 SysProcAttr.CmdLine 传入原始命令行：若改用
// exec.Command("cmd.exe", "/C", line)，Go 会重新加引号并转义内层引号，
// cmd.exe 不认这种转义，子进程会收到带反斜杠的 \"...\"，例如
// `-gen "openh264@2.7.0"` 变成字面量 `"openh264@2.7.0"`。
//
// 命令行使用 `cmd /S /C "<line>"` 形式：/S 让 cmd 只剥离最外层引号，
// 这样即使 zigdeps 自身路径含空格、或命令以引号开头/结尾也能正确解析。
//
// shellCommand runs the line through cmd.exe with the raw command line passed
// via SysProcAttr.CmdLine. Go's default argument quoting escapes inner quotes
// with backslashes that cmd.exe does not understand. The `/S /C "<line>"`
// form strips only the outer quotes, so quoted paths and quoted arguments work.
func shellCommand(line string) *exec.Cmd {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `/S /C "` + line + `"`}
	return cmd
}
