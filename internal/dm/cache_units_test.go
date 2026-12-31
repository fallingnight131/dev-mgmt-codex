package dm

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func (s sandbox) decideCache(id, state string) {
	s.t.Helper()
	a := Object{"state": state, "ids": []string{id}, "task": "1", "evidence": "check-1"}
	p := s.ok("lead", "cache review", a)
	a["confirm"], a["plan"] = true, p["plan"]
	s.ok("lead", "cache review", a)
}

func TestCacheGroupUpgradeAndReview(t *testing.T) {
	s, w := cacheLab(t)
	root := cacheExample("cargo")
	root.Kind = "location"
	root.Env = "CARGO_TARGET_DIR"
	group := cacheEntry{ID: "inc", Path: root.Path + "/debug/incremental", Scope: "task", Task: "1", Kind: "incremental"}
	s.cacheRegister(root, group)
	for _, name := range []string{"stale", "idle", "now", "unverified", "held", "changed"} {
		write(t, s.file(group.Path+"/"+name+"/object"), strings.Repeat(name, 4096))
	}
	write(t, s.file(group.Path+"/database/store.db"), "data")
	write(t, s.file(group.Path+"/raw.txt"), "loose")
	write(t, s.file(root.Path+"/debug/keep.exe"), "running")
	write(t, s.file(group.Path+"/secrets/example"), "protected")
	group.Kind = "group"
	s.cacheRegister(group)
	id := func(name string) string { return cacheChild(group, name).ID }
	entries := s.ok("lead", "cache inspect", Object{"path": group.Path})["directories"].([]any)
	if len(entries) != 7 {
		t.Fatal(entries)
	}
	for _, e := range entries {
		row := e.(Object)
		if row["review"] != true || row["id"] != id(strings.TrimPrefix(row["path"].(string), group.Path+"/")) {
			t.Fatal(row)
		}
	}
	old := s.cacheRequest("full", "inc")
	s.fail("lead", "cache clean", old)
	if x := w.cacheHint("1").([]cacheEntry); len(x) != 0 {
		t.Fatal(x)
	}
	for _, bad := range []Object{
		{}, {"task": "1", "state": "invalid"}, {"task": "1", "state": "retired", "ids": []string{id("stale")}},
		{"task": "1", "ids": []string{"cargo"}, "state": "idle", "evidence": "review"},
		{"task": "1", "ids": []string{id("database")}, "state": "idle", "evidence": "review"},
		{"task": "1", "ids": []string{id("stale"), id("stale")}, "state": "idle", "evidence": "review"},
	} {
		s.fail("ops", "cache review", bad)
	}
	changed := Object{"task": "1", "ids": []string{id("stale")}, "state": "retired", "evidence": "prior"}
	plan := s.ok("lead", "cache review", changed)
	changed["confirm"], changed["plan"] = true, plan["plan"]
	write(t, s.file(group.Path+"/stale/extra"), "new")
	s.fail("lead", "cache review", changed)
	s.decideCache(id("stale"), "retired")
	s.decideCache(id("idle"), "idle")
	s.decideCache(id("held"), "held")
	s.decideCache(id("changed"), "retired")
	write(t, s.file(group.Path+"/changed/object"), "regenerated")
	x, e := w.cachePlans(nil, nil)
	must(t, e)
	if !slices.Equal(x.Tiers["regular"].IDs, []string{id("stale")}) || len(x.Tiers["full"].IDs) != 2 {
		t.Fatal(x)
	}
	s.ok("lead", "cache clean", s.cacheRequest("regular", id("stale")))
	if exists(s.file(group.Path + "/stale")) {
		t.Fatal("stale unit remains")
	}
	for _, name := range []string{"database/store.db", "idle/object", "held/object", "now/object", "changed/object", "raw.txt", "secrets/example", "unverified/object"} {
		if !exists(s.file(group.Path + "/" + name)) {
			t.Fatal(name)
		}
	}
	if content(t, s.file(root.Path+"/debug/keep.exe")) != "running" {
		t.Fatal("lost executable")
	}
}

func TestCacheAutomaticRetirement(t *testing.T) {
	s, w := cacheLab(t)
	s.bind("dev-1", "1")
	a, b, other := cacheExample("old"), cacheExample("new"), cacheExample("other")
	for _, x := range []cacheEntry{a, b, other} {
		write(t, s.file(x.Path+"/object"), "example")
	}
	s.cacheRegister(a, b, other)
	r := testRecipe(t)
	r.Complete = true
	set := func(unit string) {
		r.Units = []string{unit}
		saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	}
	regular := func(want ...string) {
		t.Helper()
		p, e := w.cachePlans(nil, nil)
		must(t, e)
		if !slices.Equal(p.Tiers["regular"].IDs, want) {
			t.Fatal(p)
		}
	}
	set("old")
	runRecipe(s, 0)
	s.fail("lead", "cache review", Object{"task": "1", "ids": []string{"old"}, "state": "retired", "evidence": "a"})
	set("other")
	runRecipe(s, 0, "--", "filter")
	regular()
	r.Command[3] = "fail"
	set("new")
	runRecipe(s, 8)
	regular()
	r.Command[3] = "ok"
	set("new")
	runRecipe(s, 0)
	regular("old")
	grant := s.cacheRequest("regular", "old")
	set("old")
	runRecipe(s, 0)
	s.fail("lead", "cache clean", grant)
	regular("new")
	r.Complete = false
	set("new")
	runRecipe(s, 0)
	regular()
	if p, _ := w.cachePlans(nil, nil); len(p.Tiers["full"].IDs) > 0 {
		t.Fatal("partial data superseded an active reference")
	}
	r.Complete = true
	set("other")
	runRecipe(s, 0)
	regular("new", "old")
	s.decideCache("new", "held")
	regular("old")
	s.ok("lead", "cache clean", s.cacheRequest("regular", "old"))
	if !exists(s.file(b.Path+"/object")) || !exists(s.file(other.Path+"/object")) {
		t.Fatal("removed active or pinned unit")
	}
}

func TestCacheGroupGuards(t *testing.T) {
	s, w := cacheLab(t)
	c := cacheEntry{ID: "g", Path: cacheRoot + "/group", Kind: "group", Scope: "task", Task: "1"}
	book := cacheIndex{c.ID: c}
	must(t, w.expandGroups(book, "1"))
	write(t, s.file(c.Path+"/unit/a"), "a")
	u := cacheChild(c, "unit")
	book[u.ID] = u
	wantError(t, w.expandGroups(book, "1"), "冲突")
	delete(book, u.ID)
	must(t, w.expandGroups(book, "1"))
	if unitIdentity(s.file("missing"), u) != "" || unitIdentity(s.file(c.Path+"/unit/a"), u) != "" {
		t.Fatal("not a directory")
	}
	must(t, w.save(cacheFile, cacheIndex{c.ID: c}))
	r := buildRecipe{Units: []string{u.ID}, Complete: true}
	refs, e := w.unitRefs("1", r)
	must(t, e)
	if refs[u.ID].Identity == "" {
		t.Fatal(refs)
	}
	r.Units = []string{"g"}
	_, e = w.unitRefs("1", r)
	wantError(t, e, "缓存单元")
	r.Units = []string{u.ID}
	_, e = w.unitRefs("2", r)
	wantError(t, e, "缓存单元")
	write(t, s.file(meta+"/local/build-usage/1.yaml"), "runs: null\n")
	s.fail("lead", "cache clean", nil)
	s.fail("lead", "build inspect", Object{"task": "1"})
	s.fail("lead", "cache review", Object{"ids": []string{u.ID}, "state": "idle", "evidence": "test", "task": "1"})
	if _, e = os.Stat(s.file(u.Path)); e != nil {
		t.Fatal(e)
	}
}
