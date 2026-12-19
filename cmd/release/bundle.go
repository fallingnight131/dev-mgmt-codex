package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/fallingnight131/dev-mgmt-codex/internal/dm"
)

const (
	marketName  = "fallingnight-tools"
	catalogPath = ".agents/plugins/marketplace.json"
	pluginDir   = "plugins/dev-mgmt/"
	personalDir = ".codex/" + pluginDir
	skillDir    = pluginDir + "skills/workspace/"
)

// Only ship the listed repository inputs. Never copy the working directory,
// developer binaries, credentials or unrelated files into a public release.
var bundlePaths = []string{
	catalogPath,
	pluginDir + "plugin.json",
	skillDir + "SKILL.md",
	skillDir + "agents/openai.yaml",
	skillDir + "assets/icon.svg",
	skillDir + "assets/logo.svg",
	skillDir + "references/acceptance.md",
	skillDir + "references/figures.md",
	skillDir + "references/delivery.md",
	skillDir + "references/operations.md",
	skillDir + "references/rotation.md",
	skillDir + "references/setup.md",
	skillDir + "references/work.md",
	"INSTALL.md",
	"README.md",
	"THIRD_PARTY_NOTICES.txt",
}

type bundle map[string][]byte

func loadBundle(dir string) (bundle, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := make(bundle, len(bundlePaths))
	for _, name := range bundlePaths {
		info, err := fs.Lstat(root.FS(), name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return nil, fmt.Errorf("expected a nonempty regular file: %s", name)
		}
		files[name], err = root.ReadFile(name)
		if err != nil {
			return nil, err
		}
	}
	var manifest struct{ Name, Version string }
	if err := json.Unmarshal(files[pluginDir+"plugin.json"], &manifest); err != nil {
		return nil, err
	}
	if manifest.Version != dm.Version || manifest.Name != "dev-mgmt" {
		return nil, fmt.Errorf("plugin manifest must match dev-mgmt %s", dm.Version)
	}
	if _, err := personalCatalog(files[catalogPath]); err != nil {
		return nil, err
	}
	return files, nil
}

// Rewrite only the repository entry's path. Keep the publisher, policies,
// display metadata and any future catalog fields intact.
func personalCatalog(raw []byte) ([]byte, error) {
	var catalog map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if !json.Valid(raw) || decoder.Decode(&catalog) != nil {
		return nil, fmt.Errorf("invalid JSON in %s", catalogPath)
	}
	entries, _ := catalog["plugins"].([]any)
	if catalog["name"] != marketName || len(entries) != 1 {
		return nil, fmt.Errorf("invalid marketplace in %s", catalogPath)
	}
	plugin, _ := entries[0].(map[string]any)
	source, _ := plugin["source"].(map[string]any)
	if plugin["name"] != "dev-mgmt" || source["source"] != "local" || source["path"] != "./plugins/dev-mgmt" {
		return nil, fmt.Errorf("invalid local plugin in %s", catalogPath)
	}
	source["path"] = "./" + strings.TrimSuffix(personalDir, "/")
	b, err := json.MarshalIndent(catalog, "", "  ")
	return append(b, '\n'), err
}

func (p platform) binaryPath() string { return pluginDir + "bin/" + p.binary() }

// The checkout retains its repo marketplace. The ZIP mirrors the personal
// layout, with a template catalog for agents to merge into the user's catalog.
func (p platform) personalFiles(files bundle, exe []byte) (bundle, error) {
	out := make(bundle, len(bundlePaths)+1)
	for _, name := range bundlePaths {
		data := files[name]
		switch name {
		case catalogPath:
			var err error
			data, err = personalCatalog(data)
			if err != nil {
				return nil, err
			}
		case "README.md":
			for _, prefix := range []string{`src="`, "]("} {
				data = bytes.ReplaceAll(data, []byte(prefix+pluginDir), []byte(prefix+personalDir))
			}
		}
		if sub, ok := strings.CutPrefix(name, pluginDir); ok {
			name = personalDir + sub
		}
		out[name] = data
	}
	out[p.personalBinaryPath()] = exe
	return out, nil
}

func (p platform) personalBinaryPath() string { return personalDir + "bin/" + p.binary() }

func (p platform) archive(files bundle, exe []byte) ([]byte, error) {
	entries, err := p.personalFiles(files, exe)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		mode := os.FileMode(0644)
		if name == p.personalBinaryPath() {
			mode = 0755
		}
		if err := add(z, name, entries[name], mode); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// Check the actual archive, including the hidden catalog, installed relative
// paths, byte contents, and Unix execute permissions. Reject duplicate names.
func (p platform) checkArchive(blob []byte, files bundle, exe []byte) error {
	z, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		return err
	}
	want, err := p.personalFiles(files, exe)
	if err != nil {
		return err
	}
	for _, entry := range z.File {
		data := want[entry.Name]
		mode := fs.FileMode(0644)
		if entry.Name == p.personalBinaryPath() {
			mode = 0755
		}
		if len(data) == 0 || entry.Mode() != mode || entry.UncompressedSize64 != uint64(len(data)) {
			return fmt.Errorf("unexpected or invalid archive entry %q", entry.Name)
		}
		r, err := entry.Open()
		if err != nil {
			return err
		}
		got, err := io.ReadAll(r)
		r.Close()
		if err != nil || !bytes.Equal(got, data) {
			return fmt.Errorf("archive verification failed for %q", entry.Name)
		}
		delete(want, entry.Name)
	}
	for missing := range want {
		return fmt.Errorf("missing archive entry %q", missing)
	}
	return nil
}
