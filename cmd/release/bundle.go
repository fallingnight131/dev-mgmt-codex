package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/fallingnight131/dev-mgmt-codex/internal/dm"
)

const (
	marketName  = "fallingnight-tools"
	catalogPath = ".agents/plugins/marketplace.json"
	pluginDir   = "plugins/dev-mgmt/"
	skillDir    = pluginDir + "skills/workspace/"
)

// The ZIP root is a Codex marketplace. Never copy the working directory,
// developer binaries, credentials or unrelated files into a public release.
var bundlePaths = []string{
	catalogPath,
	pluginDir + "plugin.json",
	skillDir + "SKILL.md",
	skillDir + "agents/openai.yaml",
	skillDir + "assets/icon.svg",
	skillDir + "assets/logo.svg",
	skillDir + "references/acceptance.md",
	skillDir + "references/delivery.md",
	skillDir + "references/operations.md",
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
	var catalog struct {
		Name    string
		Plugins []struct {
			Name   string
			Source struct{ Source, Path string }
		}
	}
	if err := json.Unmarshal(files[catalogPath], &catalog); err != nil {
		return nil, err
	}
	if catalog.Name != marketName || len(catalog.Plugins) != 1 || catalog.Plugins[0].Name != manifest.Name ||
		catalog.Plugins[0].Source.Source != "local" || catalog.Plugins[0].Source.Path != "./plugins/dev-mgmt" {
		return nil, fmt.Errorf("invalid local marketplace in %s", catalogPath)
	}
	return files, nil
}

func (p platform) binaryPath() string { return pluginDir + "bin/" + p.binary() }

func (p platform) archive(files bundle, exe []byte) ([]byte, error) {
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	for _, name := range bundlePaths {
		if err := add(z, name, files[name], 0644); err != nil {
			return nil, err
		}
	}
	if err := add(z, p.binaryPath(), exe, 0755); err != nil {
		return nil, err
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
	want := make(bundle, len(bundlePaths)+1)
	for _, name := range bundlePaths {
		want[name] = files[name]
	}
	want[p.binaryPath()] = exe
	for _, entry := range z.File {
		data := want[entry.Name]
		mode := fs.FileMode(0644)
		if entry.Name == p.binaryPath() {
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
