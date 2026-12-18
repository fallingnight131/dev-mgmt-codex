package dm

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestBuildSelection(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	repo := s.file("repos/web")
	initial := gitTest(t, repo, "rev-parse", "HEAD")
	v := &version{Heads: map[string]string{}}
	cfg := service{Build: []string{"web"}, BuildDeps: []string{"api"}}
	spec := opsSpec{Services: map[string]service{}}
	jobs := map[string]job{"api": {Revision: "v1"}}
	versionFor := func(w *workspace) (string, error) {
		spec.Services["ui"] = cfg
		return w.serviceVersion(spec, "ui", v, jobs)
	}
	_, e := versionFor(w)
	wantError(t, e, "缺少候选版本")
	cfg.Build = []string{"absent"}
	v.Heads["absent"] = initial
	_, e = versionFor(w)
	wantError(t, e, "")
	cfg.Build = []string{"web"}
	v.Heads["web"] = strings.Repeat("a", 40)
	_, e = versionFor(w)
	wantError(t, e, "")
	v.Heads["web"] = initial
	cfg.Paths = map[string][]string{"web": {"../outside"}}
	_, e = versionFor(w)
	wantError(t, e, "路径")
	cfg.Paths["web"] = []string{"missing"}
	_, e = versionFor(w)
	wantError(t, e, "构建输入不存在")
	cfg.Paths["web"] = []string{"main.txt"}
	_, e = versionFor(rejectGit(t, w, 1, "ls-tree"))
	wantError(t, e, "")
	first, e := versionFor(w)
	must(t, e)
	changeCommit(t, repo, "README.md", "irrelevant change")
	v.Heads["web"] = gitTest(t, repo, "rev-parse", "HEAD")
	same, e := versionFor(w)
	must(t, e)
	if first != same {
		t.Fatal("unrelated edit invalidated build")
	}
	jobs["api"] = job{Revision: "v2"}
	next, e := versionFor(w)
	must(t, e)
	if first == next {
		t.Fatal("missed dependency revision")
	}
	changeCommit(t, repo, "main.txt", "new build input")
	v.Heads["web"] = gitTest(t, repo, "rev-parse", "HEAD")
	edited, e := versionFor(w)
	must(t, e)
	if next == edited {
		t.Fatal("missed path change")
	}
	artifact := buildOutput{"artifacts/builds/../other", digest([]byte("ok"))}
	wantError(t, w.checkOutput(artifact), "路径")
	artifact.Path = "artifacts/builds/item"
	wantError(t, w.checkOutput(artifact), "缺失")
	write(t, s.file(artifact.Path), "ok")
	must(t, w.checkOutput(artifact))
	write(t, s.file(artifact.Path), "modified")
	wantError(t, w.checkOutput(artifact), "校验值")
}

func TestPlanRefusals(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	_, e := planOperations(s.workspace("outsider"), opsPlanArgs{})
	wantError(t, e, "")
	_, e = planOperations(w, opsPlanArgs{})
	wantError(t, e, "没有服务")
	setupOps(s)
	x, a, e := w.trusted("")
	must(t, e)
	plan := func(req opsPlanArgs) (scope, error) { sc, _, e := w.planScope(req, x, a); return sc, e }
	normal := opsPlanArgs{}
	_, e = plan(normal)
	wantError(t, e, "先生成")
	brokenRecord(t, w, previewFile, func() error { _, e := plan(normal); return e })
	s.refresh()
	state, e := w.preview()
	must(t, e)
	if state.Current == nil {
		t.Fatal("missing preview")
	}
	file := s.preview("web", "main.txt")
	original := content(t, file)
	write(t, file, "editing")
	_, e = plan(normal)
	wantError(t, e, "PREVIEW_MODIFIED")
	write(t, file, original)
	must(t, w.save(previewFile, previewState{Candidate: &version{ID: "fake"}}))
	_, e = plan(normal)
	wantError(t, e, "预览输入异常")
	must(t, w.save(previewFile, state))
	for _, name := range []string{acceptanceFile, endpointsFile} {
		brokenRecord(t, w, name, func() error { _, e := plan(normal); return e })
	}
	_, e = plan(opsPlanArgs{Restart: []string{"unknown"}})
	wantError(t, e, "未知的重启服务")
	write(t, s.file("scenario"), "probe fails")
	_, e = plan(normal)
	wantError(t, e, "执行失败")
	write(t, s.file("scenario"), "")
	sc, e := plan(normal)
	must(t, e)
	if !sc.Jobs["web"].Build || !slices.Equal(sc.Prompts, []string{"server"}) {
		t.Fatal(sc)
	}
	brokenRecord(t, w, buildFile("web", sc.Jobs["web"].Revision), func() error { _, e := plan(normal); return e })
	svc := x.Services["web"]
	svc.Build = []string{"none"}
	x.Services["web"] = svc
	_, e = plan(normal)
	wantError(t, e, "缺少候选版本")
	svc.Build = []string{"web"}
	delete(svc.Actions, "start")
	delete(svc.Actions, "build")
	x.Services["web"] = svc
	sc, e = plan(normal)
	must(t, e)
	if len(sc.Blocked) != 2 {
		t.Fatal(sc)
	}
	write(t, s.file("scenario"), "occupied")
	sc, e = plan(opsPlanArgs{Stop: true})
	must(t, e)
	if len(sc.Blocked) != 2 || sc.Jobs["web"].Action != "stop" {
		t.Fatal("stopping unowned or occupied instance", sc)
	}
	write(t, s.file("scenario"), "")
	write(t, s.file("version-web"), "old")
	svc.Update = "hot_reload"
	svc.Actions["reload"] = svc.Actions["deploy"]
	x.Services["web"] = svc
	sc, e = plan(normal)
	must(t, e)
	if sc.Jobs["web"].Action != "reload" || sc.Jobs["web"].Build {
		t.Fatal(sc)
	}
	sc, e = plan(opsPlanArgs{Restart: []string{"web"}})
	must(t, e)
	if sc.Jobs["web"].Action != "deploy" {
		t.Fatal("explicit restart ignored")
	}
	svc.Update = "reuse"
	x.Services["web"] = svc
	must(t, os.Remove(s.file("version-web")))
	sc, e = plan(normal)
	must(t, e)
	if len(sc.Blocked) != 1 || sc.Jobs["web"].Action != "reuse" {
		t.Fatal(sc)
	}
	sc, e = plan(opsPlanArgs{Stop: true})
	must(t, e)
	if len(sc.Blocked) > 0 || len(sc.Prompts) > 0 || sc.Jobs["web"].Action != "reuse" {
		t.Fatal(sc)
	}
}

func TestRuntimeProof(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	v := &version{ID: "sample"}
	_, e := w.verifiedRuntime("missing", v)
	wantError(t, e, "missing")
	brokenRecord(t, w, endpointsFile, func() error { _, e := w.verifiedRuntime("local", v); return e })
	r := runtimeStatus{Profile: "local", Version: v.ID, Services: map[string]serviceStatus{"web": {}}}
	must(t, w.save(endpointsFile, r))
	_, e = w.verifiedRuntime("local", v)
	wantError(t, e, "存在运行中的服务")
	must(t, os.Remove(s.file(meta+"/"+endpointsFile)))
	setupOps(s)
	_, e = w.verifiedRuntime("local", v)
	wantError(t, e, "endpoints")
	must(t, w.save(endpointsFile, r))
	_, e = w.verifiedRuntime("local", &version{ID: "another"})
	wantError(t, e, "不符")
	brokenRecord(t, w, "services.yaml", func() error { _, e := w.verifiedRuntime("local", v); return e })
	_, e = w.verifiedRuntime("local", v)
	wantError(t, e, "配置已变化")
	x, e := w.spec("")
	must(t, e)
	r.Config = x.Hash
	must(t, w.save(endpointsFile, r))
	_, e = w.verifiedRuntime("local", v)
	wantError(t, e, "未就绪")
}
