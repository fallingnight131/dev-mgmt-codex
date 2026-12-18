package dm

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func (s sandbox) answered(in Object, answers Object) Object {
	s.t.Helper()
	plan := s.ok("lead", "init plan", in)
	req := maps.Clone(in)
	req["plan"], req["answers"], req["confirm"] = plan["plan"], answers, true
	return req
}

func TestInitModeChoice(t *testing.T) {
	for _, mode := range initModes {
		t.Run(mode, func(t *testing.T) {
			s := lab(t)
			switch mode {
			case organizeMode:
				write(t, s.file("个人笔记.md"), "notes")
			case inPlaceMode:
				write(t, s.file(".workspace/settings"), "custom")
			}
			p := s.ok("lead", "init plan", nil)
			q := p["mode_question"].(Object)
			if p["plan"] != "" || p["mode"] != "" || q["recommended"] != mode || len(q["options"].([]any)) != 3 {
				t.Fatal(p)
			}
			for _, in := range []Object{{"confirm": true}, {"confirm": true, "mode": "unknown"}, {"confirm": true, "mode": mode}} {
				s.fail("lead", "init apply", in)
			}
			s.fail("lead", "init plan", Object{"confirm": true})
			s.fail("lead", "init plan", Object{"mode": "in_place", "moves": []move{{"a", "docs/b"}}})
			s.fail("lead", "init plan", Object{"mode": "fresh", "moves": []move{{"a", "docs/b"}}})
			if exists(s.file(meta)) {
				t.Fatal("unanswered request modified workspace")
			}
			in := s.answered(Object{"mode": mode}, nil)
			s.fail("lead", "init apply", mapsWith(in, "mode", "other"))
			j := s.ok("lead", "init apply", in)
			if j["mode"] != mode || j["state"] != "configured" {
				t.Fatal(j)
			}
			for _, name := range []string{"repos", "references", "docs", "AGENTS.md", "artifacts"} {
				if exists(s.file(name)) != (mode != inPlaceMode) {
					t.Fatal("unexpected structure", name)
				}
			}
			if mode == inPlaceMode && content(t, s.file(".workspace/settings")) != "custom" {
				t.Fatal("existing setup changed")
			}
			if !exists(s.file("worktrees/tasks")) || !exists(s.file(meta+"/"+conventionsFile)) {
				t.Fatal("missing management files")
			}
			s.fail("lead", "init apply", in)
			s.fail("lead", "init plan", Object{"mode": "other"})
			repeat := s.answered(Object{}, nil)
			s.fail("other", "init apply", repeat)
			if s.ok("lead", "init apply", repeat)["mode"] != mode {
				t.Fatal("mode changed on repeat")
			}
		})
	}
}

func mapsWith(in Object, key string, value any) Object {
	copy := maps.Clone(in)
	copy[key] = value
	return copy
}

func TestInitConventionsAndConflicts(t *testing.T) {
	s := lab(t)
	files := map[string]string{
		"AGENTS.md":          "team defaults - do not rewrite\r\n",
		"AGENTS.override.md": "project override\n",
		"docs/README.md":     "custom index",
		"docs/团队手册.md":       "follow the team handbook",
		"tools/AGENTS.md":    "module instructions",
		"CONTRIBUTING.md":    "contributor guide",
	}
	for path, body := range files {
		write(t, s.file(path), body)
	}
	for _, name := range []string{"worktrees/preview/app", "artifacts", "node_modules", "vendor", ".workspace"} {
		write(t, s.file(name+"/AGENTS.md"), "not a rule")
	}
	extra := []string{"docs/团队手册.md"}
	question := initQuestion{ID: "tests", Subject: "测试流程", Options: []string{"项目测试", "完整测试"}, Sources: extra}
	in := Object{"mode": inPlaceMode, "rules": extra, "conflicts": []initQuestion{question}}
	p := s.ok("lead", "init plan", in)
	if sources := p["sources"].(Object); len(sources) != len(files) || sources["AGENTS.override.md"] != digest([]byte(files["AGENTS.override.md"])) {
		t.Fatal(sources)
	}
	good := s.answered(in, Object{"tests": "完整测试"})
	for _, answers := range []Object{nil, {"tests": ""}, {"tests": "stale"}, {"tests": "完整测试", "unknown": "yes"}} {
		s.fail("lead", "init apply", mapsWith(good, "answers", answers))
	}
	s.fail("lead", "init apply", mapsWith(good, "conflicts", nil))
	write(t, s.file("AGENTS.md"), "changed")
	s.fail("lead", "init apply", good)
	if exists(s.file(meta)) {
		t.Fatal("stale or incomplete choice had side effects")
	}
	write(t, s.file("AGENTS.md"), files["AGENTS.md"])
	s.ok("lead", "init apply", good)
	for name, body := range files {
		if content(t, s.file(name)) != body {
			t.Fatal("overwrote guidance", name)
		}
	}
	w := s.workspace("lead")
	c, e := w.conventions()
	must(t, e)
	if c.Decisions["tests"].Value != "完整测试" || strings.Contains(content(t, s.file(meta+"/"+conventionsFile)), "follow the team") {
		t.Fatal("missing selection or copied team text")
	}
	write(t, s.file(extra[0]), "amended handbook")
	write(t, s.file("app/AGENTS.md"), "new")
	must(t, os.Remove(s.file("CONTRIBUTING.md")))
	state := s.ok("lead", "status", nil)["conventions"].(Object)
	if len(state["changed"].([]any)) != 3 || state["pending"].([]any)[0] != "tests" || len(state["decisions"].(Object)) != 0 {
		t.Fatal(state)
	}
	fresh := s.answered(Object{}, Object{"tests": "项目测试"})
	s.fail("lead", "init apply", mapsWith(fresh, "answers", nil))
	s.ok("lead", "init apply", fresh)
	c, e = w.conventions()
	must(t, e)
	if c.Decisions["tests"].Value != "项目测试" {
		t.Fatal("new decision not saved")
	}
	must(t, os.Remove(s.file(extra[0])))
	s.fail("lead", "init plan", nil)
	question.Sources = []string{"AGENTS.md"}
	s.ok("lead", "init apply", s.answered(Object{"conflicts": []initQuestion{question}}, Object{"tests": "完整测试"}))
}

func TestInitReviewBranches(t *testing.T) {
	s := lab(t)
	p := s.repo("api", "main")
	gitTest(t, p, "switch", "-qc", "feat/ongoing")
	write(t, filepath.Join(p, "service.md"), "ongoing")
	gitTest(t, p, "add", "service.md")
	gitTest(t, p, "commit", "-qm", "ongoing")
	cfg := Object{"mode": inPlaceMode, "catalog": Object{"repositories": Object{"api": Object{"path": "repos/api"}}}}
	req := s.answered(cfg, Object{"branch:api": "defer"})
	s.fail("lead", "init apply", mapsWith(req, "answers", nil))
	gitTest(t, p, "commit", "--allow-empty", "-qm", "new revision")
	s.fail("lead", "init apply", req)
	if exists(s.file(meta)) {
		t.Fatal("stale plan wrote management files")
	}
	j := s.ok("lead", "init apply", s.answered(cfg, Object{"branch:api": "defer"}))
	if j["state"] != "pending_takeover" || j["handoffs"].(Object)["api"] != "defer" || gitTest(t, p, "branch", "--show-current") != "feat/ongoing" {
		t.Fatal(j)
	}
	write(t, filepath.Join(p, "main.txt"), "user work")
	s.fail("lead", "init apply", s.answered(Object{}, Object{"branch:api": "switch_primary"}))
	if content(t, filepath.Join(p, "main.txt")) != "user work" {
		t.Fatal("dirty work lost")
	}
	write(t, filepath.Join(p, "main.txt"), "base\n")
	gitTest(t, p, "switch", "--detach")
	s.fail("lead", "init apply", s.answered(Object{}, Object{"branch:api": "switch_primary"}))
	gitTest(t, p, "switch", "feat/ongoing")
	j = s.ok("lead", "init apply", s.answered(Object{}, Object{"branch:api": "switch_primary"}))
	if j["state"] != "configured" || gitTest(t, p, "branch", "--show-current") != "main" || gitTest(t, p, "show", "feat/ongoing:service.md") != "ongoing" {
		t.Fatal(j)
	}
}

func TestInitSettingsAndOriginalCheckout(t *testing.T) {
	s := lab(t)
	root := s.repo("app", "main")
	gitTest(t, root, "branch", "develop")
	main := "repos/app/AGENTS.md"
	write(t, s.file(main), "merge, english")
	gitTest(t, root, "add", "AGENTS.md")
	gitTest(t, root, "commit", "-qm", "rules")
	in := Object{"mode": inPlaceMode, "catalog": Object{"repositories": Object{"app": Object{"path": "repos/app", "overrides": Object{
		"git":    Object{"sync_strategy": "merge"},
		"commit": Object{"language": "en", "require_body": false, "format": "custom"},
	}}}}, "conflicts": []initQuestion{
		{ID: "sync", Subject: "同步", Sources: []string{main}, Repo: "app", Setting: "git.sync_strategy", Options: []string{"merge", "rebase"}},
		{ID: "base", Subject: "开发基线", Repo: "app", Setting: "base", Options: []string{"main", "develop"}},
		{ID: "target", Subject: "交付目标", Repo: "app", Setting: "delivery.target_branch", Options: []string{"main", "develop"}},
	}}
	answers := Object{"sync": "merge", "base": "develop", "target": "develop", "setting:app:commit.language": "en", "setting:app:commit.require_body": "false", "setting:app:commit.format": "conventional"}
	req := s.answered(in, answers)
	s.fail("lead", "init apply", mapsWith(req, "answers", Object{"sync": "merge"}))
	s.ok("lead", "init apply", req)
	w := s.workspace("lead")
	r, _, e := w.repo("app")
	must(t, e)
	if r.Base != "develop" || r.Delivery.Target != "develop" || r.Overrides["git"]["sync_strategy"] != "merge" || r.Overrides["commit"]["require_body"] != false || r.Overrides["commit"]["language"] != "en" || r.Overrides["commit"]["format"] != "conventional" {
		t.Fatal(r)
	}
	next := Object{"conflicts": []initQuestion{{ID: "updated", Repo: "app", Subject: "新同步约定", Setting: "git.sync_strategy", Options: []string{"merge", "rebase"}}}}
	s.ok("lead", "init apply", s.answered(next, Object{"updated": "rebase"}))
	c, e := w.conventions()
	must(t, e)
	if _, ok := c.Decisions["sync"]; ok || c.Decisions["updated"].Value != "rebase" {
		t.Fatal(c)
	}
	if gitTest(t, root, "status", "--porcelain") != "" || gitTest(t, root, "branch", "--show-current") != "main" {
		t.Fatal("original checkout changed")
	}
	if !slices.Contains(c.Decisions["updated"].Question.Options, "rebase") {
		t.Fatal(c)
	}
}
