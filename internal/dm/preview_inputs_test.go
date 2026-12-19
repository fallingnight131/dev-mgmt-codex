package dm

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestPreviewSelectionProtection(t *testing.T) {
	s, w, _ := disputeFixture(t)
	cfg := selection{Tasks: []entry{{ID: "a", Enabled: true}, {ID: "b", Enabled: true}, {ID: "free", Enabled: true}}}
	must(t, w.save(selectionFile, cfg))
	next := selectArgs{Tasks: []string{"a", "b"}, Confirm: true}
	_, e := selectPreview(s.workspace("ops"), next)
	wantError(t, e, "职责")
	for _, bad := range []selectArgs{{}, {Confirm: true}, {Tasks: []string{"a", "a"}, Confirm: true}} {
		_, e = selectPreview(w, bad)
		wantError(t, e, "")
	}
	brokenRecord(t, w, selectionFile, func() error { _, e := selectPreview(w, next); return e })
	brokenRecord(t, w, "tasks/a/task.yaml", func() error { _, e := selectPreview(w, next); return e })
	a := s.task("a")
	a.State = "closing"
	must(t, a.save(w))
	_, e = selectPreview(w, next)
	wantError(t, e, "无法参与")
	a.State = "developing"
	a.Depends = []string{"absent"}
	must(t, a.save(w))
	_, e = selectPreview(w, next)
	wantError(t, e, "")
	a.Depends = []string{"b"}
	must(t, a.save(w))
	_, e = selectPreview(w, selectArgs{Tasks: []string{"a"}, Confirm: true})
	wantError(t, e, "依赖")
	_, e = selectPreview(rejectRecord(t, w, selectionFile, 1), next)
	wantError(t, e, errInterrupted.Error())
	orig, e := w.selected()
	must(t, e)
	if !slices.Equal(orig.Tasks, cfg.Tasks) {
		t.Fatal("invalid selection replaced existing choices")
	}
	_, e = selectPreview(w, next)
	must(t, e)
	_, e = refreshPreview(s.workspace("unknown"), refreshArgs{})
	wantError(t, e, "职责")
	_, e = refreshPreview(w, refreshArgs{Tasks: []string{}})
	wantError(t, e, "OPERATIONS_REQUIRED")
	_, e = refreshPreview(s.workspace("ops"), refreshArgs{Tasks: []string{}})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	for _, p := range []string{previewFile, acceptanceFile, identityFile, "repositories.yaml", selectionFile, "state/conflicts/case-bad.yaml", endpointsFile} {
		brokenRecord(t, w, p, func() error { _, e := w.refresh(refreshArgs{Tasks: []string{}}); return e })
	}
	for id, r := range map[string]repository{"../id": {Path: "missing"}, "valid": {Path: "missing"}} {
		must(t, w.save("repositories.yaml", catalog{Repos: map[string]repository{id: r}}))
		_, e = w.refresh(refreshArgs{})
		wantError(t, e, "")
	}
}

func TestPreviewDependencyPropagation(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	useLegacySelection(s)
	s.create("1", "web")
	s.create("2", "web")
	w := s.workspace("ops")
	bad := *w
	bad.Config.Git.Template = "main"
	_, e := bad.refresh(refreshArgs{})
	wantError(t, e, "个人主干")
	for _, id := range []string{"1", "2"} {
		write(t, filepath.Join(s.tree(id, "web"), id+".txt"), id)
	}
	a, b := s.task("1"), s.task("2")
	b.Depends = []string{"1"}
	must(t, b.save(w))
	blocked := map[string]string{}
	c, e := w.inputs(refreshArgs{}, blocked)
	must(t, e)
	if len(c.Tasks) != 2 || len(blocked) != 0 {
		t.Fatal("missing ready prerequisites", blocked)
	}
	_, e = w.inputs(refreshArgs{Tasks: []string{"1", "1"}}, map[string]string{})
	wantError(t, e, "重复")
	a.State = "paused"
	must(t, a.save(w))
	c, e = w.inputs(refreshArgs{}, blocked)
	must(t, e)
	if len(c.Tasks) != 0 || blocked["1"] != "paused" || blocked["2"] != "等待依赖 1" {
		t.Fatal("included blocked dependency", blocked)
	}
	b.Depends = []string{"absent"}
	must(t, b.save(w))
	_, e = w.inputs(refreshArgs{}, map[string]string{})
	wantError(t, e, "")
	b.Depends = nil
	b.Repos["web"].Base = "release"
	must(t, b.save(w))
	blocked = map[string]string{}
	c, e = w.inputs(refreshArgs{}, blocked)
	must(t, e)
	if len(c.Tasks) != 0 || blocked["2"] != "需要基线 release" {
		t.Fatal("mixed baselines", blocked)
	}
}

func TestPreviewPreparationFailures(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	c, e := w.inputs(refreshArgs{}, map[string]string{})
	must(t, e)
	base := c.Bases["web"].SHA
	c.Tasks = []inputTask{{ID: "1", Repos: map[string]snapshot{"web": {Commit: base}}}}
	v, _, e := w.compose(c)
	must(t, e)
	prior := "state/previews/" + v.ID + ".yaml"
	brokenRecord(t, w, prior, func() error { _, _, e := w.compose(c); return e })
	brokenRecord(t, w, identityFile, func() error { _, _, e := w.compose(c); return e })
	v.Heads = nil
	must(t, w.save(prior, v))
	_, _, e = w.compose(c)
	wantError(t, e, "不匹配")
	_, _, e = w.compose(composition{Bases: map[string]target{"missing": {SHA: base}}})
	wantError(t, e, "未登记")
	changeCommit(t, s.file("repos/web"), "main.txt", "delta")
	sha := gitTest(t, s.file("repos/web"), "rev-parse", "HEAD")
	c.Tasks[0].Repos["web"] = snapshot{Commit: sha}
	for _, cmd := range [][]string{{"rev-parse", "--quiet", "--verify", "--end-of-options", "refs/dev-mgmt/empty-base^{commit}"}, {"merge-tree"}, {"commit-tree"}} {
		_, _, e = rejectGit(t, w, 1, cmd...).compose(c)
		wantError(t, e, errInterrupted.Error())
	}
	for _, broken := range []*workspace{rejectGit(t, w, 1, "update-ref"), rejectRecord(t, w, "state/previews/", 1)} {
		_, e = broken.refresh(refreshArgs{Prepare: true})
		wantError(t, e, errInterrupted.Error())
	}
	if exists(s.file(meta + "/" + previewFile)) {
		t.Fatal("published an incomplete candidate")
	}
	_, e = rejectRecord(t, w, "state/preview-transition.yaml", 1).refresh(refreshArgs{})
	wantError(t, e, errInterrupted.Error())
	if got := gitTest(t, s.file("repos/web"), "rev-parse", "HEAD"); got != sha {
		t.Fatal("changed original repository")
	}
}

func TestPreviewConflictDependencies(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	useLegacySelection(s)
	w := s.workspace("ops")
	s.create("1", "web")
	s.create("2", "web")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "one")
	write(t, filepath.Join(s.tree("2", "web"), "main.txt"), "two")
	_, e := rejectRecord(t, w, "state/conflicts/", 1).refresh(refreshArgs{})
	wantError(t, e, errInterrupted.Error())
	_, e = rejectGit(t, w, 1, "merge-tree").refresh(refreshArgs{})
	wantError(t, e, errInterrupted.Error())
	old, e := w.refresh(refreshArgs{Tasks: []string{"1"}})
	must(t, e)
	if old.Current == nil {
		t.Fatal("missing prior preview")
	}
	x, e := w.refresh(refreshArgs{})
	must(t, e)
	if x.Status != "fallback" || len(x.Conflicts) != 1 || x.Current.ID != old.Current.ID || content(t, s.preview("web", "main.txt")) != "one" {
		t.Fatal("failed to preserve running preview")
	}
	c := composition{Tasks: []inputTask{{ID: "child", Depends: []string{"1"}}, {ID: "1", Depends: []string{"2"}}, {ID: "2"}}}
	failed := collision{Repo: "web", Task: "2"}
	blocked := map[string]string{}
	retry, changed, e := w.retryComposition(c, &failed, nil, blocked)
	must(t, e)
	if !changed || len(retry.Tasks) != 0 || len(blocked) != 3 {
		t.Fatal("dependent tasks escaped fallback")
	}
	running := &version{Input: c}
	c.Tasks[1].Repos = map[string]snapshot{"web": {Commit: "missing"}}
	_, _, e = w.retryComposition(c, &failed, running, map[string]string{})
	wantError(t, e, "diff")
	brokenRecord(t, w, "repositories.yaml", func() error { _, _, e := w.retryComposition(c, &failed, running, map[string]string{}); return e })
}
