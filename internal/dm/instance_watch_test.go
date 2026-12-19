package dm

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInstanceSubscriptionChanges(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	a := instanceTarget("one", "1")
	a.Watch = true
	write(t, filepath.Join(s.tree("1", "web"), "node_modules", "ignore.txt"), "skip")
	once, e := watchPreview(w, watchArgs{Once: true})
	must(t, e)
	if once.(watcherState).Status != "idle" || exists(s.file(meta+"/"+previewFile)) {
		t.Fatal("unsolicited preview")
	}
	brokenRecord(t, w, selectionFile, func() error { _, e := watchPreview(w, watchArgs{Once: true}); return e })
	t.Run("missing selection", func(t *testing.T) {
		path := s.file(meta + "/" + selectionFile)
		data := content(t, path)
		defer write(t, path, data)
		must(t, w.save(selectionFile, selection{Tasks: []entry{{ID: "missing", Enabled: true}}}))
		_, e := w.watchSources(nil)
		wantError(t, e, "")
	})
	applyTargets(s, "start", a)
	live, e := w.instances()
	must(t, e)
	r := live["one"]
	spec, e := w.spec("local")
	must(t, e)
	task := filepath.Join(s.tree("1", "web"), "main.txt")
	write(t, task, "edited")
	state := watcherState{Instances: map[string]string{"one": "unchanged"}}
	must(t, w.watchInstances(live, &state, map[string]bool{"worktrees/tasks/another/web": true}))
	if state.Instances["one"] != "unchanged" || content(t, s.file("observed-one-web")) == "edited" {
		t.Fatal("refreshed unrelated instance")
	}
	must(t, w.save("local/trust/local.yaml", trust{Hash: spec.Hash}))
	must(t, w.watchInstances(live, &state, map[string]bool{"worktrees/tasks/1/web": true}))
	if state.Instances["one"] != "review" {
		t.Fatal(state)
	}
	approveProfile(t, w, "local", true)
	write(t, s.file("scenario-one"), "wrong port")
	_, e = w.updateInstance(r)
	wantError(t, e, "端口")
	must(t, os.Remove(s.file("scenario-one")))
	write(t, s.file("running-one-web"), "unknown")
	action, e := w.updateInstance(r)
	must(t, e)
	if action != "review" {
		t.Fatal(action)
	}
	r.Run.Code.Input.Tasks[0].ID = "../outside"
	_, e = w.watchSources(live)
	wantError(t, e, "无效")
}

func TestInstanceRunningWatcher(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	a := instanceTarget("a", "1")
	a.Watch = true
	p := filepath.Join(s.tree("1", "web"), "main.txt")
	applyTargets(s, "start", a)
	// A second workspace object is used so that watcher config updates
	// cannot race the caller's state in the same process.
	watcher := s.workspace("ops")
	stopped := make(chan error, 1)
	go func() { _, e := watchPreview(watcher, watchArgs{Delay: 150, Poll: 2}); stopped <- e }()
	var state watcherState
	wait := func(condition func() bool) {
		t.Helper()
		for start := time.Now(); time.Since(start) < 70*time.Second; {
			if w.read("state/watcher.yaml", &state) == nil && state.ID != "" && state.Status != "retry" && condition() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("watch state %+v", state)
	}
	defer func() {
		if state.ID != "" {
			_, _ = stopWatch(w, byID{ID: state.ID})
		}
		select {
		case err := <-stopped:
			must(t, err)
		case <-time.After(20 * time.Second):
			t.Error("watcher not stopped")
		}
	}()
	wait(func() bool { return state.Instances["a"] == "unchanged" })
	before := state.At
	write(t, filepath.Join(s.tree("1", "web"), ".env"), "ignored")
	write(t, p, "live")
	wait(func() bool {
		b, _ := os.ReadFile(s.file("observed-a-web"))
		return state.At != before && string(b) == "live"
	})
	// Simulate a stop published by another authorized session. Check the
	// existing watcher unsubscribes without revisiting a global selection.
	live, e := w.instances()
	must(t, e)
	r := live["a"]
	r.Version = ""
	live["a"] = r
	must(t, w.save(instancesFile, live))
	wait(func() bool { return state.Status == "idle" })
	before = state.At
	wait(func() bool { return state.At != before })
}

func TestInstanceReadOnlyResolution(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	s.create("2", "web")
	all := runTarget{Source: runSource{Kind: "all"}}
	one := instanceTarget("one", "1")
	ready := func(a runTarget) string {
		t.Helper()
		c, err := resolveOperations(w, opsPlanArgs{Targets: []runTarget{a}})
		must(t, err)
		return c.(runChoices).State
	}
	for _, a := range []runTarget{
		instanceTarget("x", "missing"), {ID: "x", Profile: "missing", Source: one.Source},
		{ID: "x", Services: []string{"missing"}, Source: one.Source},
		{ID: "x", Source: runSource{Kind: "saved", Version: "unknown"}},
	} {
		if ready(a) != "blocked" {
			t.Fatal(a)
		}
		_, err := w.planInstances(opsPlanArgs{Targets: []runTarget{a}})
		wantError(t, err, "")
	}
	one.Fixed = true
	one.Watch = true
	_, e := w.planInstances(opsPlanArgs{Targets: []runTarget{one}})
	wantError(t, e, "监听")
	one.Watch = false
	w.Config.Preview.Uncommitted = false
	targets, e := w.resolveTargets(opsPlanArgs{Targets: []runTarget{all}}, nil)
	must(t, e)
	if targets[0].Source.Content != "head" {
		t.Fatal("ignored default")
	}
	item := s.task("2")
	item.State = "closed"
	must(t, item.save(w))
	original := s.tree("1", "web")
	must(t, os.Rename(original, original+".offline"))
	choices, e := w.choices()
	must(t, e)
	if len(choices.Tasks) != 1 || len(choices.Tasks[0].Unavailable) != 1 || ready(one) != "blocked" {
		t.Fatal("unavailable worktree")
	}
	must(t, os.Rename(original+".offline", original))
	corrupt := func(t *testing.T) {
		corruptRecord(t, w, "tasks/1/task.yaml")
		_, e := w.choices()
		wantError(t, e, "")
		_, e = w.resolveTargets(opsPlanArgs{Targets: []runTarget{all}}, nil)
		wantError(t, e, "")
	}
	t.Run("broken task", corrupt)
	if exists(s.file(meta + "/state/previews")) {
		t.Fatal("resolution generated versions")
	}
	applyTargets(s, "start", one)
	assertField(t, s.ok("ops", "ops resolve", Object{"action": "stop", "targets": []runTarget{{ID: "one"}}}), "state", "ready")
	live, e := w.instances()
	must(t, e)
	v := live["one"].Version
	_, e = w.savedSource(runSource{Kind: "saved", Version: v}, map[string]bool{"missing": true})
	wantError(t, e, "缺少")
	_, e = w.selectVersion(opsPlanArgs{}, opsSpec{}, &scope{})
	wantError(t, e, "独立实例")
	live["one"].Run.Claims = nil
	_, _, _, e = w.prepareInstance(one, false, false, live, "")
	wantError(t, e, "资源")
	configureInstance(t, w, []string{"web"}, []resourceUse{{"sso", "different", "exclusive", ""}}, 0)
	_, e = w.planInstances(opsPlanArgs{Targets: []runTarget{one}})
	wantError(t, e, "配置")
	must(t, w.save("operations/profiles/empty.yaml", Object{"services": Object{}}))
	one.Profile = "empty"
	if ready(one) != "blocked" {
		t.Fatal("unconfigured profile")
	}
	_, _, _, e = w.prepareInstance(one, false, false, live, "")
	wantError(t, e, "工作区服务")
	one.ID = "another"
	if ready(one) != "blocked" {
		t.Fatal("empty profile")
	}
	svc := opsSpec{Placements: map[string]placement{"db": {Source: "existing"}}, Order: []string{"db"}}
	_, e = limitServices(&svc, nil)
	wantError(t, e, "resources")
}
