package dm

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunWindowsShim(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	file := s.file("测试 shim.cmd")
	write(t, file, "@echo off\r\necho %~1 %~2 %~3\r\nexit /b 9\r\n")
	result := invokeRun(t, s, 9, "--session", "lead", "run", "--service", "web", "--", "./测试 shim.cmd", "--version", "two words", "tail")
	log := result["data"].(Object)["stdout_logs"].([]any)[0].(string)
	if !strings.Contains(content(t, s.file(log)), "--version two words tail") {
		t.Fatal(result)
	}
	for _, word := range []string{"&", "|", "\n", "%USERPROFILE%", "\"", "^", "!", "<", ">", "()"} {
		if _, e := platformCommand(file, []string{word}); e == nil {
			t.Fatal("unsafe shim", word)
		}
	}
	if _, e := platformCommand(filepath.Join(s.dir, "a & b.cmd"), nil); e == nil {
		t.Fatal("unsafe path")
	}
	if c, e := platformCommand("sample.ps1", nil); e != nil || c.Args[0] != "pwsh.exe" {
		t.Fatal(c, e)
	}
	if joinJob(0, uint32(os.Getpid())) == nil {
		t.Fatal("invalid job")
	}
	bad := exec.Command("powershell.exe", "-NoProfile", "-Command", "exit 2")
	if e := startInJob(context.Background(), bad, 0); e == nil || bad.ProcessState == nil {
		t.Fatal("uncontained child wasn't reaped")
	}
	if joinJob(0, ^uint32(0)) == nil {
		t.Fatal("invalid pid")
	}
	if runProcess(context.Background(), exec.Command(s.file("missing.exe"))) == nil {
		t.Fatal("missing command")
	}
	c := exec.Command("powershell.exe", "-NonInteractive", "-NoProfile", "-Command", "Start-Sleep 10")
	c.Stdout = io.Discard
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if e := runProcess(ctx, c); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}
