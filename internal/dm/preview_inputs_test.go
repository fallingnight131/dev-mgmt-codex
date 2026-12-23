package dm

import (
	"path/filepath"
	"strings"
	"testing"
)

func legacySettings(s sandbox) string {
	s.t.Helper()
	file := s.file(meta + "/workspace.yaml")
	legacy := strings.NewReplacer("preview:\n", "preview:\n  auto_include_new_tasks: true\n  auto_refresh: true\n", "environment: instance", "environment: preview", "git:\n", "git:\n  personal_branch: local/{alias}\n")
	v := legacy.Replace(content(s.t, file))
	write(s.t, file, v)
	return v
}

func TestNoAutoSelection(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	old := legacySettings(s)
	legacy := s.file(meta + "/operations/preview.yaml")
	write(t, legacy, "tasks: [invalid\n")
	s.create("1", "web")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "changed")
	for _, cmd := range []string{"preview select", "preview refresh"} {
		s.fail("ops", cmd, nil)
	}
	if got := s.ok("ops", "preview watch", Object{"once": true}); got["status"] != "idle" {
		t.Fatal(got)
	}
	s.ok("lead", "status", nil)
	if exists(s.file("worktrees/preview")) || exists(s.file(meta+"/"+previewFile)) || exists(s.file("worktrees/integration/release")) || content(t, legacy) != "tasks: [invalid\n" || content(t, s.file(meta+"/workspace.yaml")) != old {
		t.Fatal("legacy aggregation ran")
	}
	s.files("web", "1")
	s.create("2", "web")
	write(t, filepath.Join(s.tree("2", "web"), "new.txt"), "unrelated")
	applyTargets(s, "update", runTarget{ID: "release"})
	if exists(s.preview("web", "new.txt")) || content(t, legacy) != "tasks: [invalid\n" {
		t.Fatal("enrolled unrelated worktree")
	}
}

func TestPreviewDependencyPropagation(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	for _, id := range []string{"1", "2"} {
		s.create(id, "web")
	}
	w := s.workspace("ops")
	v, e := w.task("2")
	must(t, e)
	v.Depends = []string{"1"}
	must(t, w.save("tasks/2/task.yaml", v))
	need := map[string]bool{"web": true}
	_, _, e = w.expandInputs(instanceTarget("release", "2").Source, need)
	wantError(t, e, "依赖")
	_, ids, e := w.expandInputs(instanceTarget("release", "2", "1").Source, need)
	must(t, e)
	if strings.Join(ids, "/") != "1/2" {
		t.Fatal(ids)
	}
	v.Depends = []string{"2"}
	must(t, w.save("tasks/2/task.yaml", v))
	_, _, e = w.expandInputs(instanceTarget("release", "2").Source, need)
	wantError(t, e, "环")
}

func TestPreviewPreparationFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	s.create("2", "web")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "1")
	write(t, filepath.Join(s.tree("2", "web"), "main.txt"), "2")
	w := s.workspace("ops")
	target := instanceTarget("release", "1", "2")
	target.FilesOnly = []string{"web"}
	plan := func(w *workspace) error { _, e := w.planInstances(opsPlanArgs{Targets: []runTarget{target}}); return e }
	wantError(t, plan(rejectGit(t, w, 1, "merge-tree")), "")
	wantError(t, plan(w), "组合冲突")
	target.Source.Items = target.Source.Items[:1]
	wantError(t, plan(rejectRecord(t, w, "state/previews/", 1)), errInterrupted.Error())
	if exists(s.preview("web", "main.txt")) || exists(s.file(meta+"/"+instancesFile)) {
		t.Fatal("failed preview was published")
	}
}

func TestFilePreviewInterruption(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	old := s.files("web", "1")
	w := s.workspace("ops")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "new")
	p := s.ok("ops", "ops plan", Object{"action": "update", "targets": []runTarget{{ID: "release"}}})
	s.interrupt("ops", "ops apply", Object{"id": p["id"]}, instancesFile, 1)
	d := loadPlan(t, w, loadPlan(t, w, p["id"].(string)).Results["release"])
	m, e := w.instances()
	must(t, e)
	if m["release"].Version != old.ID || content(t, s.preview("web", "main.txt")) != "new" {
		t.Fatal("missing abrupt exit")
	}
	write(t, s.preview("web", "main.txt"), "manual")
	in := instanceRecoveryArgs{ID: d.ID, Confirm: true}
	_, e = recoverInstances(w, in)
	wantError(t, e, "PREVIEW_MODIFIED")
	if content(t, s.preview("web", "main.txt")) != "manual" {
		t.Fatal("overwrote user edit")
	}
	write(t, s.preview("web", "main.txt"), "new")
	_, e = recoverInstances(w, in)
	must(t, e)
	m, e = w.instances()
	must(t, e)
	if m["release"].Version != d.Scope.Version || m["release"].Previous != old.ID {
		t.Fatal("lost recovery receipt")
	}
}
func TestFilePreviewScope(t *testing.T) {
	spec := opsSpec{}
	for _, target := range []runTarget{
		{FilesOnly: []string{"a"}, Watch: true, Fixed: true},
		{FilesOnly: []string{"a"}, Services: []string{"web"}, Fixed: true},
		{FilesOnly: []string{"a", "a"}, Fixed: true},
		{FilesOnly: []string{"../escape"}, Fixed: true},
	} {
		_, e := spec.inputsFor(target)
		wantError(t, e, "")
	}
	spec.Order = []string{"web"}
	_, e := spec.inputsFor(runTarget{FilesOnly: []string{"a"}, Fixed: true})
	wantError(t, e, "files_only")
}
