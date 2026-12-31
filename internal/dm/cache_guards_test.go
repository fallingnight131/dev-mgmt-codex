package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCacheActiveAndQueued(t *testing.T) {
	s, w := instanceLab(t, "app")
	s.create("1", "app")
	c := cacheExample("live")
	write(t, s.file(c.Path+"/a.o"), "keep")
	s.cacheRegister(c)
	check := func(retained bool) {
		t.Helper()
		report, e := w.cachePlans(nil, nil)
		must(t, e)
		if (report.Items[0].Retain != "") != retained {
			t.Fatal(report)
		}
	}
	check(false)
	must(t, w.save(acceptanceFile, acceptance{Queue: []queued{{Request: request{Task: "1"}}}}))
	check(true)
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{Version: version{Input: composition{Tasks: []inputTask{{ID: "1"}}}}}}))
	check(true)
	must(t, w.save(acceptanceFile, acceptance{}))
	d := singleUnit(t, w, "start", instanceTarget("live", "1"))
	run := d.Scope.Run
	status := runtimeStatus{Profile: run.Target.Profile, Run: run, Version: run.Code.ID}
	must(t, w.saveLive(status))
	check(true)
	run.Claims = append(run.Claims, resourceUse{Kind: "path", Key: cacheRoot + "/测试 目录", Mode: "exclusive"})
	must(t, w.saveLive(status))
	orphan := cacheExample("retired")
	orphan.Task, orphan.Scope = "", "orphan"
	wantError(t, w.cacheInUse(orphan), "占用")
	status.Version = ""
	must(t, w.saveLive(status))
	must(t, w.cacheInUse(orphan))
	check(false)
	sc, err := w.planInstances(opsPlanArgs{Action: "start", Targets: []runTarget{instanceTarget("another", "1")}})
	must(t, err)
	sc.Units[0].Run.Claims = []resourceUse{{Kind: "path", Key: "cache/测试 目录", Mode: "exclusive"}}
	p := w.newDeployment(sc)
	must(t, w.save("state/operations/deployments/"+p.ID+".yaml", p))
	wantError(t, w.cacheInUse(orphan), "占用")
	sc.Units[0].Run.Claims = nil
	sc.Units[0].Jobs = map[string]job{"app": {Output: &buildOutput{Path: orphan.Path + "/server"}}}
	p.Scope = sc
	p.Key = fingerprint(sc)
	must(t, w.save("state/operations/deployments/"+p.ID+".yaml", p))
	wantError(t, w.cacheInUse(orphan), "占用")
}

func TestCacheSymlinkAndRecordGuards(t *testing.T) {
	s, w := cacheLab(t)
	c := cacheExample("cache")
	dir := s.file(c.Path)
	write(t, filepath.Join(dir, "a"), "original")
	s.cacheRegister(c)
	in := s.cacheRequest("full")
	outside := t.TempDir()
	write(t, filepath.Join(outside, "keep"), "outside")
	linkDir(t, outside, filepath.Join(dir, "redirect"))
	s.fail("lead", "cache clean", in)
	if x := s.ok("lead", "cache clean", nil)["items"].([]any)[0].(Object); x["retain"] == nil || x["usage"].(Object)["skipped"] == float64(0) {
		t.Fatal(x)
	}
	must(t, renameNew(dir, dir+"-old"))
	linkDir(t, outside, dir)
	s.fail("lead", "cache clean", in)
	s.fail("lead", "workspace env", Object{"cache": c.ID, "cache_key": c.Key})
	s.fail("lead", "cache register", Object{"entries": []cacheEntry{c}})
	s.fail("lead", "cache inspect", Object{"path": c.Path})
	j := cacheJournal{Ticket: token(), Grant: cacheGrant{Paths: []string{c.Path}}}
	if _, _, e := j.paths(w, 0); e == nil {
		t.Fatal("link in journal")
	}
	linkDir(t, outside, s.file(meta+"/state/run-bad.lock"))
	if e := w.cacheWriters(); e == nil {
		t.Fatal("malformed lease")
	}
	if content(t, filepath.Join(outside, "keep")) != "outside" {
		t.Fatal("followed link")
	}
}

func TestCacheChangedOrMissingBoundaries(t *testing.T) {
	s, w := cacheLab(t)
	c := cacheExample("demo")
	write(t, s.file(c.Path+"/a.o"), "obj")
	must(t, os.Link(s.file(c.Path+"/a.o"), s.file(c.Path+"/b.o")))
	a := Object{"entries": []cacheEntry{c}}
	a["confirm"], a["plan"] = true, s.ok("lead", "cache register", a)["plan"]
	free, e := w.lock(runLease("dev"))
	must(t, e)
	s.fail("lead", "cache register", a)
	free()
	s.ok("lead", "cache register", a)
	g, _, e := w.finishCaches([]string{c.ID}, []string{"1"})
	must(t, e)
	if g.Usage.Files != 2 || g.Usage.Reclaim != g.Usage.Allocated {
		t.Fatal(g)
	}
	scope := finishPlan{Mode: "single", Members: []closePlan{{ID: "1"}}, Cache: &g}
	if rejectRecord(t, w, cacheJournalPath, 1).retireCaches(scope, true) != "check_recovery" {
		t.Fatal("lost cleanup error")
	}
	guest := s.workspace("other")
	if row, _ := guest.cacheChoice(c, true, nil, buildUsage{}); row.Retain == "" {
		t.Fatal("unknown actor")
	}
	c.Task = "2"
	if row, _ := w.cacheChoice(c, true, nil, buildUsage{}); row.Retain == "" {
		t.Fatal("missing task")
	}
	if _, e = scanCache(s.file("missing"), false); e == nil {
		t.Fatal("unknown cache")
	}
	if _, e = scanCache(s.file(c.Path), true); e != nil {
		t.Fatal(e)
	}
}

func TestCacheClosedAndDescendantScope(t *testing.T) {
	s, w := cacheLab(t)
	a, b := cacheExample("parent"), cacheExample("child")
	child := task{ID: "2", Parent: "1", Title: "child", State: "ready"}
	must(t, child.save(w))
	b.Task = "2"
	for _, entry := range []cacheEntry{a, b} {
		write(t, s.file(entry.Path+"/lib"), "lib")
	}
	s.cacheRegister(a, b)
	s.fail("lead", "task close", Object{"id": "1", "mode": "single", "cache_ids": []string{b.ID}})
	req := s.finishInput("1", "tree", false)
	choice := Object{"id": "1", "mode": "tree", "cache_ids": []string{a.ID, b.ID}}
	req["cache_ids"] = choice["cache_ids"]
	req["plan"] = s.ok("lead", "task close", choice)["plan"]
	receipt := s.archiveInput(req)
	receipt["cache_idle"] = true
	r := s.ok("lead", "task archived", receipt)
	if r["cache_state"] != "done" || exists(s.file(a.Path)) || exists(s.file(b.Path)) {
		t.Fatal(r)
	}
	s.fail("ops", "workspace env", Object{"cache": b.ID, "cache_key": b.Key})
}
