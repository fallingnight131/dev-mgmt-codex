package dm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPersonalCatalog(t *testing.T) {
	src := []byte(`{"name":"other","plugins":[{"name":"another"}],"n":123456789012345678}`)
	name, b, e := marketplace(src, "./"+installFolder+"/new")
	must(t, e)
	if name != "other" || !bytes.Contains(b, []byte("123456789012345678")) || !bytes.Contains(b, []byte("another")) {
		t.Fatal("lost existing entry")
	}
	_, next, e := marketplace(b, "./"+installFolder+"/new")
	must(t, e)
	if !bytes.Equal(b, next) {
		t.Fatal("not idempotent")
	}
	for _, bad := range []string{`{"name":"other","plugins":[{"name":"dev-mgmt","source":{"source":"git"}}]}`, `{"plugins":[]`} {
		if _, _, e = marketplace([]byte(bad), "./"+installFolder+"/new"); e == nil {
			t.Fatal("unsafe overwrite")
		}
	}
}
func TestActualCodex(t *testing.T) {
	if os.Getenv("DEV_MGMT_TEST_CODEX") != "1" {
		t.Skip("opt in to the isolated Codex installation test")
	}
	root := t.TempDir()
	exe := filepath.Join(root, binaryName())
	if src := os.Getenv("DEV_MGMT_TEST_BINARY"); src != "" {
		must(t, copyNew(src, exe))
		must(t, os.Chmod(exe, 0700))
	} else {
		build := exec.Command("go", "build", "-o", exe, "../..")
		if out, e := build.CombinedOutput(); e != nil {
			t.Fatalf("build: %v %s", e, out)
		}
	}
	profile := filepath.Join(root, "isolated")
	home := filepath.Join(root, "codex-data")
	client := filepath.Join(root, "empty client")
	for _, p := range []string{profile, home, client} {
		must(t, os.MkdirAll(p, 0700))
	}
	for name, v := range map[string]string{"CODEX_HOME": home, "HOME": profile, "USERPROFILE": profile, "GIT_ALLOW_PROTOCOL": "http:file", "GIT_CONFIG_GLOBAL": filepath.Join(root, "empty.gitconfig"), "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0"} {
		t.Setenv(name, v)
	}
	for _, k := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_WORK_TREE", "CODEX_THREAD_ID", "CODEX_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(k, "")
		must(t, os.Unsetenv(k))
	}
	catalog := filepath.Join(profile, ".agents", "plugins", "marketplace.json")
	write(t, catalog, `{"name":"local-lab","plugins":[{"name":"unrelated","source":{"source":"local","path":"./plugins/unrelated"},"category":"Productivity","policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"}}]}`)
	write(t, filepath.Join(profile, "plugins/unrelated/plugin.json"), `{"name":"unrelated","description":"Other fixture","version":"1.0.0"}`)
	var previous string
	scriptMode := os.Getenv("DEV_MGMT_TEST_INSTALL")
	repo, e := filepath.Abs("../..")
	must(t, e)
	for i := 1; i <= 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		cmd := exec.CommandContext(ctx, exe, "install", "--json", `{"confirm":true}`)
		if scriptMode != "" {
			if scriptMode != "source" && scriptMode != "archives" {
				t.Fatal("unexpected script mode")
			}
			if runtime.GOOS == "windows" {
				argv := []string{"-NoProfile", "-NonInteractive", "-File", filepath.Join(repo, "scripts", "install.ps1")}
				if scriptMode == "source" {
					argv = append(argv, "-FromSource")
				} else {
					argv = append(argv, "-ArchiveDirectory", filepath.Join(repo, "dist"))
				}
				cmd = exec.CommandContext(ctx, "pwsh", argv...)
			} else {
				argv := []string{filepath.Join(repo, "scripts", "install.sh"), "--" + scriptMode}
				if scriptMode == "archives" {
					argv = append(argv, filepath.Join(repo, "dist"))
				}
				cmd = exec.CommandContext(ctx, "sh", argv...)
			}
		}
		cmd.Dir = client
		out, e := cmd.CombinedOutput()
		cancel()
		if e != nil {
			t.Fatalf("install %d: %v %s", i, e, out)
		}
		var resp struct {
			OK   bool
			Data struct {
				Cache     string
				Installed bool
			}
		}
		must(t, json.Unmarshal(out, &resp))
		inside := false
		for p := resp.Data.Cache; p != filepath.Dir(p); p = filepath.Dir(p) {
			if samePath(p, home) {
				inside = true
				break
			}
		}
		if !resp.OK || !resp.Data.Installed || !inside {
			t.Fatalf("installation not found in isolated CODEX_HOME %q, got %q", home, resp.Data.Cache)
		}
		if i > 1 && previous != resp.Data.Cache {
			t.Fatal("cache path changed")
		}
		previous = resp.Data.Cache
		if !strings.Contains(content(t, catalog), "unrelated") || strings.Count(content(t, catalog), `"name": "dev-mgmt"`) != 1 {
			t.Fatal("catalog clobbered")
		}
		verifyDiscovery(t, client, previous)
		t.Logf("pass %d: unique installed package, cache digest, doctor and skills/list", i)
	}
}
func verifyDiscovery(t *testing.T, client, cache string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio")
	cmd.Dir = client
	stdin, e := cmd.StdinPipe()
	must(t, e)
	out, e := cmd.StdoutPipe()
	must(t, e)
	must(t, cmd.Start())
	defer func() {
		_ = stdin.Close()
		timer := time.AfterFunc(2*time.Second, cancel)
		defer timer.Stop()
		_ = cmd.Wait()
	}()
	reader := bufio.NewReader(out)
	call := func(id int, method string, params Object) json.RawMessage {
		t.Helper()
		req := Object{"method": method, "params": params}
		if id > 0 {
			req["id"] = id
		}
		must(t, json.NewEncoder(stdin).Encode(req))
		if id == 0 {
			return nil
		}
		for {
			b, e := reader.ReadBytes('\n')
			must(t, e)
			var resp struct {
				ID     int
				Result json.RawMessage
				Error  json.RawMessage
			}
			if json.Unmarshal(b, &resp) != nil || resp.ID != id {
				continue
			}
			if len(resp.Error) > 0 {
				t.Fatal("app-server rejected " + method)
			}
			return resp.Result
		}
	}
	call(1, "initialize", Object{"clientInfo": Object{"name": "dev_mgmt_test", "title": "isolated validation", "version": Version}, "capabilities": Object{"experimentalApi": true}})
	call(0, "initialized", Object{})
	b := call(2, "skills/list", Object{"cwds": []string{client}, "forceReload": true})
	var result struct {
		Data []struct {
			Skills []struct {
				Name, PluginID, Path string
				Enabled              bool
			}
		}
	}
	must(t, json.Unmarshal(b, &result))
	n := 0
	for _, d := range result.Data {
		for _, s := range d.Skills {
			if s.PluginID == "dev-mgmt@local-lab" && s.Name == "dev-mgmt:workspace" && s.Enabled {
				if !samePath(s.Path, filepath.Join(cache, "skills", "workspace", "SKILL.md")) {
					t.Fatal("wrong skill cache")
				}
				n++
			}
		}
	}
	if n != 1 {
		t.Fatal(fmt.Sprintf("expected one enabled dev-mgmt:workspace, got %d", n))
	}
}
