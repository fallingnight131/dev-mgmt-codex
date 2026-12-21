//go:build !windows

package dm

import (
	"context"
	"os/exec"
	"syscall"
)

func platformCommand(path string, args []string) (*exec.Cmd, error) {
	return exec.Command(path, args...), nil
}

func runProcess(ctx context.Context, cmd *exec.Cmd) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if e := cmd.Start(); e != nil {
		return e
	}
	// run is exclusively for foreground work. Do not leave a separate worker
	// keeping a pipe open, even when the parent exits before the deadline.
	stop := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	defer stop()
	return waitProcess(ctx, cmd, stop)
}
