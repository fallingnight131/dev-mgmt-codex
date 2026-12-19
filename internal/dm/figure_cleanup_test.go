package dm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFigureRetentionAndReferencedFiles(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	const file = "draft.svg"
	w := s.workspace("lead")
	if p := w.Config.Figures; !p.Capture || p.DraftDays != 30 || p.IdleDays != 90 || p.Recent != 5 {
		t.Fatalf("defaults %+v", p)
	}
	s.fail("ops", "figure cleanup", nil)
	s.ok("lead", "figure cleanup", nil)
	now := time.Now()
	for n := 1; n <= 8; n++ {
		write(t, s.file(file), fmt.Sprintf("sample%d", n))
		data := chartInput("history", n-1, file)
		if n == 3 {
			data["user_requested"] = true
		}
		s.ok("lead", "figure save", data)
	}
	a, e := w.figures()
	must(t, e)
	f := a.Figures["history"]
	for i, v := range f.Versions {
		v.At = now.AddDate(0, 0, -95).Format(time.RFC3339Nano)
		switch i + 1 {
		case 1:
			v.At = now.AddDate(0, 0, -35).Format(time.RFC3339Nano)
			v.Exploratory = true
		case 5:
			v.At = now.AddDate(0, 0, -35).Format(time.RFC3339Nano)
		case 6:
			v.LastSeen = now.Format(time.RFC3339Nano)
		case 7:
			v.References = []string{"docs/spec.md"}
		}
	}
	must(t, w.save(artifactFile, a))
	_, e = maintainFigures(rejectRecord(t, w, artifactFile, 1), empty{})
	wantError(t, e, errInterrupted.Error())
	assertField(t, s.ok("lead", "figure maintain", nil), "changed", float64(4))
	if !exists(s.file(f.dir(1))) {
		t.Fatal("archive moved files")
	}
	assertField(t, s.ok("lead", "figure find", Object{"state": "draft"}), "total", float64(4))
	skipped := s.ok("lead", "figure cleanup", Object{"tasks": []string{"other"}})
	if len(skipped["protected"].(Object)) != 0 {
		t.Fatal("wrong task")
	}
	p := s.ok("lead", "figure cleanup", nil)
	assertField(t, p, "bytes", float64(14))
	for name, reason := range map[string]string{"history@v003": "长期保留", "history@v004": "近期版本", "history@v005": "未归档"} {
		assertField(t, p["protected"].(Object), name, reason)
	}
	write(t, s.file("docs/spec.md"), "流程 [引用](../artifacts/figures/"+f.Title+"-history/v002/draft.svg)")
	s.refused("lead", "figure cleanup", Object{"plan": p["plan"], "confirm": true}, "已变化")
	p = s.ok("lead", "figure cleanup", nil)
	assertField(t, p, "bytes", float64(7))
	if !strings.Contains(p["protected"].(Object)[f.ref(2)].(string), "docs/spec.md") {
		t.Fatal("reference not protected")
	}
	args := Object{"ids": []string{f.ref(1)}}
	p = s.ok("lead", "figure cleanup", args)
	args["plan"], args["confirm"] = p["plan"], true
	s.fail("lead", "figure cleanup", mapsWith(args, "confirm", false))
	unexpected := s.file(f.dir(1) + "/unrelated")
	write(t, unexpected, "mine")
	s.fail("lead", "figure cleanup", args)
	if content(t, unexpected) != "mine" {
		t.Fatal("unexpected file removed")
	}
	must(t, os.Remove(unexpected))
	injected := rejectRecord(t, w, artifactFile, 1)
	_, e = cleanupFigures(injected, cleanupArgs{IDs: []string{f.ref(1)}, Confirm: true, Plan: p["plan"].(string)})
	wantError(t, e, errInterrupted.Error())
	x, e := w.asset(f.fileID(1))
	must(t, e)
	src, dst, _, e := w.cleanupLocation(x)
	must(t, e)
	must(t, os.Rename(src, dst))
	rc := s.ok("lead", "figure cleanup", args)
	if exists(src) || exists(dst) || len(rc["cleanup"].(Object)["removed"].([]any)) != 1 {
		t.Fatal("cleanup interrupted")
	}
	s.fail("lead", "figure cleanup", args)
	s.refused("lead", "figure show", Object{"id": f.ID, "version": 1}, "removed")
	if content(t, s.file(file)) != "sample8" || !exists(s.file(f.dir(2))) {
		t.Fatal("cleaned outside scope")
	}
	s.ok("lead", "figure cleanup", nil)
	q := s.ok("lead", "figure find", Object{"id": f.ID, "version": 1})
	assertField(t, chartItems(q)[0].(Object), "availability", "removed")
	msg := supplement("cleanup", "![x](draft.svg)")
	s.ok("lead", "figure collect", msg)
}

func TestFigureLinksAndProjectionSafety(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	src := "docs/research/x/assets/figure.svg"
	write(t, s.file(src), "original")
	r := s.ok("lead", "figure save", mapsWith(chartInput("link", 0, src), "link", true))
	if chartFile(r) != src || exists(s.file(figureDir+"/自动选型流程-link")) {
		t.Fatal("linked content copied")
	}
	s.ok("lead", "figure cleanup", nil)
	assertField(t, s.ok("lead", "figure collect", supplement("seen", "![a]("+src+")")), "count", float64(0))
	write(t, s.file(src), "modified")
	row := chartItems(s.ok("lead", "figure find", nil))[0].(Object)
	assertField(t, row, "warning", "链接校验失败")
	must(t, os.Remove(s.file(src)))
	s.refused("lead", "figure show", Object{"id": "link", "version": 1}, "缺失")
	s.fail("lead", "figure review", chartReview("link", 1, 2, "current"))
	wantError(t, w.verifiedLinks([]storedFile{{Path: ".git/HEAD"}}), "不安全")
	write(t, s.file(src), "original")
	r = s.ok("lead", "figure review", mapsWith(chartReview("link", 1, 2, "current"), "references", []string{"docs/design.md"}))
	assertField(t, r, "revision", float64(3))
	html := s.file(figureDir + "/index.html")
	write(t, html, "user content")
	result := s.ok("lead", "figure gallery", nil)
	if result["gallery_warning"] == nil || content(t, html) != "user content" {
		t.Fatal("overwrote user gallery")
	}
	must(t, os.Remove(html))
	must(t, os.Mkdir(html, 0700))
	if s.ok("lead", "figure gallery", nil)["gallery_warning"] == nil {
		t.Fatal("directory collision")
	}
	must(t, os.Remove(html))
	s.ok("lead", "figure gallery", nil)
	wantError(t, w.projection("../outside", ""), "相对路径")
	if !strings.Contains(content(t, html), "docs/research/x/assets/figure.svg") {
		t.Fatal("relative link missing")
	}
	bad := s.file("docs/too-big.md")
	write(t, bad, "a")
	must(t, os.Truncate(bad, (16<<20)+1))
	s.ok("lead", "figure cleanup", nil) // no owned editions to delete
	in := mapsWith(chartInput("owned", 0, src), "evidence", []string{src})
	s.ok("lead", "figure save", in)
	s.refused("lead", "figure cleanup", nil, "过大")
	must(t, os.Remove(bad))
	if e := os.Symlink(s.file(src), filepath.Join(s.file("docs"), "other")); e == nil {
		s.fail("lead", "figure cleanup", nil)
	}
}
