package dm

import (
	"io/fs"
	"path/filepath"
	"slices"
	"testing"
)

// Assemble synthetic sensitive strings only in test data so the source
// itself can pass through the same preview scanner as any other project.
const sampleAssignment = "password="

func TestProjectPreview(t *testing.T) {
	s := lab(t)
	setupRepos(s, "plugin")
	useLegacySelection(s)
	s.create("10", "plugin")
	tree := s.tree("10", "plugin")
	for _, name := range []string{"go.mod", "go.sum", "main.go", "README.md", "INSTALL.md", "internal/dm", "cmd", ".agents/plugins", "plugins/dev-mgmt/skills", "plugins/dev-mgmt/plugin.json"} {
		root := filepath.Join("..", "..", name)
		must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e != nil || d.IsDir() {
				return e
			}
			if d.Type()&fs.ModeSymlink != 0 || !slices.Contains([]string{".go", ".sum", ".md", ".json", ".yaml", ".mod", ".svg", ".html"}, filepath.Ext(p)) {
				return nil
			}
			rel, e := filepath.Rel(filepath.Join("..", ".."), p)
			if e != nil {
				return e
			}
			return copyNew(p, filepath.Join(tree, rel))
		}))
	}
	before := gitTest(t, tree, "write-tree")
	s.refresh()
	if gitTest(t, tree, "write-tree") != before {
		t.Fatal("index modified")
	}
	for _, name := range []string{
		"README.md", "INSTALL.md", ".agents/plugins/marketplace.json",
		"plugins/dev-mgmt/plugin.json", "internal/dm/preview.go",
		"plugins/dev-mgmt/skills/workspace/references/setup.md",
		"plugins/dev-mgmt/skills/workspace/references/rotation.md",
		"plugins/dev-mgmt/skills/workspace/assets/icon.svg",
		"plugins/dev-mgmt/skills/workspace/assets/logo.svg",
	} {
		a, e := sumFile(filepath.Join(tree, name))
		must(t, e)
		b, e := sumFile(s.preview("plugin", name))
		must(t, e)
		if a != b {
			t.Fatalf("preview differs for %s", name)
		}
	}
	if exists(s.preview("plugin", "plugins/dev-mgmt/bin")) {
		t.Fatal("unexpected binary directory")
	}
}
