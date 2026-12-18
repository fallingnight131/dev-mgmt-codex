package dm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

// Copies of the current test binary stand in for external CLIs. No real
// account, plugin catalog or server is needed for the default test suite.
func fixtureCommand() (int, bool) {
	args := os.Args[1:]
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "--root":
		if os.Getenv("DM_TEST_MODE") == "doctor-failed" {
			return 2, true
		}
		return Main(args, os.Stdin, os.Stdout), true
	case "api":
		if len(args) < 6 || args[1] != "--hostname" || args[2] != "example.invalid" || args[3] != "--method" {
			return 2, true
		}
		if len(args) > 6 {
			var obj Object
			if len(args) != 8 || args[6] != "--input" || args[7] != "-" || json.NewDecoder(os.Stdin).Decode(&obj) != nil || obj["title"] != "示例" {
				return 2, true
			}
		}
		fmt.Print(os.Getenv("DM_TEST_API"))
		return 0, true
	case "plugin":
		if args[len(args)-1] != "--json" {
			return 2, true
		}
		mode := os.Getenv("DM_TEST_MODE")
		if mode == args[1]+"-failed" {
			fmt.Fprint(os.Stderr, sampleAssignment+"error-placeholder")
			return 2, true
		}
		if mode == "malformed" {
			fmt.Print("??")
			return 0, true
		}
		id := os.Getenv("DM_TEST_PLUGIN")
		path := os.Getenv("DM_TEST_PATH")
		if args[1] == "add" && args[2] == id {
			if mode == "other" {
				id = "unrelated"
			}
			if mode == "missing" {
				path = filepath.Dir(path)
			}
			_ = json.NewEncoder(os.Stdout).Encode(Object{"pluginId": id, "installedPath": path})
			return 0, true
		}
		if args[1] == "list" {
			item := Object{"pluginId": id, "installed": true, "enabled": mode != "disabled"}
			installed := []Object{item}
			if mode == "duplicate" {
				installed = append(installed, item)
			}
			_ = json.NewEncoder(os.Stdout).Encode(Object{"installed": installed})
			return 0, true
		}
		return 2, true
	}
	return 0, false
}
func fixtureTools(t *testing.T, names ...string) string {
	t.Helper()
	bin := t.TempDir()
	exe, e := os.Executable()
	must(t, e)
	for _, tool := range names {
		file := tool
		if runtime.GOOS == "windows" {
			file += ".exe"
		}
		dest := filepath.Join(bin, file)
		must(t, copyNew(exe, dest))
		must(t, os.Chmod(dest, 0700))
	}
	t.Setenv("DM_TEST_TOOLS", "isolated")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tool := range names {
		p, e := exec.LookPath(tool)
		must(t, e)
		if !samePath(filepath.Dir(p), bin) {
			t.Fatalf("external %s not isolated", tool)
		}
	}
	return bin
}
func isolatedProfile(t *testing.T, p string) {
	t.Helper()
	t.Setenv("HOME", p)
	t.Setenv("USERPROFILE", p)
	t.Setenv("CODEX_HOME", filepath.Join(p, "codex-home"))
}
func TestInstallerReceipts(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	profile := t.TempDir()
	isolatedProfile(t, profile)
	bin := fixtureTools(t, "codex")
	catalog := filepath.Join(profile, ".agents/plugins/marketplace.json")
	original := "{\"name\":\"user\",\"plugins\":[{\"name\":\"keep\"}],\"info\":{\"user\":true}}\n"
	write(t, catalog, original)
	plan, e := installPlugin(w, confirmation{})
	must(t, e)
	data := plan.(Object)
	dir := data["source"].(string)
	if data["installed"] != false || exists(dir) || content(t, catalog) != original {
		t.Fatal("dry run modified profile")
	}
	t.Setenv("DM_TEST_PLUGIN", "dev-mgmt@user")
	t.Setenv("DM_TEST_PATH", dir)
	t.Run("no programs", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, e := installPlugin(w, confirmation{})
		wantError(t, e, "Codex CLI")
		t.Setenv("PATH", bin)
		_, e = installPlugin(w, confirmation{})
		wantError(t, e, "Git")
	})
	lock, e := acquire(filepath.Join(profile, meta, "install.lock"))
	must(t, e)
	_, e = installPlugin(w, confirmation{true})
	lock()
	wantError(t, e, "BUSY")
	for _, tc := range []struct{ mode, msg string }{{"add-failed", "已隐藏"}, {"malformed", "预期安装回执"}, {"other", "回执不匹配"}, {"missing", "缺失"}, {"list-failed", "已隐藏"}, {"disabled", "唯一"}, {"duplicate", "唯一"}, {"doctor-failed", "自检"}, {"", ""}} {
		t.Run("receipt-"+tc.mode, func(t *testing.T) {
			t.Setenv("DM_TEST_MODE", tc.mode)
			got, e := installPlugin(w, confirmation{true})
			if tc.msg != "" {
				wantError(t, e, tc.msg)
				if strings.Contains(e.Error(), "error-placeholder") || got.(Object)["installed"] == true {
					t.Fatal("leak or false success")
				}
			} else {
				must(t, e)
				if got.(Object)["installed"] != true || !samePath(got.(Object)["cli"].(string), filepath.Join(dir, "bin", binaryName())) {
					t.Fatal("no verified cache")
				}
			}
			backup := filepath.Join(profile, meta, "catalog-backups", digest([]byte(original))+".json")
			if content(t, backup) != original || !strings.Contains(content(t, catalog), "keep") || strings.Count(content(t, catalog), "\"name\": \"dev-mgmt\"") != 1 {
				t.Fatal("lost or duplicated personal catalog entry")
			}
		})
	}
	write(t, filepath.Join(dir, "plugin.json"), "user modified")
	_, e = installPlugin(w, confirmation{true})
	wantError(t, e, "已变化")
	if content(t, filepath.Join(dir, "plugin.json")) != "user modified" {
		t.Fatal("overwrote altered source")
	}
}
func TestInstallPreflight(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	fixtureTools(t, "codex")
	for _, raw := range []string{"null", "{}", "{\"name\":\"abc\",\"plugins\":[1]}"} {
		_, _, e := marketplace([]byte(raw), "")
		wantError(t, e, "")
	}
	t.Run("home missing", func(t *testing.T) {
		isolatedProfile(t, "")
		_, e := installPlugin(w, confirmation{})
		wantError(t, e, "")
		isolatedProfile(t, s.file("missing"))
		_, e = installPlugin(w, confirmation{})
		wantError(t, e, "")
	})
	for _, tc := range []struct{ p, kind string }{
		{".agents", "link"}, {meta + "/plugins", "link"}, {meta + "/install.lock", "link"},
		{".agents/plugins/marketplace.json", "dir"}, {".agents/plugins/marketplace.json", "invalid"},
		{meta + "/catalog-backups", "link"}, {meta + "/catalog-backups", "file"},
	} {
		t.Run(tc.p+"/"+tc.kind, func(t *testing.T) {
			profile := t.TempDir()
			isolatedProfile(t, profile)
			dst := filepath.Join(profile, tc.p)
			if strings.Contains(tc.p, "catalog-backups") {
				write(t, filepath.Join(profile, ".agents/plugins/marketplace.json"), "{\"name\":\"me\",\"plugins\":[]}")
			}
			switch tc.kind {
			case "link":
				linkDir(t, t.TempDir(), dst)
			case "dir":
				must(t, os.MkdirAll(dst, 0700))
			default:
				write(t, dst, "invalid")
			}
			_, e := installPlugin(w, confirmation{true})
			wantError(t, e, "")
		})
	}
	name, data, e := marketplace(nil, "./"+installFolder+"/test")
	must(t, e)
	if name != "fallingnight-tools" || !bytes.Contains(data, []byte("dev-mgmt")) {
		t.Fatal("invalid new catalog")
	}
}
func TestPackageStaging(t *testing.T) {
	s := lab(t)
	exe := s.file("cli")
	write(t, exe, "cli")
	checksum := digest([]byte("cli"))
	dir := s.file("pkg")
	for _, c := range []struct{ file, src, sha string }{{"../entry", exe, checksum}, {"plugin.json", s.file("missing"), checksum}, {"plugin.json", exe, "wrong"}, {"bin", exe, checksum}} {
		err := preparePackage(dir, c.src, c.sha, map[string][]byte{c.file: []byte("data")})
		wantError(t, err, "")
		if exists(dir) {
			t.Fatal("incomplete package published")
		}
	}
	wantError(t, preparePackage(filepath.Join(exe, "child"), exe, checksum, nil), "")
	wantError(t, checkPackage(dir, checksum, map[string][]byte{"../bad": nil}), "")
	wantError(t, checkPackage(dir, checksum, nil), "CLI")
	linkDir(t, t.TempDir(), filepath.Join(dir, "bin"))
	wantError(t, checkPackage(dir, checksum, nil), "链接")
}

type unreadablePackage struct{ fstest.MapFS }

func (unreadablePackage) ReadFile(string) ([]byte, error) { return nil, errInterrupted }

func TestInstallPreservesCatalog(t *testing.T) {
	s := lab(t)
	w := s.workspace("lead")
	fixtureTools(t, "codex")
	profile := t.TempDir()
	isolatedProfile(t, profile)
	catalog := filepath.Join(profile, ".agents/plugins/marketplace.json")
	raw := []byte("{\"name\":\"me\",\"plugins\":[]}")
	backup := filepath.Join(profile, meta, "catalog-backups", digest(raw)+".json")
	write(t, catalog, string(raw))
	write(t, backup, "previously damaged")
	_, e := installPlugin(w, confirmation{true})
	wantError(t, e, "备份核验失败")
	if content(t, catalog) != string(raw) || content(t, backup) != "previously damaged" {
		t.Fatal("overwrote catalog or backup")
	}
	wantError(t, replaceCatalog(catalog, nil, []byte("new")), "并发变化")
	if content(t, catalog) != string(raw) {
		t.Fatal("overwrote concurrent changes")
	}
	files := fstest.MapFS{"dev-mgmt/plugin.json": {Data: []byte("{}")}}
	_, e = readPackage(files)
	wantError(t, e, "清单")
	_, e = readPackage(fstest.MapFS{})
	wantError(t, e, "")
	_, e = readPackage(unreadablePackage{files})
	wantError(t, e, errInterrupted.Error())
	err := preparePackage(s.file("bad-package"), "unused", "", map[string][]byte{"a": nil, "a/inner": nil})
	wantError(t, err, "")
	if exists(s.file("bad-package")) {
		t.Fatal("exposed inconsistent package")
	}
}

func TestInstallInputFailures(t *testing.T) {
	s := lab(t)
	profile := t.TempDir()
	isolatedProfile(t, profile)
	fixtureTools(t, "codex")
	original := "{\"name\":\"local\",\"plugins\":[]}"
	catalog := filepath.Join(profile, ".agents/plugins/marketplace.json")
	write(t, catalog, original)
	source := s.file("cli")
	broken := fstest.MapFS{"dev-mgmt/plugin.json": {Data: []byte("{}")}}
	_, e := installFrom(profile, source, broken, confirmation{true})
	if !os.IsNotExist(e) {
		t.Fatal("missing executable not detected", e)
	}
	write(t, source, "fixture")
	_, e = installFrom(profile, source, broken, confirmation{true})
	wantError(t, e, "清单")
	_, e = installFrom(profile, source, unreadablePackage{broken}, confirmation{true})
	wantError(t, e, errInterrupted.Error())
	if exists(filepath.Join(profile, meta)) || content(t, catalog) != original {
		t.Fatal("invalid distribution touched profile")
	}
	backup := filepath.Join(profile, meta, "catalog-backups", digest([]byte(original))+".json")
	must(t, os.MkdirAll(backup, 0700))
	write(t, filepath.Join(backup, "keep.txt"), "user file")
	_, e = installPlugin(s.workspace("lead"), confirmation{true})
	wantError(t, e, "非普通文件")
	if content(t, filepath.Join(backup, "keep.txt")) != "user file" || content(t, catalog) != original {
		t.Fatal("overwrote existing backup or catalog")
	}
}

func TestInstallerPrivateStagingRollback(t *testing.T) {
	s := lab(t)
	root := s.file("isolated")
	src := s.file("fixture")
	write(t, src, "fixture binary")
	keep := filepath.Join(root, ".install-other", "owned-by-someone-else")
	write(t, keep, "untouched")
	for _, files := range []map[string][]byte{{"plugin.json": []byte("manifest")}, {"nested/doc.md": nil, "../outside": nil}} {
		wantError(t, preparePackage(filepath.Join(root, "target"), src, "bad-digest", files), "")
		all, e := os.ReadDir(root)
		must(t, e)
		if len(all) != 1 || all[0].Name() != ".install-other" || content(t, keep) != "untouched" {
			t.Fatal("failed install left partial files or changed another installation", all)
		}
	}
}
