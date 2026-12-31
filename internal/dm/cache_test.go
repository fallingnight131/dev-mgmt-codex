package dm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func cacheLab(t *testing.T) (sandbox, *workspace) {
	t.Helper()
	s := lab(t)
	s.setup(nil)
	s.ok("lead", "task create", Object{"id": "1", "title": "临时验证", "confirm": true})
	return s, s.workspace("lead")
}

func (s sandbox) cacheRegister(entries ...cacheEntry) {
	s.t.Helper()
	a := Object{"entries": entries}
	p := s.ok("lead", "cache register", a)
	a["plan"], a["confirm"] = p["plan"], true
	s.ok("lead", "cache register", a)
}

func cacheExample(id string) cacheEntry {
	return cacheEntry{ID: id, Path: cacheRoot + "/测试 目录/" + id, Kind: "build", Scope: "task", Task: "1", Key: "win-go-1.26", Env: "GOCACHE"}
}
func (s sandbox) cacheRequest(mode string, ids ...string) Object {
	s.t.Helper()
	a := Object{"mode": mode, "ids": ids}
	p := s.ok("lead", "cache clean", a)["tiers"].(Object)[mode].(Object)
	a["plan"], a["confirm"], a["idle"] = p["plan"], true, true
	return a
}

func TestCacheLegacyInventoryAndTiers(t *testing.T) {
	s, w := cacheLab(t)
	a, b, inc, dep, shared, unknown := cacheExample("left"), cacheExample("right"), cacheExample("test"), cacheExample("nuget"), cacheExample("shared"), cacheExample("unknown")
	a.Scope, a.Task = "orphan", ""
	b.Scope, b.Task = "orphan", ""
	shared.Scope, shared.Task = "shared", ""
	inc.Kind = "incremental"
	dep.Kind = "dependency"
	file := func(c cacheEntry) string { return s.file(c.Path + "/nested/cache.bin") }
	for _, c := range []cacheEntry{a, inc, dep, shared, unknown} {
		write(t, file(c), strings.Repeat("x", 40960))
	}
	must(t, os.MkdirAll(filepath.Dir(file(b)), 0700))
	must(t, os.Link(file(a), file(b)))
	external := s.file("artifacts/keep.dat")
	must(t, os.MkdirAll(filepath.Dir(external), 0700))
	must(t, os.Link(file(inc), external))
	write(t, s.file(cacheRoot+"/测试 目录/note.bin"), "abc")
	write(t, s.file(cacheRoot+"/测试 目录/.env"), "hidden")
	listed := s.ok("lead", "cache inspect", Object{"path": cacheRoot + "/测试 目录", "need_bytes": int64(1 << 62)})
	if listed["low_space"] != true || len(listed["directories"].([]any)) != 6 || listed["usage"].(Object)["skipped"] != float64(1) || exists(s.file(meta+"/"+cacheFile)) {
		t.Fatal(listed)
	}
	for _, directory := range listed["directories"].([]any) {
		entry := directory.(Object)
		if entry["review"] != true || entry["usage"].(Object)["reclaimable_bytes"] != nil || listed["usage"].(Object)["reclaimable_bytes"] != nil {
			t.Fatal("unreviewed occupancy shown as reclaimable")
		}
	}
	if got := s.ok("lead", "cache clean", nil); len(got["items"].([]any)) != 0 {
		t.Fatal(got)
	}
	s.cacheRegister(a, b, inc, dep, shared)
	x, e := w.cachePlans(nil, nil)
	must(t, e)
	if x.Tiers["regular"].Usage.Reclaim <= 0 || x.Tiers["regular"].Usage.Reclaim != x.Tiers["deep"].Usage.Reclaim || x.Tiers["regular"].Usage.Reclaim != x.Tiers["regular"].Usage.Allocated || x.Tiers["full"].Usage.Reclaim <= x.Tiers["deep"].Usage.Reclaim {
		t.Fatal(x)
	}
	for mode, ids := range map[string][]string{"regular": {"left", "right"}, "deep": {"left", "right", "test"}, "full": {"left", "nuget", "right", "test"}} {
		if !slices.Equal(x.Tiers[mode].IDs, ids) {
			t.Fatal(x)
		}
	}
	single, e := w.cachePlans([]string{"left"}, nil)
	must(t, e)
	if single.Tiers["regular"].Usage.Reclaim != 0 {
		t.Fatal(single)
	}
	first := s.cacheRequest("regular")
	first["idle"] = false
	s.fail("lead", "cache clean", first)
	first["idle"] = true
	write(t, s.file(b.Path+"/new"), "unexpected")
	s.fail("lead", "cache clean", first)
	if !exists(file(a)) {
		t.Fatal("partial deletion on stale plan")
	}
	for _, mode := range cacheModes {
		request := s.cacheRequest(mode)
		got := s.ok("lead", "cache clean", request)
		if got["stage"] != "done" {
			t.Fatal(got)
		}
		s.fail("lead", "cache clean", request)
	}
	for _, c := range []cacheEntry{a, b, inc, dep} {
		if exists(s.file(c.Path)) {
			t.Fatalf("not removed: %v", c)
		}
	}
	if !exists(file(shared)) || !exists(file(unknown)) || len(content(t, external)) != 40960 {
		t.Fatal("cross-scope damage")
	}
}

func TestCacheFinishAfterArchive(t *testing.T) {
	for _, want := range []string{"done", "retained", "review"} {
		t.Run(want, func(t *testing.T) {
			s, _ := cacheLab(t)
			c := cacheExample("target")
			write(t, s.file(c.Path+"/a/a.o"), "x")
			s.cacheRegister(c)
			if len(s.ok("lead", "task close", Object{"id": "1"})["cache_candidates"].([]any)) != 1 {
				t.Fatal("missing hint")
			}
			s.fail("lead", "task close", Object{"id": "1", "mode": "park", "cache_ids": []string{c.ID}})
			p := s.finishInput("1", "single", false)
			proposal := Object{"id": "1", "mode": "single", "cache_ids": []string{c.ID}}
			p["cache_ids"] = proposal["cache_ids"]
			s.fail("lead", "task close", p)
			p["plan"] = s.ok("lead", "task close", proposal)["plan"]
			receipt := s.archiveInput(p)
			if !exists(s.file(c.Path)) {
				t.Fatal("early cleanup")
			}
			receipt["cache_idle"] = want != "retained"
			if want == "review" {
				write(t, s.file(c.Path+"/other"), "new")
			}
			r := s.ok("lead", "task archived", receipt)
			if r["stage"] != "done" || r["cache_state"] != want || exists(s.file(c.Path)) != (want != "done") {
				t.Fatal(r)
			}
			if s.ok("lead", "task finish-status", Object{"id": "1"})["cache_state"] != want {
				t.Fatal("status missing")
			}
			write(t, s.file(c.Path+"/reuse"), "keep")
			s.ok("lead", "task archived", receipt)
			if content(t, s.file(c.Path+"/reuse")) != "keep" {
				t.Fatal("replayed cleanup")
			}
		})
	}
}
