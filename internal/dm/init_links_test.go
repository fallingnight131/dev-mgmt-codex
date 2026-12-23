package dm

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestLayoutCallerContexts(t *testing.T) {
	s := lab(t)
	write(t, s.file("legacy/资料.txt"), "text")
	write(t, s.file("legacy/附 件.txt"), "attachment")
	write(t, s.file("docs/quick.md"), "[note](../legacy/资料.txt#section)\n[again](../legacy/资料.txt)\n")
	write(t, s.file("scripts/old.ps1"), "& '.\\legacy\\资料.txt'\n")
	write(t, s.file("docs/spaces.txt"), "'../legacy/附 件.txt'\n")
	write(t, s.file("docs/example.md"), "legacy/资料.txt\n")
	write(t, s.file("sample.md"), "legacy/资料.txt legacy/\n")
	write(t, s.file("absolute.ini"), "path = '"+s.file("legacy/资料.txt")+"'\n")
	write(t, s.file("legacy/guide.md"), "[file](./资料.txt)")
	w := s.workspace("lead")
	moving := []move{{"legacy", "docs/topic/a"}}
	in := Object{"mode": "organize", "moves": moving}
	p := s.ok("lead", "init plan", in)["layout_plan"].(Object)
	ideas := p["suggested_path_updates"].([]any)
	got := map[string]Object{}
	for _, v := range ideas {
		h := v.(Object)
		got[h["file"].(string)+"/"+h["from"].(string)] = h
	}
	if len(ideas) != 7 || got["docs/quick.md/../legacy/资料.txt"]["count"] != float64(2) || got["docs/spaces.txt/../legacy/附 件.txt"]["to"] != "topic/a/附 件.txt" ||
		got["absolute.ini/"+s.file("legacy/资料.txt")]["to"] != s.file("docs/topic/a/资料.txt") || got["scripts/old.ps1/.\\legacy\\资料.txt"]["workspace_relative"] != true ||
		got["sample.md/legacy/"]["to"] != "docs/topic/a/" {
		t.Fatal(ideas)
	}
	for _, token := range []string{"", "../outside.md", "$ROOT/legacy/资料.txt", s.file("../outside.md"), "unrelated", "./docs"} {
		if result, ok := w.suggestLink("README.md", token, moving); ok {
			t.Fatal(result)
		}
	}
	in["keep_links"] = []linkException{{"docs/example.md", "legacy/资料.txt", "old published example"}, {"sample.md", "legacy/", "plain text"}, {"sample.md", "legacy/资料.txt", "release notes"}}
	left := s.ok("lead", "init plan", in)["layout_plan"].(Object)["suggested_path_updates"]
	in["path_updates"] = left
	s.refused("lead", "init apply", s.answered(in, Object{"paths:update": "update", "paths:keep": "replan"}), "补齐")
	s.fail("lead", "init plan", mapsWith(in, "keep_links", []linkException{{"bad.md", "extra", "unrelated"}}))
	s.ok("lead", "init apply", s.answered(in, Object{"paths:update": "update", "paths:keep": "keep"}))
	if content(t, s.file("scripts/old.ps1")) != "& '.\\docs\\topic\\a\\资料.txt'\n" ||
		content(t, s.file("docs/quick.md")) != "[note](topic/a/资料.txt#section)\n[again](topic/a/资料.txt)\n" ||
		content(t, s.file("docs/example.md")) != "legacy/资料.txt\n" ||
		content(t, s.file("docs/topic/a/guide.md")) != "[file](./资料.txt)" {
		t.Fatal("incorrect references")
	}
}

func TestLayoutBoundedScan(t *testing.T) {
	s := lab(t)
	outside := t.TempDir()
	linkDir(t, outside, s.file("link"))
	write(t, s.file("hidden/.env.local"), "do not disclose")
	write(t, s.file("hidden/Secrets/something"), "private")
	write(t, s.file("collection/.env.template"), "example")
	write(t, s.file("collection/.ssh/config"), "example")
	write(t, s.file("binary.md"), "\x00")
	write(t, s.file("huge.txt"), strings.Repeat("z", 512<<10+1))
	write(t, s.file("long.txt"), strings.Repeat("word ", 4097))
	write(t, s.file("files/one.txt"), "file")
	write(t, s.file("nested/Secrets/test"), "never traverse")
	write(t, s.file("native/start.sh"), "echo hello")
	write(t, s.file("scratch/old.log"), "private log")
	var tokens []string
	for i := range 260 {
		name := fmt.Sprintf("many/doc-%03d.md", i)
		write(t, s.file(name), "record")
		tokens = append(tokens, name)
	}
	p := s.ok("lead", "init plan", Object{"mode": "organize", "moves": []move{{"files", "docs/old"}}})
	if layoutEntry(t, p, "many")["truncated"] != true || layoutEntry(t, p, "link")["kind"] != "manual" || layoutEntry(t, p, "native")["kind"] != "runtime" ||
		len(p["layout_plan"].(Object)["manual_review"].([]any)) < 2 {
		t.Fatal("expected bounded inspection and skipped items")
	}
	write(t, s.file("all.md"), strings.Join(tokens, " "))
	p = s.ok("lead", "init plan", Object{"mode": "organize", "moves": []move{{"many", "docs/many"}}})
	if n := len(p["layout_plan"].(Object)["suggested_path_updates"].([]any)); n != 256 {
		t.Fatal(n)
	}
	for _, source := range []string{"native", "nested", "scratch"} {
		s.fail("lead", "init plan", Object{"mode": "organize", "moves": []move{{source, "artifacts/ordinary"}}})
	}
	w := s.workspace("lead")
	for _, m := range []move{{"../outside", "docs/bad"}, {"absent", "../bad"}, {"absent", "docs/missing"}} {
		_, err := w.inspectMove(m, nil)
		wantError(t, err, "")
	}
	test := layoutItem{Path: "missing"}
	w.classify(&test, true, &[]string{})
	if test.Suggested != "" {
		t.Fatal("missing candidate")
	}
	for _, path := range []string{"link", "../bad", "absent"} {
		_, err := w.retentionStamp(path, "reason", nil)
		wantError(t, err, "")
	}
	must(t, os.MkdirAll(s.file("worktrees/integration/demo"), 0700))
	for _, v := range s.ok("lead", "init plan", nil)["layout_review"].([]any) {
		if v.(Object)["path"] == "worktrees/integration" {
			t.Fatal("plugin worktree marked as legacy")
		}
	}
}
