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
	for _, market := range []string{marketName, "shared-personal"} {
		t.Run(market, func(t *testing.T) { testPersonalInstall(t, market) })
	}
}

// Emulate the documented file operations in a disposable profile. The released
// plugin itself never installs software or edits a user's marketplace.
func testPersonalInstall(t *testing.T, market string) {
	root := t.TempDir()
	source := filepath.Join(root, "release with spaces")
	target := platform{runtime.GOOS, runtime.GOARCH}
	unpackForCodex(t, source, target)
	profile, client := filepath.Join(root, "test user"), filepath.Join(root, "project")
	home := filepath.Join(profile, ".codex")
	for _, dir := range []string{home, client} {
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
	template := readFile(t, filepath.Join(source, catalogPath))
	pluginID := "dev-mgmt@" + market
	shared := market != marketName
	var otherVersion, otherCache string
	other := filepath.Join(home, "plugins", "other", "plugin.json")
	otherBytes := []byte(`{"name":"other","version":"1.0.0","description":"Test plugin"}`)
	if shared {
		// A pre-existing personal catalog owns the marketplace ID and UI fields.
		storeFile(t, other, otherBytes)
		storeFile(t, filepath.Join(filepath.Dir(other), "skills", "sample", "SKILL.md"), []byte("---\nname: sample\ndescription: Test skill\n---\n\nTest fixture.\n"))
		initial := []byte(`{"name":"shared-personal","interface":{"displayName":"My tools"},"plugins":[{"name":"other","source":{"source":"local","path":"./.codex/plugins/other"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"},"category":"Productivity"}]}`)
		storeFile(t, catalog, initial)
		var receipt struct{ PluginID, Version, InstalledPath string }
		runJSON(t, client, &receipt, "codex", "plugin", "add", "other@"+market, "--json")
		if receipt.PluginID != "other@"+market || receipt.Version == "" {
			t.Fatal("existing plugin missing")
		}
		otherVersion, otherCache = receipt.Version, filepath.Join(receipt.InstalledPath, "plugin.json")
		var current, addition map[string]json.RawMessage
		must(t, json.Unmarshal(readFile(t, catalog), &current))
		must(t, json.Unmarshal(template, &addition))
		var oldEntries, newEntries []json.RawMessage
		must(t, json.Unmarshal(current["plugins"], &oldEntries))
		must(t, json.Unmarshal(addition["plugins"], &newEntries))
		var err error
		current["plugins"], err = json.Marshal(append(oldEntries, newEntries...))
		must(t, err)
		template, err = json.Marshal(current)
		must(t, err)
	}
	dest := filepath.Join(profile, personalDir)
	must(t, os.MkdirAll(filepath.Dir(dest), 0700))
	must(t, os.Rename(filepath.Join(source, personalDir), dest))
	storeFile(t, catalog, template)
	var listing struct{ Marketplaces []struct{ Name, Root string } }
	runJSON(t, client, &listing, "codex", "plugin", "marketplace", "list", "--json")
	found := 0
	for _, m := range listing.Marketplaces {
		if m.Name == market {
			sameFile(t, m.Root, profile)
			found++
		}
	}
	if found != 1 {
		t.Fatal("personal catalog not discovered automatically")
	}

	for i := 1; i <= 2; i++ {
		var installed struct{ PluginID, InstalledPath string }
		runJSON(t, client, &installed, "codex", "plugin", "add", pluginID, "--json")
		cache := installed.InstalledPath
		if installed.PluginID != pluginID || !filepath.IsAbs(cache) {
			t.Fatalf("unexpected install receipt: %+v", installed)
		}
		sameFile(t, filepath.Dir(cache), filepath.Join(home, "plugins", "cache", market, "dev-mgmt"))
		checkPersonalPlugins(t, client, market, dest, true, otherVersion)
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
		runJSON(t, client, &doctor, filepath.Join(cache, "bin", target.binary()), "doctor")
		if !doctor.OK || doctor.Version != dm.Version || doctor.Data.Initialized {
			t.Fatal("unexpected doctor result")
		}
		if _, err := os.Stat(filepath.Join(client, ".dev-mgmt")); !os.IsNotExist(err) {
			t.Fatal("installation changed the project")
		}
		verifyDiscovery(t, client, cache, pluginID)
		t.Logf("pass %d: verified personal source, plugin cache, doctor, skills/list and hooks/list", i)
	}
	memory := filepath.Join(client, ".dev-mgmt", "memory", "test.md")
	storeFile(t, memory, []byte("preserve"))
	var removed struct{ PluginID string }
	runJSON(t, client, &removed, "codex", "plugin", "remove", pluginID, "--json")
	if removed.PluginID != pluginID {
		t.Fatal("wrong plugin removed")
	}
	checkPersonalPlugins(t, client, market, dest, false, otherVersion)
	if !bytes.Equal(readFile(t, catalog), template) || string(readFile(t, memory)) != "preserve" ||
		shared && (!bytes.Equal(readFile(t, other), otherBytes) || !bytes.Equal(readFile(t, otherCache), otherBytes)) {
		t.Fatal("personal catalog, other plugin or project memory changed")
	}
	readFile(t, filepath.Join(dest, "plugin.json"))
	t.Log("native uninstall preserved sources, personal catalog, other plugins and project memory")
}

func checkPersonalPlugins(t *testing.T, client, market, dest string, wantDev bool, otherVersion string) {
	t.Helper()
	var list struct {
		Installed []struct {
			PluginID, Version  string
			Enabled, Installed bool
			Source             struct{ Path string }
		}
	}
	runJSON(t, client, &list, "codex", "plugin", "list", "--marketplace", market, "--json")
	var dev, other int
	for _, item := range list.Installed {
		if !item.Enabled || !item.Installed {
			t.Fatal("plugin disabled unexpectedly", item.PluginID)
		}
		switch item.PluginID {
		case "dev-mgmt@" + market:
			if item.Version != dm.Version {
				t.Fatal("wrong installed version")
			}
			sameFile(t, item.Source.Path, dest)
			dev++
		case "other@" + market:
			if item.Version != otherVersion {
				t.Fatal("existing plugin version changed")
			}
			sameFile(t, item.Source.Path, filepath.Join(filepath.Dir(dest), "other"))
			other++
		default:
			t.Fatal("unexpected plugin", item.PluginID)
		}
	}
	if (dev == 1) != wantDev || dev > 1 || (other == 1) != (otherVersion != "") || other > 1 {
		t.Fatalf("unexpected installation state: dev-mgmt=%d other=%d", dev, other)
	}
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
	// the user, even in the temporary personal catalog.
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
