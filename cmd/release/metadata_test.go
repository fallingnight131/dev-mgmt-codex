package main

import (
	"encoding/json"
	"encoding/xml"
	"regexp"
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
