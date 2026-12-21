package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Use the registered PowerShell expression as a single command. Do not
// authorize plugins, start a desktop conversation or use a real workspace.
func TestWindowsHookCommands(t *testing.T) {
	if os.Getenv("DEV_MGMT_TEST_CODEX") != "1" {
		t.Skip("requires a built marketplace")
	}
	root := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(root, "test profile"))
	t.Setenv("DEV_MGMT_HOME", filepath.Join(root, "identities"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, ".gitconfig"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	market := filepath.Join(root, "插件 空格 & data")
	target := platform{"windows", runtime.GOARCH}
	unpackForCodex(t, market, target)
	plugin := filepath.Join(market, pluginDir)
	t.Setenv("PLUGIN_ROOT", plugin)
	var manifest struct {
		Extensions map[string]struct {
			Hooks struct {
				Hooks map[string][]struct {
					Hooks []struct{ CommandWindows string }
				}
			}
		}
	}
	must(t, json.Unmarshal(readFile(t, filepath.Join(plugin, "plugin.json")), &manifest))
	events := manifest.Extensions["com.openai"].Hooks.Hooks
	for _, shell := range []string{"powershell.exe", "pwsh.exe"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skip("host unavailable")
			}
			cwd := filepath.Join(root, "演示 项目 "+shell)
			must(t, os.MkdirAll(cwd, 0700))
			cli := func(action string, args map[string]any) map[string]any {
				b, e := json.Marshal(args)
				must(t, e)
				var result struct {
					OK   bool
					Data map[string]any
				}
				runJSON(t, cwd, &result, filepath.Join(plugin, "bin", "dev-mgmt.exe"), "--session", "test", "--json", string(b), strings.Fields(action)[0], strings.Fields(action)[1])
				if !result.OK {
					t.Fatal("command failed", action)
				}
				return result.Data
			}
			plan := cli("init plan", map[string]any{"mode": "organize"})
			cli("init apply", map[string]any{"mode": "organize", "plan": plan["plan"], "confirm": true, "answers": map[string]string{}})
			hook := func(event, turn, prompt string) string {
				t.Helper()
				spec := events[event]
				if len(spec) != 1 || len(spec[0].Hooks) != 1 {
					t.Fatal("invalid event", event)
				}
				script := spec[0].Hooks[0].CommandWindows
				if strings.Contains(strings.ToLower(script), "powershell.exe") || strings.Contains(strings.ToLower(script), "pwsh.exe") {
					t.Fatal("redundant PowerShell process")
				}
				pkt, e := json.Marshal(map[string]any{"hook_event_name": event, "cwd": cwd, "session_id": "test", "turn_id": turn, "prompt": prompt, "trigger": "auto", "last_assistant_message": "演示🔧"})
				must(t, e)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				cmd := exec.CommandContext(ctx, shell, "-NoLogo", "-NonInteractive", "-NoProfile", "-Command", script)
				cmd.Dir = cwd
				cmd.Stdin = bytes.NewReader(pkt)
				reply, e := cmd.Output()
				cancel()
				must(t, e)
				if !json.Valid(reply) {
					t.Fatalf("%s: %s", event, reply)
				}
				return string(reply)
			}
			if reply := hook("UserPromptSubmit", "turn", "启动"); !strings.Contains(reply, "运维") || !strings.Contains(reply, "ops route") {
				t.Fatal(reply)
			}
			if reply := hook("UserPromptSubmit", "review", "提交一下当前代码"); !strings.Contains(reply, "git precommit") || !strings.Contains(reply, "拆分") {
				t.Fatal(reply)
			}
			if reply := hook("UserPromptSubmit", "check", "只看未提交的改动，先不要提交"); strings.Contains(reply, "git precommit") {
				t.Fatal(reply)
			}
			hook("PostCompact", "turn", "")
			hook("Stop", "turn", "")
			usage := cli("rotation check", map[string]any{})["usage"].(map[string]any)
			if usage["turns"] != float64(1) || usage["compactions"] != float64(1) || usage["output_chars"] != float64(3) {
				t.Fatal(usage)
			}
			check := func(id string) map[string]any {
				return cli("rotation check", map[string]any{"prompt_turn": id})
			}
			for i, turn := range []string{"first", "second"} {
				cli("rotation check", map[string]any{"after": "turn", "backfill": true, "turns": []map[string]any{{"id": "turn", "tools": 2000 * (i + 1)}}})
				if !strings.Contains(hook("UserPromptSubmit", turn, "继续"), "rotation check") || check(turn)["claimed"] != true || check(turn)["claimed"] != false {
					t.Fatal("missing or duplicate invitation", turn)
				}
				retry := turn + "-retry"
				if !strings.Contains(hook("UserPromptSubmit", retry, "继续"), "rotation check") {
					t.Fatal("did not retry", turn)
				}
				x := check(retry)
				if x["stage"] != float64(i+1) || x["claimed"] != true {
					t.Fatal(x)
				}
				cli("rotation decide", map[string]any{"prompt_turn": retry, "revision": x["usage"].(map[string]any)["revision"], "stage": i + 1, "choice": "continue", "confirm": true})
				if strings.Contains(hook("UserPromptSubmit", turn+"-quiet", "继续"), "rotation check") {
					t.Fatal("ignored choice", turn)
				}
			}
			if !strings.Contains(hook("UserPromptSubmit", "feedback", "这个会话很卡"), "signals") || check("quiet")["claimed"] != false {
				t.Fatal("feedback changed silence")
			}
		})
	}
}
