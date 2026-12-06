//go:build !windows

package deps

import "os/exec"

// shellCommand 用 /bin/sh 执行命令行。
// shellCommand runs the line through /bin/sh.
func shellCommand(line string) *exec.Cmd {
	return exec.Command("/bin/sh", "-c", line)
}
