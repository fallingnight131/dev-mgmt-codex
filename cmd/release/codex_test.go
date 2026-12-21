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
			len(args) == 4 && args[0] == "plugin" && args[1] == "add" && strings.HasPrefix(args[2], "dev-mgmt@") &&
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
	for _, scenario := range []string{"clean", "existing-personal", "migration", "custom-location"} {
		t.Run(scenario, func(t *testing.T) { testMarketplaceInstall(t, scenario) })
	}
}

// The archive itself is a marketplace. Register it from a stable directory
// without copying anything into a user's personal catalog or install cache.
func testMarketplaceInstall(t *testing.T, scenario string) {
	root := t.TempDir()
	profile, client := filepath.Join(root, "test user"), filepath.Join(root, "project")
	home := filepath.Join(profile, ".codex")
	source := filepath.Join(home, "marketplaces", marketName)
	if scenario == "custom-location" {
		home = filepath.Join(root, "用户数据", "Codex")
		source = filepath.Join(root, "开发 工具", marketName)
	}
	for _, dir := range []string{profile, home, client} {
		must(t, os.MkdirAll(dir, 0700))
	}
	for key, val := range map[string]string{
		"HOME": profile, "USERPROFILE": profile, "CODEX_HOME": home, "DEV_MGMT_HOME": "",
		"GIT_CONFIG_GLOBAL": filepath.Join(root, "gitconfig"), "GIT_CONFIG_NOSYSTEM": "1", "GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "file",
	} {
		t.Setenv(key, val)
	}
	for _, key := range []string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_WORK_TREE", "CODEX_THREAD_ID", "CODEX_API_KEY", "OPENAI_API_KEY"} {
		t.Setenv(key, "")
		must(t, os.Unsetenv(key))
	}
	migrating := scenario == "migration"
	var checkPersonal func()
	if migrating || scenario == "existing-personal" {
		checkPersonal = installPersonalFixtures(t, client, profile, home, migrating)
	}
	checkProfile := func() {
		t.Helper()
		if checkPersonal == nil {
			checkAbsent(t, filepath.Join(profile, ".agents"))
		} else {
			checkPersonal()
		}
		checkAbsent(t, filepath.Join(profile, ".dev-mgmt"))
		if !migrating {
			checkAbsent(t, filepath.Join(home, "plugins", "dev-mgmt"))
		}
	}

	target := platform{runtime.GOOS, runtime.GOARCH}
	unpackForCodex(t, source, target)
	dest := filepath.Join(source, pluginDir)
	const pluginID = "dev-mgmt@" + marketName
	var receipt json.RawMessage
	runJSON(t, client, &receipt, "codex", "plugin", "marketplace", "add", source, "--json")
	checkMarket(t, client, source, true)
	if migrating {
		runJSON(t, client, &receipt, "codex", "plugin", "remove", legacyID, "--json")
	}
	checkProfile()
	memory := filepath.Join(client, ".dev-mgmt", "memory", "test.md")
	library := filepath.Join(home, "dev-mgmt", "git-identities.yaml")
	var saved []byte
	for i := 1; i <= 2; i++ {
		var installed struct{ PluginID, InstalledPath, Version string }
		runJSON(t, client, &installed, "codex", "plugin", "add", pluginID, "--json")
		cache := installed.InstalledPath
		if installed.PluginID != pluginID || installed.Version != dm.Version || !filepath.IsAbs(cache) {
			t.Fatalf("unexpected install receipt: %+v", installed)
		}
		sameFile(t, filepath.Dir(cache), filepath.Join(home, "plugins", "cache", marketName, "dev-mgmt"))
		checkPlugin(t, client, marketName, pluginID, dm.Version, dest)
		for _, name := range append([]string{target.binaryPath()}, bundlePaths...) {
			if sub, ok := strings.CutPrefix(name, pluginDir); ok {
				if !bytes.Equal(readFile(t, filepath.Join(cache, sub)), readFile(t, filepath.Join(dest, sub))) {
					t.Fatalf("stale cache file %s", name)
				}
			}
		}
		var doctor struct {
			OK      bool
			Version string
			Data    struct{ Initialized bool }
		}
		exe := filepath.Join(cache, "bin", target.binary())
		runJSON(t, client, &doctor, exe, "doctor")
		if !doctor.OK || doctor.Version != dm.Version || doctor.Data.Initialized {
			t.Fatal("unexpected doctor result")
		}
		verifyDiscovery(t, client, cache, pluginID)
		if i == 1 {
			checkAbsent(t, filepath.Dir(library))
			runJSON(t, client, &receipt, exe, "identity", "add", "--json", `{"id":"native","name":"Fixture","email":"native@example.invalid","confirm":true}`)
			saved = readFile(t, library)
			if !bytes.Contains(saved, []byte("native@example.invalid")) {
				t.Fatal("missing Git identity")
			}
		} else if !bytes.Equal(saved, readFile(t, library)) {
			t.Fatal("reinstall changed Git identities")
		}
		checkAbsent(t, filepath.Join(client, ".dev-mgmt"))
		checkProfile()
		t.Logf("pass %d: verified source, cache, doctor, skills, hooks and identity storage", i)
	}
	storeFile(t, memory, []byte("preserve"))
	var removed struct{ PluginID string }
	runJSON(t, client, &removed, "codex", "plugin", "remove", pluginID, "--json")
	if removed.PluginID != pluginID {
		t.Fatal("wrong plugin removed")
	}
	checkPlugin(t, client, marketName, "", "", "")
	runJSON(t, client, &receipt, "codex", "plugin", "marketplace", "remove", marketName, "--json")
	checkMarket(t, client, source, false)
	checkProfile()
	if !bytes.Equal(saved, readFile(t, library)) || string(readFile(t, memory)) != "preserve" {
		t.Fatal("native uninstall changed identities or project memory")
	}
	readFile(t, filepath.Join(dest, "plugin.json"))
	t.Log("uninstall preserved source files, other plugins, identities and project memory")
	if migrating {
		installLegacy(t, client)
		t.Log("restored the old plugin ID from the unchanged personal marketplace")
	}
}

func checkAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("expected no entry at %s: %v", path, err)
	}
}

const legacyID = "dev-mgmt@shared-personal"

func installLegacy(t *testing.T, client string) {
	t.Helper()
	var receipt struct{ PluginID, Version string }
	runJSON(t, client, &receipt, "codex", "plugin", "add", legacyID, "--json")
	if receipt.PluginID != legacyID || receipt.Version != "0.3.0" {
		t.Fatalf("unexpected legacy installation: %+v", receipt)
	}
}

func installPersonalFixtures(t *testing.T, client, profile, home string, migrating bool) func() {
	t.Helper()
	catalog := filepath.Join(profile, catalogPath)
	other := filepath.Join(home, "plugins", "other", "plugin.json")
	otherBytes := []byte(`{"name":"other","version":"1.0.0","description":"Test plugin"}`)
	storeFile(t, other, otherBytes)
	storeFile(t, filepath.Join(filepath.Dir(other), "skills", "sample", "SKILL.md"), []byte("---\nname: sample\ndescription: Test skill\n---\n\nTest fixture.\n"))
	initial := []byte(`{"name":"shared-personal","interface":{"displayName":"My tools"},"plugins":[{"name":"other","source":{"source":"local","path":"./.codex/plugins/other"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"},"category":"Productivity"}]}`)
	old := filepath.Join(home, "plugins", "dev-mgmt", "plugin.json")
	oldBytes := []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json","name":"dev-mgmt","version":"0.3.0","description":"Legacy fixture"}`)
	if migrating {
		storeFile(t, old, oldBytes)
		storeFile(t, filepath.Join(filepath.Dir(old), "skills", "workspace", "SKILL.md"), []byte("---\nname: workspace\ndescription: Legacy fixture\n---\n\nTest fixture.\n"))
		initial = bytes.Replace(initial, []byte(`]}`), []byte(`,{"name":"dev-mgmt","source":{"source":"local","path":"./.codex/plugins/dev-mgmt"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"},"category":"Productivity"}]}`), 1)
	}
	storeFile(t, catalog, initial)
	var receipt struct{ PluginID, Version, InstalledPath string }
	runJSON(t, client, &receipt, "codex", "plugin", "add", "other@shared-personal", "--json")
	if receipt.PluginID != "other@shared-personal" || receipt.Version == "" {
		t.Fatal("existing plugin missing")
	}
	if migrating {
		installLegacy(t, client)
	}
	return func() {
		t.Helper()
		checkPlugin(t, client, "shared-personal", receipt.PluginID, receipt.Version, filepath.Dir(other))
		if migrating && !bytes.Equal(readFile(t, old), oldBytes) {
			t.Fatal("legacy plugin source changed")
		}
		if !bytes.Equal(readFile(t, catalog), initial) || !bytes.Equal(readFile(t, other), otherBytes) ||
			!bytes.Equal(readFile(t, filepath.Join(receipt.InstalledPath, "plugin.json")), otherBytes) {
			t.Fatal("personal catalog or other plugin changed")
		}
	}
}

func checkMarket(t *testing.T, client, source string, want bool) {
	t.Helper()
	var listing struct{ Marketplaces []struct{ Name, Root string } }
	runJSON(t, client, &listing, "codex", "plugin", "marketplace", "list", "--json")
	found := 0
	for _, m := range listing.Marketplaces {
		if m.Name == marketName {
			sameFile(t, m.Root, source)
			found++
		}
	}
	if (found == 1) != want || found > 1 {
		t.Fatalf("unexpected count for %s: %d", marketName, found)
	}
}

func checkPlugin(t *testing.T, client, market, id, version, dest string) {
	t.Helper()
	var list struct {
		Installed []struct {
			PluginID, Version  string
			Enabled, Installed bool
			Source             struct{ Path string }
		}
	}
	runJSON(t, client, &list, "codex", "plugin", "list", "--marketplace", market, "--json")
	if id == "" {
		if len(list.Installed) != 0 {
			t.Fatal("plugin still installed after removal")
		}
		return
	}
	if len(list.Installed) != 1 {
		t.Fatalf("expected one installed plugin in %s, got %d", market, len(list.Installed))
	}
	item := list.Installed[0]
	if item.PluginID != id || item.Version != version || !item.Enabled || !item.Installed {
		t.Fatalf("unexpected state for %s: %+v", id, item)
	}
	sameFile(t, item.Source.Path, dest)
}

func verifyDiscovery(t *testing.T, client, cache, pluginID string) {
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
	// Discovery is independent of trust. Do not approve hooks on behalf of
	// the user, even in a disposable profile.
	var listed struct {
		Data []struct {
			Hooks []struct {
				PluginID, EventName, HandlerType, SourcePath, Source, TrustStatus, Command string
				Enabled                                                                    bool
			}
			Errors []json.RawMessage
		}
	}
	must(t, json.Unmarshal(call(3, "hooks/list", dm.Object{"cwds": []string{client}}), &listed))
	want := map[string]bool{"userPromptSubmit": true, "postCompact": true, "stop": true}
	for _, d := range listed.Data {
		if len(d.Errors) > 0 {
			t.Fatal("hook discovery returned errors")
		}
		for _, h := range d.Hooks {
			if h.PluginID != pluginID {
				continue
			}
			if !want[h.EventName] || !h.Enabled || h.TrustStatus != "untrusted" || h.Source != "plugin" || h.HandlerType != "command" || !strings.Contains(h.Command, "dev-mgmt") {
				t.Fatal("unexpected plugin hook", h.EventName, h.TrustStatus)
			}
			sameFile(t, h.SourcePath, filepath.Join(cache, "plugin.json"))
			delete(want, h.EventName)
		}
	}
	if len(want) > 0 {
		t.Fatal("missing plugin hooks", want)
	}
}
