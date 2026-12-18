package dm

import (
	"encoding/json"
	"encoding/xml"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/fallingnight131/dev-mgmt-codex/plugins"
	"go.yaml.in/yaml/v3"
)

// Assemble synthetic sensitive strings only in test data so the source
// itself can pass through the same preview scanner as any other project.
const sampleAssignment = "password="

func TestBundledGuides(t *testing.T) {
	contents, e := readPackage(plugins.Files)
	must(t, e)
	paths := regexp.MustCompile(`\]\((references/[a-z]+\.md)\)`)
	root := "skills/workspace/"
	links := paths.FindAllSubmatch(contents[root+"SKILL.md"], -1)
	guides := map[string]bool{}
	for _, link := range links {
		guides[string(link[1])] = true
		if _, ok := contents[root+string(link[1])]; !ok {
			t.Fatal("broken skill link")
		}
	}
	if len(guides) != 5 {
		t.Fatalf("unexpected guide count %d", len(guides))
	}
	count := 0
	samples := regexp.MustCompile("(?s)\x60\x60\x60json\\s+(.*?)\x60\x60\x60")
	for name, b := range contents {
		if !strings.HasSuffix(name, ".md") {
			continue
		}
		for _, m := range samples.FindAllSubmatch(b, -1) {
			if !json.Valid(m[1]) {
				t.Fatal("malformed example in " + name)
			}
			count++
		}
	}
	if count < 25 {
		t.Fatalf("missing skill examples (%d)", count)
	}
	t.Logf("validated %d examples in %d guides", count, len(guides))
}

// Check the files installed by the CLI, including the two different path
// roots used by the plugin manifest and by the skill interface.
func TestBundledIcons(t *testing.T) {
	files, err := readPackage(plugins.Files)
	must(t, err)
	var plugin struct {
		Extensions map[string]struct {
			Interface struct{ ComposerIcon, Logo, BrandColor string }
		}
	}
	var skill struct {
		Interface map[string]string
	}
	const root = "skills/workspace/"
	must(t, json.Unmarshal(files["plugin.json"], &plugin))
	must(t, yaml.Unmarshal(files[root+"agents/openai.yaml"], &skill))
	ui := plugin.Extensions["com.openai"].Interface
	if ui.BrandColor == "" || ui.BrandColor != skill.Interface["brand_color"] {
		t.Fatal("plugin and skill must share a brand color")
	}
	for key, ref := range map[string]string{"icon_small": ui.ComposerIcon, "icon_large": ui.Logo} {
		name := root + strings.TrimPrefix(skill.Interface[key], "./")
		if ref != "./"+name || len(files[name]) == 0 {
			t.Fatalf("%s and %q must point to the same embedded icon", key, ref)
		}
		var svg struct {
			XMLName xml.Name `xml:"svg"`
		}
		must(t, xml.Unmarshal(files[name], &svg))
	}
}

func TestProjectPreview(t *testing.T) {
	s := lab(t)
	setupRepos(s, "plugin")
	s.create("10", "plugin")
	tree := s.tree("10", "plugin")
	for _, name := range []string{"go.mod", "go.sum", "main.go", "README.md", "INSTALL.md", "internal/dm", "cmd", "scripts", ".agents/plugins", "plugins/dev-mgmt/skills", "plugins/dev-mgmt/plugin.json", "plugins/assets.go"} {
		root := filepath.Join("..", "..", name)
		must(t, filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e != nil || d.IsDir() {
				return e
			}
			if d.Type()&fs.ModeSymlink != 0 || !slices.Contains([]string{".go", ".sum", ".md", ".json", ".yaml", ".ps1", ".sh", ".mod", ".svg"}, filepath.Ext(p)) {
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
		"README.md", "plugins/dev-mgmt/plugin.json", "internal/dm/preview.go",
		"plugins/dev-mgmt/skills/workspace/references/setup.md",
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
	if exists(s.preview("plugin", "plugins/dev-mgmt/bin/dev-mgmt.exe")) {
		t.Fatal("unexpected binary")
	}
	if _, e := os.Stat(s.preview("plugin", "scripts/install.sh")); e != nil {
		t.Fatal(e)
	}
}
