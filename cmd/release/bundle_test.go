package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func storeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, data, 0600))
}

func TestBundleInputs(t *testing.T) {
	dir := t.TempDir()
	src := sourceBundle(t)
	for name, data := range src {
		storeFile(t, filepath.Join(dir, name), data)
	}
	for _, name := range []string{".env", skillDir + "private/local.json", pluginDir + "bin/dev-mgmt.exe", "scripts/install.sh"} {
		storeFile(t, filepath.Join(dir, name), []byte("local only"))
	}
	files, err := loadBundle(dir)
	must(t, err)
	if len(files) != 16 || len(files) != len(bundlePaths) {
		t.Fatalf("unexpected bundle contents (%d files)", len(files))
	}
	for _, tc := range []struct{ name, before, after string }{
		{catalogPath, "fallingnight-tools", "other"},
		{catalogPath, "./plugins/dev-mgmt", "../outside"},
		{catalogPath, "\"local\"", "\"git\""},
		{catalogPath, "{", ""},
		{pluginDir + "plugin.json", "dev-mgmt", "other"},
		{pluginDir + "plugin.json", "{", ""},
		{skillDir + "assets/icon.svg", string(src[skillDir+"assets/icon.svg"]), ""},
	} {
		filename := filepath.Join(dir, tc.name)
		data := strings.Replace(string(src[tc.name]), tc.before, tc.after, 1)
		storeFile(t, filename, []byte(data))
		if _, err := loadBundle(dir); err == nil {
			t.Fatalf("accepted broken %s", tc.name)
		}
		storeFile(t, filename, src[tc.name])
	}
	file := filepath.Join(dir, skillDir, "SKILL.md")
	must(t, os.Rename(file, file+".bak"))
	if _, err := loadBundle(dir); err == nil {
		t.Fatal("accepted missing skill")
	}
	if os.Symlink(file+".bak", file) == nil {
		if _, err := loadBundle(dir); err == nil {
			t.Fatal("followed a symlink in the release contents")
		}
	}
}

func TestPersonalCatalog(t *testing.T) {
	raw := []byte(`{"name":"fallingnight-tools","interface":{"displayName":"./plugins/dev-mgmt"},"plugins":[{"name":"dev-mgmt","source":{"source":"local","path":"./plugins/dev-mgmt"},"extra":8912345678912345678}]}`)
	out, err := personalCatalog(raw)
	must(t, err)
	for _, want := range []string{`"displayName": "./plugins/dev-mgmt"`, `"path": "./.codex/plugins/dev-mgmt"`, `"extra": 8912345678912345678`} {
		if !bytes.Contains(out, []byte(want)) {
			t.Fatalf("changed catalog metadata or path: %s", out)
		}
	}
	for _, malformed := range []string{`{}`, `null`, `{"name":"fallingnight-tools","plugins":[null]}`, string(raw) + "{}", strings.Replace(string(raw), "local", "url", 1)} {
		if _, err := personalCatalog([]byte(malformed)); err == nil {
			t.Fatal("accepted invalid catalog")
		}
	}
}

func TestNativeArchive(t *testing.T) {
	files := sourceBundle(t)
	files[".env"] = []byte("not for release")
	files[pluginDir+"bin/dev-mgmt.exe"] = []byte("unrelated developer build")
	for _, sys := range []string{"darwin", "linux", "windows"} {
		for _, arch := range []string{"amd64", "arm64"} {
			p := platform{sys, arch}
			exe := []byte(p.name())
			raw, err := p.archive(files, exe)
			must(t, err)
			must(t, p.checkArchive(raw, files, exe))
			again, err := p.archive(files, exe)
			must(t, err)
			if !bytes.Equal(raw, again) {
				t.Fatal("nondeterministic archive")
			}
			reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
			must(t, err)
			name := ".codex/plugins/dev-mgmt/bin/dev-mgmt"
			if sys == "windows" {
				name += ".exe"
			}
			for _, required := range []string{".agents/plugins/marketplace.json", ".codex/plugins/dev-mgmt/plugin.json", ".codex/plugins/dev-mgmt/skills/workspace/SKILL.md", name} {
				r, err := reader.Open(required)
				must(t, err)
				must(t, r.Close())
			}
			manifest, err := reader.Open(catalogPath)
			must(t, err)
			var cat struct {
				Name    string
				Plugins []struct {
					Name   string
					Source struct{ Source, Path string }
				}
			}
			must(t, json.NewDecoder(manifest).Decode(&cat))
			must(t, manifest.Close())
			if cat.Name != "fallingnight-tools" || len(cat.Plugins) != 1 || cat.Plugins[0].Name != "dev-mgmt" ||
				cat.Plugins[0].Source.Source != "local" || cat.Plugins[0].Source.Path != "./.codex/plugins/dev-mgmt" {
				t.Fatal("incorrect personal marketplace template")
			}
			if len(reader.File) != len(bundlePaths)+1 || !bytes.Contains(files[catalogPath], []byte(`"./plugins/dev-mgmt"`)) {
				t.Fatal("wrong archive size or modified repo catalog")
			}
			for _, f := range reader.File {
				if strings.HasPrefix(f.Name, "plugins/") || f.Name == ".env" || strings.HasPrefix(f.Name, "scripts/") || (f.Name != name && f.Mode()&0111 != 0) || f.Name == name && f.Mode()&0111 == 0 {
					t.Fatalf("unexpected entry or mode %s", f.Name)
				}
			}
			if p.checkArchive(raw, files, []byte("different")) == nil || p.verify(exe) == nil {
				t.Fatal("accepted mismatched executable")
			}
		}
	}
}

func TestRejectInvalidArchive(t *testing.T) {
	p := platform{"linux", "amd64"}
	files := sourceBundle(t)
	exe := []byte("test-cli")
	if p.checkArchive([]byte("invalid zip"), files, exe) == nil {
		t.Fatal("accepted invalid archive")
	}
	entries, err := p.personalFiles(files, exe)
	must(t, err)
	for _, test := range []string{"missing", "duplicate", "changed", "mode", "unexpected", "repo catalog"} {
		t.Run(test, func(t *testing.T) {
			var buf bytes.Buffer
			z := zip.NewWriter(&buf)
			for name, data := range entries {
				if name == p.personalBinaryPath() || name == catalogPath && test == "missing" {
					continue
				}
				if name == catalogPath && test == "repo catalog" {
					data = files[name]
				}
				must(t, add(z, name, data, 0644))
			}
			mode := os.FileMode(0755)
			data := exe
			switch test {
			case "duplicate":
				must(t, add(z, catalogPath, files[catalogPath], 0644))
			case "changed":
				data = []byte("test-bad")
			case "mode":
				mode = 0644
			case "unexpected":
				must(t, add(z, "outside.txt", exe, 0644))
			}
			must(t, add(z, p.personalBinaryPath(), data, mode))
			must(t, z.Close())
			if p.checkArchive(buf.Bytes(), files, exe) == nil {
				t.Fatal("accepted bad archive")
			}
		})
	}
}

func TestHostExecutable(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" && runtime.GOOS != "darwin" || runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("not a release target")
	}
	self, err := os.Executable()
	must(t, err)
	data, err := os.ReadFile(self)
	must(t, err)
	p := platform{runtime.GOOS, runtime.GOARCH}
	must(t, p.verify(data))
	if p.arch == "amd64" {
		p.arch = "arm64"
	} else {
		p.arch = "amd64"
	}
	if p.verify(data) == nil {
		t.Fatal("accepted wrong CPU architecture")
	}
}
