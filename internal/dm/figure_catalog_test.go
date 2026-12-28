package dm

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
)

func chartInput(id string, rev int, files ...string) Object {
	return Object{"id": id, "revision": rev, "title": "自动选型流程", "category": "flowchart", "source": "方案评审", "files": files, "reviewed": true}
}
func chartReview(id string, n, rev int, state string) Object {
	return Object{"id": id, "version": n, "revision": rev, "state": state, "confirm": true, "reason": "已逐项核实"}
}
func chartItems(r Object) []any  { return r["items"].([]any) }
func chartEntry(r Object) Object { return r["entry"].(Object)["entry"].(Object) }
func chartFile(r Object) string {
	return r["entry"].(Object)["files"].([]any)[0].(Object)["path"].(string)
}

func TestFigureCatalogLifecycle(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	const file = "draft/蓝色 (草案) #1.svg"
	const code = "draft/流程.mmd"
	write(t, s.file(file), "<svg>原图</svg>")
	write(t, s.file(code), "flowchart TD\n A-->B\n")
	in := chartInput("process", 0, file, code)
	in["aliases"] = []string{"产品选型"}
	in["tags"] = []string{"候选池", "蓝色"}
	in["description"] = "安全 </script><script>bad()</script>"
	in["branch"] = "feat/selection"
	in["created_at"] = "2026-02-03T00:00:00Z"
	in["user_requested"] = true
	r := s.ok("lead", "figure save", in)
	assertField(t, r, "gallery", figureDir+"/index.html")
	assertField(t, r, "version_link", figureDir+"/index.html#process@v001")
	if !strings.Contains(content(t, s.file(figureDir+"/index.html")), base64.StdEncoding.EncodeToString([]byte(content(t, s.file(code))))) {
		t.Fatal("offline source download missing")
	}
	assertField(t, r, "version", float64(1))
	assertField(t, chartEntry(r), "state", "draft")
	assertField(t, chartEntry(r), "user_requested", true)
	for _, name := range []string{meta + "/artifacts/figures.yaml", figureDir + "/README.md", figureDir + "/index.html"} {
		doc := content(t, s.file(name))
		if !strings.Contains(doc, "自动选型流程") || strings.HasSuffix(name, ".html") && (strings.Contains(doc, "<script>bad()") || !strings.Contains(doc, "%23") || strings.Contains(doc, "<!--FIGURE_DATA-->")) {
			t.Fatalf("invalid projection %s", name)
		}
	}
	p := s.file(chartFile(r))
	must(t, os.Remove(s.file(code)))
	if got := content(t, p); got != "<svg>原图</svg>" {
		t.Fatal(got)
	}
	s.fail("lead", "figure show", Object{"id": "process"})
	first := s.ok("lead", "figure review", chartReview("process", 1, 1, "current"))
	assertField(t, chartEntry(first), "state", "current")
	write(t, s.file(file), "<svg>审批</svg>")
	s.refused("lead", "figure save", chartInput("process", 1, file), "revision")
	next := chartInput("process", 2, file)
	next["based_on"] = 1
	r = s.ok("lead", "figure save", next)
	assertField(t, r, "version", float64(2))
	assertField(t, r["entry"].(Object), "current_version", float64(1))
	assertField(t, s.ok("lead", "figure save", next), "duplicate", true)
	copy := s.ok("ops", "figure save", chartInput("alternate", 0, file))
	assertField(t, copy, "duplicate", true)
	if chartFile(copy) != chartFile(r) {
		t.Fatal("duplicate copy")
	}
	if content(t, p) != "<svg>原图</svg>" {
		t.Fatal("old version overwritten")
	}
	selected := s.ok("ops", "figure show", Object{"id": "process"})
	assertField(t, selected, "version", float64(1))
	filt := Object{"category": "flowchart", "session": "lead", "tag": "候选池", "branch": "feat/selection", "query": "产品选型 蓝色", "since": "2026-02-01", "until": "2026-03-01"}
	assertField(t, s.ok("ops", "figure find", filt), "total", float64(1))
	for _, field := range []string{"branch", "query", "task", "category", "tag", "session", "id", "state"} {
		assertField(t, s.ok("ops", "figure find", mapsWith(filt, field, "no-match")), "total", float64(0))
	}
	assertField(t, s.ok("ops", "figure find", mapsWith(filt, "until", "2026-02-03")), "total", float64(0))
	assertField(t, s.ok("ops", "figure find", Object{"shown": true, "session": "ops"}), "total", float64(1))
	assertField(t, s.ok("ops", "figure find", Object{"shown": true, "session": "lead"}), "total", float64(0))
	sr := s.ok("ops", "figure find", Object{"query": "自动选型", "limit": 1})
	if len(chartItems(sr)) != 1 || sr["total"] != float64(3) || chartItems(sr)[0].(Object)["entry"].(Object)["state"] != "current" {
		t.Fatal("ranking")
	}
	s.ok("ops", "figure show", Object{"id": "process", "version": 2})
	for _, query := range []Object{{"shown": true}, {"shown": true, "session": "ops"}} {
		assertField(t, s.ok("ops", "figure find", query), "total", float64(2))
	}
	pair := Object{"left": Object{"id": "process"}, "right": Object{"id": "process", "version": 2}}
	result := s.ok("ops", "figure compare", pair)
	assertField(t, result, "same_files", false)
	assertField(t, result, "same_source", true)
	s.fail("lead", "figure compare", mapsWith(pair, "right", pair["left"]))
	s.fail("lead", "figure compare", mapsWith(pair, "left", Object{}))
	s.fail("lead", "figure compare", mapsWith(pair, "right", Object{}))
	s.ok("lead", "figure review", chartReview("process", 2, 3, "current"))
	current := s.ok("lead", "figure show", Object{"id": "process"})
	assertField(t, current, "version", float64(2))
	assertField(t, s.ok("ops", "figure find", Object{"state": "archived"}), "total", float64(1))
	assertField(t, s.ok("ops", "figure find", Object{"query": "产品选型"}), "total", float64(1))
	assertField(t, s.ok("ops", "figure find", Object{"query": "产品选型", "history": true}), "total", float64(2))
	s.ok("lead", "figure review", chartReview("process", 2, 4, "stale"))
	s.fail("lead", "figure show", Object{"id": "process"})
	s.ok("lead", "figure review", chartReview("process", 1, 5, "current"))
	assertField(t, s.ok("lead", "figure show", Object{"id": "process"}), "version", float64(1))
	s.ok("lead", "figure gallery", nil)
}

func TestFigureEvidenceAndMemory(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	const req = "docs/spec.md"
	const input = "draft/flow.mmd"
	write(t, s.file(req), "initial")
	write(t, s.file(input), "flowchart LR")
	base := Object{"id": "routing", "topic": "选型", "scope": "project", "kind": "experience", "source": "设计稿", "text": "校验规则", "evidence": "需求记录", "files": []string{req}}
	s.ok("lead", "memory put", Object{"state": "active", "fact": base})
	dep := mapsWith(base, "id", "derived")
	dep["topic"] = "间接依据"
	delete(dep, "files")
	dep["references"] = []string{"routing"}
	s.ok("lead", "memory put", Object{"state": "active", "fact": dep})
	for _, key := range []string{"direct", "via", "indirect"} {
		in := chartInput(key, 0, input)
		switch key {
		case "direct":
			in["evidence"] = []string{req}
		case "via":
			in["memory"] = []string{"routing"}
		default:
			in["memory"] = []string{"derived"}
		}
		r := s.ok("lead", "figure save", in)
		assertField(t, chartEntry(r), "origin", "source_only")
		s.ok("lead", "figure review", chartReview(key, 1, 1, "current"))
	}
	write(t, s.file("docs/noise.md"), "unrelated")
	assertField(t, s.ok("lead", "figure maintain", nil), "changed", float64(0))
	write(t, s.file(req), "changed")
	q := s.ok("lead", "figure find", Object{"state": "pending"})
	assertField(t, q, "total", float64(3))
	assertField(t, chartItems(q)[0].(Object), "revision", float64(2))
	s.fail("lead", "figure show", Object{"id": "direct"})
	// One lookup updates that figure alone. Explicit maintenance handles the remainder.
	assertField(t, s.ok("lead", "figure find", nil), "pending_changes", float64(2))
	assertField(t, s.ok("lead", "figure maintain", nil), "changed", float64(2))
	assertField(t, s.ok("lead", "figure find", nil), "pending_changes", float64(0))
	s.refused("lead", "figure review", chartReview("via", 1, 3, "current"), "记忆")
	s.ok("lead", "figure review", chartReview("direct", 1, 3, "current"))
	s.ok("lead", "figure review", mapsWith(chartReview("via", 1, 3, "current"), "memory", []string{}))
	must(t, os.Remove(s.file(req)))
	pin := mapsWith(chartReview("direct", 1, 4, ""), "keep", true)
	pin["references"] = []string{"docs/manual.md"}
	assertField(t, chartEntry(s.ok("lead", "figure review", pin)), "state", "pending")
	s.fail("lead", "figure review", chartReview("direct", 1, 6, "current"))
	s.ok("lead", "figure review", mapsWith(chartReview("direct", 1, 6, "current"), "evidence", []string{}))
	s.fail("lead", "figure save", mapsWith(chartInput("new", 0, input), "evidence", []string{req}))
	s.fail("lead", "figure save", mapsWith(chartInput("new", 0, input), "memory", []string{"unknown"}))
	write(t, s.file(req), "initial")
	fact := mapsWith(base, "id", "mutable")
	fact["topic"] = "变化中的事实"
	s.ok("lead", "memory put", Object{"fact": fact, "state": "active"})
	s.ok("lead", "figure save", mapsWith(chartInput("linked", 0, input), "memory", []string{"mutable"}))
	fact["text"] = "更新判断"
	s.ok("lead", "memory put", Object{"fact": fact, "state": "active", "revision": 1, "reason": "更新"})
	result := chartItems(s.ok("lead", "figure find", Object{"id": "linked"}))[0].(Object)
	assertField(t, result["entry"].(Object), "reason", "记忆已修订")
}
