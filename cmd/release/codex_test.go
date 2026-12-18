package main

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fallingnight131/dev-mgmt-codex/internal/dm"
)

const pluginID = "dev-mgmt@" + marketName

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	must(t, err)
	return b
}

func sameFile(t *testing.T, a, b string) {
	t.Helper()
	left, err := os.Stat(a)
	must(t, err)
	right, err := os.Stat(b)
	must(t, err)
	if !os.SameFile(left, right) {
		t.Fatalf("paths refer to different files: %s and %s", a, b)
	}
}

// Only extract a zip matching the current build's manifest, audited files and
// host executable. This also lets us exercise a downloaded release, offline.
func unpackForCodex(t *testing.T, dir string, p platform) {
	t.Helper()
	dist := os.Getenv("DEV_MGMT_TEST_DIST")
	if dist == "" {
		dist = "../../dist"
	}
	raw := readFile(t, filepath.Join(dist, p.name()))
	sums := readFile(t, filepath.Join(dist, "SHA256SUMS"))
	line := fmt.Sprintf("%x  %s", sha256.Sum256(raw), p.name())
	if !bytes.Contains(append([]byte{'\n'}, sums...), []byte("\n"+line+"\n")) {
		t.Fatal("archive does not match SHA256SUMS")
	}
	local := readFile(t, filepath.Join("../..", p.binaryPath()))
	must(t, p.verify(local))
	must(t, p.checkArchive(raw, sourceBundle(t), local))
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	must(t, err)
	for _, entry := range z.File {
		path := filepath.Join(dir, filepath.FromSlash(entry.Name))
		r, err := entry.Open()
		must(t, err)
		data, err := io.ReadAll(r)
		must(t, err)
		must(t, r.Close())
		storeFile(t, path, data)
		must(t, os.Chmod(path, entry.Mode()))
	}
}

func runJSON(t *testing.T, cwd string, result any, exe string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for attempt := 0; ; attempt++ {
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = cwd
		data, err := cmd.Output()
		if err == nil {
			must(t, json.Unmarshal(data, result))
			return
		}
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%s %v: %v", exe, args, err)
		}
		// Windows can briefly hold the cache after doctor or skills/list.
		// Retry only the native add failure before Codex replaced that cache.
		if attempt < 2 && runtime.GOOS == "windows" && exe == "codex" &&
			len(args) == 4 && args[0] == "plugin" && args[1] == "add" && args[2] == pluginID &&
			bytes.Contains(exit.Stderr, []byte("failed to back up plugin cache entry")) &&
			bytes.Contains(exit.Stderr, []byte("(os error 5)")) {
			t.Logf("Windows denied cache backup, retrying native add (%d/2)", attempt+1)
			time.Sleep(time.Duration(attempt+1) * time.Second)
			continue
		}
		t.Fatalf("%s %v: %v: %s", exe, args, err, exit.Stderr)
	}
}

func TestActualCodex(t *testing.T) {
	if os.Getenv("DEV_MGMT_TEST_CODEX") != "1" {
		t.Skip("opt in after building the platform archives")
	}
	root := t.TempDir()
	source := filepath.Join(root, "marketplace with spaces")
	target := platform{runtime.GOOS, runtime.GOARCH}
	unpackForCodex(t, source, target)
	profile, home, client := filepath.Join(root, "profile"), filepath.Join(root, "isolated codex"), filepath.Join(root, "project")
	for _, dir := range []string{profile, home, client} {
		must(t, os.MkdirAll(dir, 0700))
	}
	for key, val := range map[string]string{
		"HOME": profile, "USERPROFILE": profile, "CODEX_HOME": home, "DEV_MGMT_HOME": filepath.Join(profile, ".dev-mgmt"),
		"GIT_CONFIG_GLOBAL": filepath.Join(root, "gitconfig"), "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "file",
	} {
		t.Setenv(key, val)
	}
	for _, key := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_WORK_TREE", "CODEX_THREAD_ID", "CODEX_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(key, "")
		must(t, os.Unsetenv(key))
	}
	catalog := filepath.Join(profile, catalogPath)
	unrelated := []byte(`{"name":"other","plugins":[]}`)
	storeFile(t, catalog, unrelated)
	for i := 1; i <= 2; i++ {
		var market struct{ MarketplaceName, InstalledRoot string }
		runJSON(t, client, &market, "codex", "plugin", "marketplace", "add", source, "--json")
		if market.MarketplaceName != marketName {
			t.Fatal("wrong marketplace")
		}
		sameFile(t, market.InstalledRoot, source)
		var installed struct{ PluginID, InstalledPath string }
		runJSON(t, client, &installed, "codex", "plugin", "add", pluginID, "--json")
		cache := installed.InstalledPath
		if installed.PluginID != pluginID || !filepath.IsAbs(cache) {
			t.Fatalf("unexpected plugin %q at %q", installed.PluginID, cache)
		}
		// Codex expands Windows short paths (e.g. USERNA~1) in its receipt.
		// Compare the actual cache directory, independent of its spelling.
		sameFile(t, filepath.Dir(cache), filepath.Join(home, "plugins", "cache", marketName, "dev-mgmt"))
		if !enabled(t, client) {
			t.Fatal("plugin not enabled")
		}
		for _, name := range append([]string{target.binaryPath()}, bundlePaths...) {
			if sub, ok := strings.CutPrefix(name, pluginDir); ok {
				if !bytes.Equal(readFile(t, filepath.Join(cache, sub)), readFile(t, filepath.Join(source, name))) {
					t.Fatalf("stale cache file %s", name)
				}
			}
		}
		var doctor struct {
			OK      bool
			Version string
			Data    struct{ Initialized bool }
		}
		runJSON(t, client, &doctor, filepath.Join(cache, "bin", target.binary()), "doctor")
		if !doctor.OK || doctor.Version != dm.Version || doctor.Data.Initialized {
			t.Fatal("unexpected doctor result")
		}
		if _, err := os.Stat(filepath.Join(client, ".dev-mgmt")); !os.IsNotExist(err) {
			t.Fatal("installation changed the project")
		}
		verifyDiscovery(t, client, cache)
		t.Logf("pass %d: verified native install, scoped listing, cached files, doctor and skills/list", i)
	}
	memory := filepath.Join(client, ".dev-mgmt", "memory", "test.md")
	storeFile(t, memory, []byte("preserve"))
	var removed struct{ PluginID string }
	runJSON(t, client, &removed, "codex", "plugin", "remove", pluginID, "--json")
	if removed.PluginID != pluginID || enabled(t, client) {
		t.Fatal("plugin still installed")
	}
	var market struct{ MarketplaceName string }
	runJSON(t, client, &market, "codex", "plugin", "marketplace", "remove", marketName, "--json")
	if market.MarketplaceName != marketName || !bytes.Equal(readFile(t, catalog), unrelated) || string(readFile(t, memory)) != "preserve" {
		t.Fatal("unexpected marketplace removal or user data changes")
	}
	_, err := loadBundle(source)
	must(t, err)
	t.Log("native uninstall retained the marketplace files, personal catalog and project memory")
}

func enabled(t *testing.T, client string) bool {
	t.Helper()
	var list struct {
		Installed []struct {
			PluginID, Version  string
			Enabled, Installed bool
		}
	}
	runJSON(t, client, &list, "codex", "plugin", "list", "--marketplace", marketName, "--json")
	if len(list.Installed) == 0 {
		return false
	}
	item := list.Installed[0]
	if len(list.Installed) != 1 || item.PluginID != pluginID || !item.Installed || !item.Enabled || item.Version != dm.Version {
		t.Fatal("unexpected installation state")
	}
	return true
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
	call := func(id int, method string, params dm.Object) json.RawMessage {
		t.Helper()
		req := dm.Object{"method": method, "params": params}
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
	call(1, "initialize", dm.Object{"clientInfo": dm.Object{"name": "dev_mgmt_test", "title": "isolated validation", "version": dm.Version}, "capabilities": dm.Object{"experimentalApi": true}})
	call(0, "initialized", dm.Object{})
	b := call(2, "skills/list", dm.Object{"cwds": []string{client}, "forceReload": true})
	var result struct {
		Data []struct {
			Skills []struct {
				Name, PluginID, Path string
				Enabled              bool
				Interface            struct{ IconSmall, IconLarge string }
			}
		}
	}
	must(t, json.Unmarshal(b, &result))
	n := 0
	for _, d := range result.Data {
		for _, s := range d.Skills {
			if s.PluginID == pluginID && s.Name == "dev-mgmt:workspace" && s.Enabled {
				base := filepath.Join(cache, "skills", "workspace")
				sameFile(t, s.Path, filepath.Join(base, "SKILL.md"))
				sameFile(t, s.Interface.IconSmall, filepath.Join(base, "assets", "icon.svg"))
				sameFile(t, s.Interface.IconLarge, filepath.Join(base, "assets", "logo.svg"))
				n++
			}
		}
	}
	if n != 1 {
		t.Fatalf("expected one enabled dev-mgmt:workspace, got %d", n)
	}
}
