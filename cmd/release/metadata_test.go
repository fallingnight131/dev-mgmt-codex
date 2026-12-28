package main

import (
	"encoding/json"
	"encoding/xml"
	"regexp"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func sourceBundle(t *testing.T) bundle {
	t.Helper()
	files, err := loadBundle("../..")
	must(t, err)
	return files
}

func TestBundledGuides(t *testing.T) {
	contents := sourceBundle(t)
	paths := regexp.MustCompile(`\]\((references/[a-z]+\.md)\)`)
	const root = skillDir
	links := paths.FindAllSubmatch(contents[root+"SKILL.md"], -1)
	guides := map[string]bool{}
	for _, link := range links {
		guides[string(link[1])] = true
		if _, ok := contents[root+string(link[1])]; !ok {
			t.Fatal("broken skill link")
		}
	}
	count := 0
	samples := regexp.MustCompile("(?s)\x60\x60\x60json\\s+(.*?)\x60\x60\x60")
	for name, b := range contents {
		if !strings.HasPrefix(name, skillDir) || !strings.HasSuffix(name, ".md") {
			continue
		}
		if ref := strings.TrimPrefix(name, skillDir); strings.HasPrefix(ref, "references/") && !guides[ref] {
			t.Errorf("bundled guide %s is missing from SKILL.md", ref)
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

// The skill supplies the dialog to the agent. Validate the bundled example
// against the same two questions a user should see for a research request.
func TestBundledTaskDialog(t *testing.T) {
	guide := string(sourceBundle(t)[skillDir+"references/work.md"])
	_, section, _ := strings.Cut(guide, "## 新建任务\n")
	_, block, _ := strings.Cut(section, "```json\n")
	sample, _, _ := strings.Cut(block, "```")
	var dialog struct {
		Questions []struct {
			Title   string
			Options []string
		}
	}
	must(t, json.Unmarshal([]byte(sample), &dialog))
	q := dialog.Questions
	if len(q) != 2 || q[0].Title == "" || q[1].Title == "" ||
		!slices.Equal(q[0].Options, []string{"调研任务", "开发任务"}) ||
		len(q[1].Options) != 1 || strings.TrimSpace(q[1].Options[0]) == "" {
		t.Fatalf("expected ranked task types and a suggested title, got %+v", q)
	}
}

// The manifest and the skill interface resolve their icons from different roots.
func TestBundledIcons(t *testing.T) {
	files := sourceBundle(t)
	var plugin struct {
		Extensions map[string]struct {
			Interface struct{ ComposerIcon, Logo, BrandColor string }
		}
	}
	var skill struct {
		Interface map[string]string
	}
	const root = skillDir
	must(t, json.Unmarshal(files[pluginDir+"plugin.json"], &plugin))
	must(t, yaml.Unmarshal(files[root+"agents/openai.yaml"], &skill))
	ui := plugin.Extensions["com.openai"].Interface
	if ui.BrandColor == "" || ui.BrandColor != skill.Interface["brand_color"] {
		t.Fatal("plugin and skill must share a brand color")
	}
	for key, ref := range map[string]string{"icon_small": ui.ComposerIcon, "icon_large": ui.Logo} {
		name := root + strings.TrimPrefix(skill.Interface[key], "./")
		if ref != "./"+strings.TrimPrefix(name, pluginDir) || len(files[name]) == 0 {
			t.Fatalf("%s and %q must point to the same bundled icon", key, ref)
		}
		var svg struct {
			XMLName xml.Name `xml:"svg"`
		}
		must(t, xml.Unmarshal(files[name], &svg))
	}
}
