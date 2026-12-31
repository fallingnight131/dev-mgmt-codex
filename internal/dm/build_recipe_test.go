package dm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildChild(t *testing.T) {
	if os.Getenv("DM_BUILD_TEST") != "yes" {
		return
	}
	fmt.Println(os.Getenv("DEV_MGMT_BUILD_RECIPE"), os.Getenv("CARGO_INCREMENTAL"), os.Getenv("CARGO_BUILD_JOBS"), os.Args[3:])
	if os.Getenv("DEV_MGMT_BUILD_HASH") == "" {
		os.Exit(3)
	}
	switch os.Args[3] {
	case "report":
		body, e := os.ReadFile("manifest-input")
		must(t, e)
		name := string(body)
		m := buildManifest{Nonce: os.Getenv("DEV_MGMT_BUILD_NONCE"), Children: []string{name}, Complete: true}
		if name == "stale" {
			return
		}
		if name == "partial" {
			m.Complete = false
		}
		payload, e := json.Marshal(m)
		must(t, e)
		must(t, os.WriteFile(os.Getenv("DEV_MGMT_BUILD_REPORT"), payload, 0600))
	case "fail":
		os.Exit(8)
	case "mutate":
		must(t, os.WriteFile("inputs.txt", []byte("changed"), 0600))
	}
}

func testRecipe(t *testing.T) buildRecipe {
	bin, e := os.Executable()
	must(t, e)
	t.Setenv("DM_BUILD_TEST", "yes")
	return buildRecipe{Module: "app", Purpose: "verify", Target: "local", Variant: "base", Toolchain: "example-1", Command: []string{bin, "-test.run=^TestBuildChild$", "--", "ok"}, Env: map[string]string{"CARGO_INCREMENTAL": "0", "CARGO_BUILD_JOBS": "2"}, Covers: []string{"lint", "test"}}
}
func saveRecipes(t *testing.T, w *workspace, rs map[string]buildRecipe) {
	t.Helper()
	must(t, w.save("operations/builds.yaml", recipeFile{Recipes: rs}))
}
func runRecipe(s sandbox, code int, args ...string) Object {
	s.t.Helper()
	return invokeRun(s.t, s, code, append([]string{"--session", "dev-1", "run", "--service", "test", "--recipe", "daily"}, args...)...)["data"].(Object)
}

func TestBuildRecipeRun(t *testing.T) {
	s := lab(t)
	setupRepos(s, "api")
	s.create("1", "api")
	w := s.workspace("dev-1")
	if len(s.ok("lead", "build inspect", nil)["recipes"].(Object)) != 0 {
		t.Fatal("adopted old script")
	}
	s.fail("other", "build inspect", nil)
	s.fail("other", "workspace env", Object{"recipe": "daily"})
	r := testRecipe(t)
	r.Repo = "api"
	r.Default = true
	r.Cwd = "app"
	r.Inputs = []string{"inputs.txt"}
	c := cacheExample("cache-1")
	c.Kind = "location"
	c.Env = "CARGO_TARGET_DIR"
	r.Cache, r.CacheKey = "cache-{task}", c.Key
	s.cacheRegister(c)
	write(t, filepath.Join(s.tree("1", "api"), "app", "inputs.txt"), "data")
	other := r
	other.Default = false
	other.Variant = "debug"
	save := func() { saveRecipes(t, w, map[string]buildRecipe{"daily": r, "debug": other}) }
	save()
	must(t, w.save("local/builds.yaml", localRecipes{Overrides: map[string]map[string]string{"daily": {"CARGO_BUILD_JOBS": "3"}}}))
	q := Object{"repo": "api", "module": "app", "target": "local", "purpose": "verify"}
	if got := s.ok("lead", "build inspect", q); got["selected"] != "daily" {
		t.Fatal(got)
	}
	if got := s.ok("lead", "build inspect", Object{"recipe": "debug"}); got["selected"] != "debug" {
		t.Fatal(got)
	}
	if got := s.ok("lead", "build inspect", Object{"module": "web"}); len(got["recipes"].(Object)) != 0 {
		t.Fatal(got)
	}
	for _, a := range []Object{{"recipe": "daily"}, {"recipe": "missing"}, {"recipe": "daily", "task": "2"}, {"recipe": "daily", "task": "1", "cache": "cache-1"}} {
		s.fail("lead", "workspace env", a)
	}
	env := s.ok("ops", "workspace env", Object{"recipe": "daily", "task": "1"})["env"].(Object)
	if env["CARGO_TARGET_DIR"] != s.file(c.Path) || env["CARGO_BUILD_JOBS"] != "3" {
		t.Fatal(env)
	}
	for _, args := range [][]string{{"--repo", "ui"}, {"--cwd", "other"}, {"--cache", c.ID}, {"--build-env", "PATH=override"}, {"--build-env", "bad"}} {
		invokeRun(t, s, 1, append([]string{"--session", "dev-1", "run", "--service", "test", "--recipe", "daily"}, args...)...)
	}
	invokeRun(t, s, 1, "--session", "dev-1", "run", "--service", "test", "--recipe", "missing")
	run := func(want string, extra ...string) {
		t.Helper()
		d := runRecipe(s, 0, extra...)
		if d["build"].(Object)["state"] != "passed" || !strings.Contains(content(t, s.file(d["stdout_logs"].([]any)[0].(string))), want) {
			t.Fatal(d)
		}
	}
	run("daily 0 3 [ok]")
	run("daily 1 3 [ok a b]", "--build-env", "CARGO_INCREMENTAL=1", "--", "a b")
	run("daily 0 3 [ok]")
	check := []string{"--repo", "api", "--check", "suite", "--toolchain", "fixture", "--test-env", "local"}
	run("daily 0 3 [ok]", check...)
	if d := runRecipe(s, 0, append(check, "--reuse")...); d["build"].(Object)["state"] != "reused" {
		t.Fatal(d)
	}
	write(t, filepath.Join(s.tree("1", "api"), "app", "inputs.txt"), "before-run")
	run("daily 0 3 [ok]", append(check, "--reuse")...)
	if got := s.ok("ops", "build inspect", Object{"task": "1"}); len(got["history"].(Object)) != 2 {
		t.Fatal(got)
	}
	s.fail("ops", "build inspect", Object{"task": "no-such"})
	r.Command[3] = "fail"
	save()
	if d := runRecipe(s, 8); d["build"].(Object)["state"] != "failed" {
		t.Fatal(d)
	}
	r.Command[3] = "mutate"
	save()
	if d := runRecipe(s, 0); d["build"].(Object)["state"] != "unverified" {
		t.Fatal(d)
	}
	r.Inputs = []string{"absent"}
	save()
	invokeRun(t, s, 1, "--session", "dev-1", "run", "--service", "test", "--recipe", "daily")
}

func TestBuildRecipeValidation(t *testing.T) {
	s, w := cacheLab(t)
	r := testRecipe(t)
	for _, k := range []string{"GOARCH", "CMAKE_BUILD_TYPE", "NODE_ENV", "UV_OFFLINE", "DOTNET_CONFIGURATION", "GRADLE_MAX_WORKERS", "CCACHE_MAXSIZE"} {
		must(t, checkBuildEnv(map[string]string{k: "1"}))
	}
	for _, fn := range []func(*buildRecipe){
		func(r *buildRecipe) { r.Env = map[string]string{"PATH": "path"} },
		func(r *buildRecipe) { r.Command = []string{"bad\narg"} },
		func(r *buildRecipe) { r.Cwd = "../repos" },
		func(r *buildRecipe) { r.Units = []string{"../id"} },
		func(r *buildRecipe) { r.CacheKey = "unbound" },
	} {
		invalid := r
		fn(&invalid)
		saveRecipes(t, w, map[string]buildRecipe{"bad": invalid})
		s.fail("lead", "build inspect", nil)
	}
	saveRecipes(t, w, map[string]buildRecipe{"../invalid": r})
	s.fail("lead", "build inspect", nil)
	write(t, s.file(meta+"/operations/builds.yaml"), "recipes: {}\nunknown: test\n")
	s.fail("lead", "build inspect", nil)
	saveRecipes(t, w, map[string]buildRecipe{"daily": r})
	write(t, s.file(meta+"/local/builds.yaml"), "[]")
	s.fail("lead", "build inspect", nil)
	write(t, s.file(meta+"/local/builds.yaml"), "overrides: {}")
	invokeRun(t, s, 0, "--session", "lead", "run", "--service", "test", "--recipe", "daily")
	r.Inputs = []string{""}
	_, e := r.inputs(s.dir)
	wantError(t, e, "输入")
	s.fail("lead", "build inspect", Object{"task": "../x"})
}
