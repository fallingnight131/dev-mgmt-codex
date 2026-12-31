package dm

import (
	"math"
	"slices"
	"strings"
	"testing"
)

func TestCacheBudgetAndGoal(t *testing.T) {
	s, w := cacheLab(t)
	read := func() Object { return s.ok("ops", "cache budget", nil)["effective"].(Object) }
	set := func(scope string, limits Object) {
		a := Object{"scope": scope, "limits": limits}
		plan := s.ok("lead", "cache budget", a)
		a["confirm"] = true
		s.fail("lead", "cache budget", a)
		a["plan"] = plan["plan"]
		s.ok("ops", "cache budget", nil)
		s.ok("lead", "cache budget", a)
	}
	if len(read()) != 0 {
		t.Fatal("upgraded without consent")
	}
	set("project", Object{"limit_bytes": 1, "reserve_bytes": 17})
	set("local", Object{"reserve_bytes": 0})
	if v := read(); v["limit_bytes"] != float64(1) || v["reserve_bytes"] != float64(0) {
		t.Fatal(v)
	}
	for _, a := range []Object{{"scope": "bad", "limits": Object{}}, {"confirm": true}, {"scope": "local", "limits": Object{"limit_bytes": -1}}} {
		s.fail("ops", "cache budget", a)
	}
	s.fail("other", "cache budget", nil)
	s.fail("lead", "cache inspect", Object{"task": "2"})
	s.fail("lead", "cache clean", Object{"task": "2"})
	s.fail("lead", "cache clean", Object{"goal_bytes": -1})
	s.fail("lead", "cache clean", Object{"goal_bytes": 1, "confirm": true})
	if p := s.ok("lead", "cache inspect", Object{"task": "1"}); p["budget"].(Object)["status"] != "unmeasured" {
		t.Fatal(p)
	}
	a, b, c := cacheExample("done"), cacheExample("active"), cacheExample("shared")
	a.Scope, a.Task, c.Scope, c.Task = "orphan", "", "shared", ""
	for _, x := range []cacheEntry{a, b, c} {
		write(t, s.file(x.Path+"/page"), strings.Repeat("x", 8192))
	}
	s.cacheRegister(a, b, c)
	s.fail("lead", "cache clean", Object{"task": "1", "ids": []string{"shared"}})
	if p := s.ok("lead", "cache inspect", Object{"path": cacheRoot}); p["budget"].(Object)["status"] != "over_limit" {
		t.Fatal(p)
	}
	if p := s.ok("ops", "cache clean", Object{"goal_bytes": 1})["suggested"].(Object); p["mode"] != "regular" || p["enough"] != true || len(p["ids"].([]any)) != 1 {
		t.Fatal(p)
	}
	if p := s.ok("ops", "cache clean", Object{"task": "1", "goal_bytes": 1 << 32})["suggested"].(Object); p["mode"] != "full" || p["enough"] != false {
		t.Fatal(p)
	}
	if !exists(s.file(a.Path + "/page")) {
		t.Fatal("budget deleted file")
	}
	set("local", Object{})
	if read()["reserve_bytes"] != float64(17) {
		t.Fatal("did not inherit")
	}
	write(t, s.file(meta+"/local/cache-budget.yaml"), "reserve_bytes: -1")
	s.fail("lead", "cache inspect", nil)
	s.fail("lead", "cache budget", nil)
	if _, e := w.space(0); e == nil {
		t.Fatal("negative reserve")
	}
}
func TestCacheBudgetBoundaries(t *testing.T) {
	b := cacheLimits{Limit: new(int64(123)), Reserve: new(int64(20))}
	if x := b.evaluate(90, 100, &cacheUsage{Allocated: 150}); x.Release != 30 || x.Status != "low_space" {
		t.Fatal(x)
	}
	if x := b.evaluate(1, math.MaxInt64, nil); x.Release != uint64(math.MaxInt64)+19 {
		t.Fatal("overflow", x)
	}
	if x := b.evaluate(100, 1, &cacheUsage{Allocated: 500, Skipped: 1}); x.Status != "over_limit" {
		t.Fatal(x)
	}
	if x := b.evaluate(20, 0, &cacheUsage{Allocated: 123}); x.Status != "ok" {
		t.Fatal(x)
	}
	sizes := map[string]cacheMeasure{}
	var rows []cacheChoice
	for _, x := range []struct {
		id    string
		links uint64
		cost  int64
		size  int64
	}{
		{"external", 2, 1, 99}, {"a", 2, 2, 4}, {"b", 2, 3, 4}, {"normal", 1, 0, 9}, {"small", 1, 0, 5}, {"equal", 1, 0, 5}, {"same", 1, 0, 10},
	} {
		var m cacheMeasure
		m.add(cacheStatInfo{links: x.links, bytes: x.size}, 1)
		sizes[x.id] = m
		rows = append(rows, cacheChoice{Entry: cacheEntry{ID: x.id}, Tier: "regular", Usage: m.cacheUsage, Cost: x.cost})
	}
	if p := suggestCaches(4, rows, sizes); !p.Enough || p.Reclaim != 4 || !slices.Equal(p.IDs, []string{"a", "b"}) {
		t.Fatal(p)
	}
	if p := suggestCaches(90, rows, sizes); p.Enough || p.Reclaim != 33 || slices.Contains(p.IDs, "external") {
		t.Fatal(p)
	}
}
