package dm

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestCacheRegistrationAndReuse(t *testing.T) {
	s, w := cacheLab(t)
	c := cacheExample("api")
	shared := cacheExample("pip")
	shared.Scope, shared.Task, shared.Env = "shared", "", "PIP_CACHE_DIR"
	shared.Path = cacheRoot + "/packages/pip"
	s.cacheRegister(c, shared)
	s.cacheRegister(c)
	// No per-run cache dependency unless explicitly selected.
	old := s.ok("lead", "workspace env", nil)["env"].(Object)
	if old["DEV_MGMT_CACHE_PATH"] != nil || exists(s.file(c.Path)) {
		t.Fatal(old)
	}
	a := Object{"cache": "api", "cache_key": c.Key}
	env := s.ok("lead", "workspace env", a)["env"].(Object)
	if env["GOCACHE"] != s.file(c.Path) || env["DEV_MGMT_CACHE_PATH"] != env["GOCACHE"] {
		t.Fatal(env)
	}
	s.fail("lead", "workspace env", Object{"cache": "api", "cache_key": "linux"})
	s.fail("lead", "workspace env", Object{"cache": "api"})
	s.fail("lead", "workspace env", Object{"cache_key": "abc"})
	s.fail("other", "workspace env", a)
	p := s.ok("ops", "cache inspect", Object{"key": c.Key})
	if len(p["entries"].([]any)) != 2 {
		t.Fatal(p)
	}
	if got := s.ok("lead", "cache inspect", Object{"key": "other"}); len(got["entries"].([]any)) != 0 {
		t.Fatal(got)
	}
	args, e := parseRun([]string{"--session", "lead", "--service", "compile", "--cache", c.ID, "--cache-key", c.Key, "--", "test"})
	must(t, e)
	r, e := w.reserveRun(args)
	must(t, e)
	if r.env["GOCACHE"] != s.file(c.Path) {
		r.release()
		t.Fatal(r.env)
	}
	s.fail("lead", "cache clean", nil)
	_, e = s.workspace("ops").reserveRun(args)
	wantError(t, e, "BUSY")
	r.release()
	args.CacheKey = "mismatch"
	_, e = w.reserveRun(args)
	wantError(t, e, "兼容")
	var sessions sessions
	must(t, w.read(sessionsFile, &sessions))
	sessions.Others = append(sessions.Others, session{ID: "dev", Role: "development", Task: "1"}, session{ID: "other", Role: "development", Task: "2"})
	must(t, w.save(sessionsFile, sessions))
	s.ok("dev", "workspace env", a)
	s.fail("other", "workspace env", a)
	if got := s.ok("other", "cache inspect", Object{"key": c.Key}); len(got["entries"].([]any)) != 1 {
		t.Fatal(got)
	}
	s.ok("other", "workspace env", Object{"cache": shared.ID, "cache_key": shared.Key})
	write(t, s.file(c.Path+"/object"), "unchanged")
	s.fail("other", "cache register", Object{"forget": []string{c.ID}})
	s.fail("dev", "cache register", Object{"forget": []string{shared.ID}})
	p = s.ok("dev", "cache register", Object{"forget": []string{c.ID}})
	s.ok("dev", "cache register", Object{"forget": []string{c.ID}, "plan": p["plan"], "confirm": true})
	if content(t, s.file(c.Path+"/object")) != "unchanged" {
		t.Fatal("forget changed files")
	}
	s.fail("lead", "workspace env", a)
}
func TestCacheRegistrationGuards(t *testing.T) {
	s, w := cacheLab(t)
	x := cacheExample("sample")
	submit := func(c cacheEntry) Object { return Object{"entries": []cacheEntry{c}} }
	for _, field := range []string{"id", "env", "task", "scope", "kind", "key"} {
		c := x
		switch field {
		case "id":
			c.ID = "../"
		case "env":
			c.Env = "PATH"
		case "task":
			c.Task = "missing"
		case "scope":
			c.Scope = "shared"
		case "kind":
			c.Kind = "unknown"
		case "key":
			c.Key = "invalid key"
		}
		s.fail("lead", "cache register", submit(c))
	}
	for _, path := range []string{"tmp", "xdg", "downloads", "c/registry", "packages/go/mod", "packages/cargo/target", "../other", ".dev-mgmt", "tmp/x/../victim", "test//two", "test\\two", "shared/.env", "db.sqlite", "test/~1", "foo/.dm-reclaim-1", "e:/work", "foo/.git", "local/data", "logs"} {
		c := x
		c.Path = cacheRoot + "/" + path
		s.fail("lead", "cache register", submit(c))
	}
	other := x
	other.Scope, other.Task = "orphan", ""
	s.fail("lead", "cache register", submit(other))
	s.fail("lead", "cache register", nil)
	s.fail("lead", "cache register", Object{"entries": []cacheEntry{x}, "forget": []string{"x"}})
	s.fail("ops", "cache register", Object{"forget": []string{"unknown"}})
	s.fail("other", "cache register", submit(x))
	p := s.ok("lead", "cache register", submit(x))
	must(t, os.MkdirAll(s.file(x.Path), 0700))
	q := submit(x)
	q["confirm"], q["plan"] = true, p["plan"]
	s.fail("lead", "cache register", q)
	s.cacheRegister(x)
	for _, path := range []string{x.Path + "/sub", strings.ToUpper("sample"), "elsewhere"} {
		c := x
		c.ID = "sibling"
		c.Path = path
		if path == "SAMPLE" {
			c.Path = cacheRoot + "/测试 目录/SAMPLE"
		}
		s.fail("lead", "cache register", submit(c))
	}
	other = x
	other.Kind = "temporary"
	s.fail("lead", "cache register", submit(other))
	for _, a := range []Object{{"path": ".."}, {"path": cacheRoot + "/missing"}, {"key": "../"}, {"need_bytes": -2}} {
		s.fail("lead", "cache inspect", a)
	}
	s.fail("unknown", "cache inspect", nil)
	before := s.ok("lead", "cache inspect", Object{"path": cacheRoot + "/测试 目录"})
	if before["directories"].([]any)[0].(Object)["id"] != x.ID {
		t.Fatal(before)
	}
	write(t, s.file(x.Path+"/unrelated.log"), "keep")
	c2 := cacheExample("bad")
	write(t, s.file(c2.Path), "not a directory")
	s.fail("lead", "cache register", submit(c2))
	if !reflect.DeepEqual(w.cacheHint("1"), []cacheEntry{x}) {
		t.Fatal("missing task cache")
	}
	must(t, w.save(cacheFile, cacheIndex{"wrong": x}))
	s.fail("lead", "cache inspect", nil)
	s.fail("lead", "cache register", submit(x))
	s.fail("lead", "cache clean", nil)
	s.fail("lead", "workspace env", Object{"cache": x.ID, "cache_key": x.Key})
	if w.cacheHint("1").(Object)["review"] != true {
		t.Fatal("corrupt registry")
	}
	write(t, s.file(meta+"/"+cacheFile), "[invalid")
	s.fail("lead", "cache inspect", nil)
	s.ok("lead", "workspace env", nil)
	if content(t, filepath.Join(s.dir, c2.Path)) != "not a directory" {
		t.Fatal("overwritten")
	}
}

func TestCacheMixedBuildRoot(t *testing.T) {
	s, w := cacheLab(t)
	root := cacheExample("prepared")
	root.Path = cacheRoot + "/packages/cargo/target/1001"
	root.Kind, root.Env, root.Key = "location", "CARGO_TARGET_DIR", "rust-win64-debug"
	leaf := cacheEntry{ID: "objects", Path: root.Path + "/debug/deps", Scope: "task", Task: "1", Kind: "build"}
	write(t, s.file(root.Path+"/debug/service.exe"), "prepared")
	write(t, s.file(leaf.Path+"/tool.exe"), "compiler artifact")
	write(t, s.file(root.Path+"/release.json"), "launcher metadata")
	s.cacheRegister(root, leaf)
	env := s.ok("lead", "workspace env", Object{"cache": root.ID, "cache_key": root.Key})["env"].(Object)
	if env["CARGO_TARGET_DIR"] != s.file(root.Path) {
		t.Fatal(env)
	}
	wantError(t, w.bindCache(envArgs{Cache: root.ID, CacheKey: root.Key}, "other", map[string]string{}), "其他任务")
	extra := leaf
	extra.ID, extra.Path, extra.Key = "writer", root.Path+"/debug/build", "another"
	s.fail("lead", "cache register", Object{"entries": []cacheEntry{extra}})
	extra.Key, extra.Scope, extra.Task = "", "orphan", ""
	write(t, s.file(extra.Path+"/test.obj"), "keep")
	s.fail("lead", "cache register", Object{"entries": []cacheEntry{extra}})
	if !reflect.DeepEqual(w.cacheHint("1"), []cacheEntry{leaf}) {
		t.Fatal("unsafe finish suggestion")
	}
	p, e := w.cachePlans(nil, nil)
	must(t, e)
	if !reflect.DeepEqual(p.Tiers["full"].Paths, []string{leaf.Path}) {
		t.Fatal(p)
	}
	s.ok("lead", "cache clean", s.cacheRequest("full"))
	if exists(s.file(leaf.Path)) || content(t, s.file(root.Path+"/debug/service.exe")) != "prepared" || !exists(s.file(root.Path+"/release.json")) {
		t.Fatal("mixed output damaged")
	}
	for _, candidate := range []string{"service.exe", "project.db-wal", "app.jar", "experiment.safetensors"} {
		other := cacheExample(strings.Split(candidate, ".")[0])
		s.cacheRegister(other)
		write(t, s.file(other.Path+"/"+candidate), "keep")
		result, e := w.cachePlans([]string{other.ID}, nil)
		must(t, e)
		if result.Items[0].Retain == "" || result.Items[0].Usage.Reclaim != 0 {
			t.Fatal(result)
		}
	}
}
