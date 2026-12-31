package dm

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestCachePurgeJournalFailures(t *testing.T) {
	for _, step := range []int{1, 2, 3, 5} {
		s, w := cacheLab(t)
		a, b := cacheExample("a"), cacheExample("b")
		for _, c := range []cacheEntry{a, b} {
			write(t, s.file(c.Path+"/saved"), "original")
		}
		s.cacheRegister(a, b)
		report, e := w.cachePlans(nil, nil)
		must(t, e)
		_, e = rejectRecord(t, w, cacheJournalPath, step).purgeCaches(report.Tiers["full"], report.Items)
		if !errors.Is(e, errInterrupted) {
			t.Fatalf("step %d: %v", step, e)
		}
		if exists(s.file(a.Path)) != (step < 3) || exists(s.file(b.Path)) != (step < 5) {
			t.Fatalf("unexpected restored set at %d", step)
		}
		if step == 5 {
			pending := s.ok("ops", "cache recover", nil)
			got := s.ok("ops", "cache recover", Object{"ticket": pending["ticket"], "idle": true, "confirm": true})
			if got["stage"] != "partial" {
				t.Fatal(got)
			}
		}
	}
}

func TestCacheRecoveryDoesNotOverwrite(t *testing.T) {
	s, w := cacheLab(t)
	a := cacheExample("one")
	write(t, s.file(a.Path+"/saved"), "user content")
	s.cacheRegister(a)
	scan, e := scanCache(s.file(a.Path), false)
	must(t, e)
	j := cacheJournal{Ticket: token(), Stage: "staging", Grant: cacheGrant{Paths: []string{a.Path}}, Roots: map[string]string{a.Path: scan.rootID}}
	must(t, w.save(cacheJournalPath, j))
	src, dst, e := j.paths(w, 0)
	must(t, e)
	must(t, renameNew(src, dst))
	s.refused("lead", "cache clean", nil, "CACHE_PENDING")
	s.refused("lead", "workspace env", Object{"cache": a.ID, "cache_key": a.Key}, "CACHE_PENDING")
	s.fail("unknown", "cache recover", nil)
	s.fail("lead", "cache recover", Object{"ticket": j.Ticket, "confirm": true})
	in := Object{"ticket": j.Ticket, "confirm": true, "idle": true}
	free, e := w.lock(runLease("lead"))
	must(t, e)
	s.refused("lead", "cache recover", in, "RUN_ACTIVE")
	free()
	write(t, filepath.Join(src, "another"), "new")
	s.refused("ops", "cache recover", in, "冲突")
	if content(t, filepath.Join(src, "another")) != "new" || content(t, filepath.Join(dst, "saved")) != "user content" {
		t.Fatal("overwritten")
	}
	must(t, renameNew(src, src+"-user"))
	must(t, renameNew(dst, dst+"-old"))
	write(t, filepath.Join(dst, "other"), "untouched")
	s.refused("ops", "cache recover", in, "身份")
	must(t, renameNew(dst, dst+"-other"))
	must(t, renameNew(dst+"-old", dst))
	if r := s.ok("lead", "cache recover", in); r["stage"] != "restored" {
		t.Fatal(r)
	}
	if content(t, filepath.Join(src, "saved")) != "user content" {
		t.Fatal("restoration failed")
	}
	s.ok("lead", "cache recover", in)
	j.Grant.Paths = []string{"../unsafe"}
	must(t, w.save(cacheJournalPath, j))
	s.refused("lead", "cache recover", in, "路径")
}

func TestCacheRevalidateAllBeforePurge(t *testing.T) {
	s, w := cacheLab(t)
	a, b := cacheExample("a"), cacheExample("b")
	write(t, s.file(a.Path+"/a"), "original")
	write(t, s.file(b.Path+"/b"), "before")
	s.cacheRegister(a, b)
	p, e := w.cachePlans(nil, nil)
	must(t, e)
	g := p.Tiers["full"]
	write(t, s.file(b.Path+"/b"), "changed externally")
	_, e = w.purgeCaches(g, p.Items)
	wantError(t, e, "PLAN_CHANGED")
	if content(t, s.file(a.Path+"/a")) != "original" || content(t, s.file(b.Path+"/b")) != "changed externally" {
		t.Fatal("modified during staging")
	}
	must(t, renameNew(s.file(b.Path), s.file(b.Path+"-old")))
	if _, e = w.purgeCaches(g, p.Items); e == nil {
		t.Fatal("accepted missing directory")
	}
	if !exists(s.file(a.Path)) {
		t.Fatal("incomplete rollback")
	}
	g.Paths[0] = cacheRoot + "/.."
	if _, e = w.purgeCaches(g, p.Items); e == nil {
		t.Fatal("invalid target")
	}
}

func TestCacheManifestPreservesChangedEntries(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	write(t, file, "first")
	scan, e := scanCache(dir, true)
	must(t, e)
	write(t, file, "changed externally")
	wantError(t, eraseCache(dir, scan.nodes), "修改")
	if content(t, file) != "changed externally" {
		t.Fatal("removed changed file")
	}
	scan, e = scanCache(dir, true)
	must(t, e)
	must(t, renameNew(file, file+"-renamed"))
	wantError(t, eraseCache(dir, scan.nodes), "变化")
	wantError(t, eraseCache(dir, nil), "清单")
	if eraseCache(file, nil) == nil {
		t.Fatal("opened absent directory")
	}
	write(t, file, "new")
	scan, e = scanCache(dir, true)
	must(t, e)
	write(t, filepath.Join(dir, "unknown"), "keep")
	if eraseCache(dir, scan.nodes) == nil || content(t, filepath.Join(dir, "unknown")) != "keep" {
		t.Fatal("unreviewed file deleted")
	}
}

func TestCacheNegativeAndProtectedCases(t *testing.T) {
	s, w := cacheLab(t)
	a, b, c, d := cacheExample("a"), cacheExample("b"), cacheExample("c"), cacheExample("d")
	a.Kind = "temporary"
	b.Kind = "dependency"
	d.Scope, d.Task = "shared", ""
	write(t, s.file(a.Path+"/temp"), "a")
	write(t, s.file(b.Path+"/test.sqlite"), "db")
	s.cacheRegister(a, b, c, d)
	s.fail("lead", "cache clean", Object{"mode": "finish"})
	s.fail("lead", "cache clean", Object{"ids": []string{"unknown"}})
	s.fail("lead", "cache clean", Object{"ids": []string{"a", "a"}})
	s.fail("lead", "cache clean", Object{"ids": []string{}})
	s.fail("other", "cache clean", nil)
	s.fail("lead", "task close", Object{"mode": "single", "id": "1", "cache_ids": []string{"b"}})
	s.fail("lead", "task close", Object{"mode": "single", "id": "1", "cache_ids": []string{"d"}})
	s.fail("lead", "task close", Object{"mode": "single", "id": "1", "cache_ids": []string{"c"}})
	s.ok("lead", "cache clean", s.cacheRequest("regular", "a"))
	if !exists(s.file(b.Path + "/test.sqlite")) {
		t.Fatal("database was touched")
	}
	write(t, s.file(c.Path), "file")
	s.fail("lead", "workspace env", Object{"cache": c.ID, "cache_key": c.Key})
	brokenRecord(t, w, cacheJournalPath, func() error { _, e := recoverCache(w, cacheRecovery{}); return e })
	brokenRecord(t, w, cacheJournalPath, w.cacheIdle)
	brokenRecord(t, w, instancesFile, func() error { return w.cacheInUse(cacheEntry{}) })
	brokenRecord(t, w, acceptanceFile, func() error { return w.cacheInUse(a) })
	if _, _, e := w.finishCaches([]string{"unknown"}, []string{"1"}); e == nil {
		t.Fatal("unknown task cache")
	}
}
