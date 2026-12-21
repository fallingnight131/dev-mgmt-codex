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
			for _, event := range []string{"UserPromptSubmit", "PostCompact", "Stop"} {
				spec := events[event]
				if len(spec) != 1 || len(spec[0].Hooks) != 1 {
					t.Fatal("invalid event", event)
				}
				script := spec[0].Hooks[0].CommandWindows
				if strings.Contains(strings.ToLower(script), "powershell.exe") || strings.Contains(strings.ToLower(script), "pwsh.exe") {
					t.Fatal("redundant PowerShell process")
				}
				pkt, e := json.Marshal(map[string]any{"hook_event_name": event, "cwd": cwd, "session_id": "test", "turn_id": "turn", "prompt": "启动", "trigger": "auto", "last_assistant_message": "演示🔧"})
				must(t, e)
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				cmd := exec.CommandContext(ctx, shell, "-NoLogo", "-NonInteractive", "-NoProfile", "-Command", script)
				cmd.Dir = cwd
				cmd.Stdin = bytes.NewReader(pkt)
				reply, e := cmd.Output()
				cancel()
				must(t, e)
				if !json.Valid(reply) || event == "UserPromptSubmit" && (!bytes.Contains(reply, []byte("运维")) || !bytes.Contains(reply, []byte("ops route"))) {
					t.Fatalf("%s: %s", event, reply)
				}
			}
			usage := cli("rotation check", map[string]any{})["usage"].(map[string]any)
			if usage["turns"] != float64(1) || usage["compactions"] != float64(1) || usage["output_chars"] != float64(3) {
				t.Fatal(usage)
			}
		})
	}
}
