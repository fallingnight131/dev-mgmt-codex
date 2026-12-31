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
	marketName  = "dev-mgmt-codex"
	catalogPath = ".agents/plugins/marketplace.json"
	pluginDir   = "plugins/dev-mgmt/"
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
	skillDir + "references/builds.md",
	skillDir + "references/cache.md",
	skillDir + "references/figures.md",
	skillDir + "references/delivery.md",
	skillDir + "references/execution.md",
	skillDir + "references/experiments.md",
	skillDir + "references/operations.md",
	skillDir + "references/rotation.md",
	skillDir + "references/setup.md",
	skillDir + "references/tasks.md",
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
	var manifest struct {
		Schema        string `json:"$schema"`
		Name, Version string
	}
	if err := json.Unmarshal(files[pluginDir+"plugin.json"], &manifest); err != nil {
		return nil, err
	}
	// Without the schema Codex can install a local plugin as version "local".
	if manifest.Schema != "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json" {
		return nil, fmt.Errorf("unrecognized plugin manifest schema")
	}
	if manifest.Version != dm.Version || manifest.Name != "dev-mgmt" {
		return nil, fmt.Errorf("plugin manifest must match dev-mgmt %s", dm.Version)
	}
	if err := validateCatalog(files[catalogPath]); err != nil {
		return nil, err
	}
	return files, nil
}

// The release is a self-contained marketplace. Its catalog is relative to
// the archive root, never to the user's home or the Codex install cache.
func validateCatalog(raw []byte) error {
	var catalog struct {
		Name      string
		Interface struct{ DisplayName string }
		Plugins   []struct {
			Name   string
			Source struct{ Source, Path string }
		}
	}
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return fmt.Errorf("invalid JSON in %s: %w", catalogPath, err)
	}
	if catalog.Name != marketName || catalog.Interface.DisplayName == "" || len(catalog.Plugins) != 1 {
		return fmt.Errorf("invalid marketplace in %s", catalogPath)
	}
	plugin := catalog.Plugins[0]
	if plugin.Name != "dev-mgmt" || plugin.Source.Source != "local" || plugin.Source.Path != "./"+strings.TrimSuffix(pluginDir, "/") {
		return fmt.Errorf("invalid local plugin in %s", catalogPath)
	}
	return nil
}

func (p platform) binaryPath() string { return pluginDir + "bin/" + p.binary() }

func (p platform) archiveFiles(files bundle, exe []byte) (bundle, error) {
	if err := validateCatalog(files[catalogPath]); err != nil {
		return nil, err
	}
	out := make(bundle, len(bundlePaths)+1)
	for _, name := range bundlePaths {
		out[name] = files[name]
	}
	out[p.binaryPath()] = exe
	return out, nil
}

func (p platform) archive(files bundle, exe []byte) ([]byte, error) {
	entries, err := p.archiveFiles(files, exe)
	if err != nil {
		return nil, err
	}
	var buffer bytes.Buffer
	z := zip.NewWriter(&buffer)
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		mode := os.FileMode(0644)
		if name == p.binaryPath() {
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
	want, err := p.archiveFiles(files, exe)
	if err != nil {
		return err
	}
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
