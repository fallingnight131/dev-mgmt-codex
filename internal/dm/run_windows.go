package dm

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func platformCommand(path string, args []string) (*exec.Cmd, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ps1":
		return exec.Command("pwsh.exe", append([]string{"-NoProfile", "-NonInteractive", "-File", path}, args...)...), nil
	case ".cmd", ".bat":
		// npm/pnpm shims need cmd.exe. Disable AutoRun and delayed expansion,
		// quote each argument, and decline every shell metacharacter.
		words := append([]string{path}, args...)
		for i, s := range words {
			if strings.ContainsAny(s, "\x00\r\n\"%&|^<>!()") {
				return nil, errors.New("批处理参数含特殊字符，请直接指定原生可执行文件")
			}
			words[i] = "\"" + s + "\""
		}
		system, e := windows.GetSystemDirectory()
		if e != nil {
			return nil, e
		}
		cmd := exec.Command(filepath.Join(system, "cmd.exe"))
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: "cmd.exe /d /v:off /s /c \"" + strings.Join(words, " ") + "\""}
		return cmd, nil
	}
	return exec.Command(path, args...), nil
}

// os/exec closes its handle to the initial thread. Find it while the process
// is still suspended, after assigning the job and before running user code.
func joinJob(job windows.Handle, pid uint32) error {
	process, e := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(process)
	if e = windows.AssignProcessToJobObject(job, process); e != nil {
		return e
	}
	threads, e := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(threads)
	var entry windows.ThreadEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for e = windows.Thread32First(threads, &entry); e == nil; e = windows.Thread32Next(threads, &entry) {
		if entry.OwnerProcessID != pid {
			continue
		}
		thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, entry.ThreadID)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(thread)
		_, err = windows.ResumeThread(thread)
		return err
	}
	return e
}

func runProcess(ctx context.Context, cmd *exec.Cmd) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return e
	}
	defer windows.CloseHandle(job)
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); e != nil {
		return e
	}
	return startInJob(ctx, cmd, job)
}

func startInJob(ctx context.Context, cmd *exec.Cmd, job windows.Handle) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	if e := cmd.Start(); e != nil {
		return e
	}
	if e := joinJob(job, uint32(cmd.Process.Pid)); e != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return e
	}
	return waitProcess(ctx, cmd, func() { _ = windows.TerminateJobObject(job, 1) })
}
