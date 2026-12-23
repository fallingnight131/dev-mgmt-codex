package dm

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotationInvalidRecords(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	r := s.prepareAssigned("ops", "successor", true)
	ref := rotationRef{ID: r["id"].(string), Revision: 2, Confirm: true}
	var input prepareArgs
	data, e := json.Marshal(handoverInput("lead", false))
	must(t, e)
	must(t, decode(data, &input))
	// Simulate an incomplete file after a crash. Neither the role nor the
	// next phase may be guessed if an essential record is unreadable.
	corrupt := func(name string, check func()) {
		t.Helper()
		file := s.file(meta + "/" + name)
		existing := exists(file)
		var before string
		if existing {
			before = content(t, file)
		}
		write(t, file, "[")
		check()
		if existing {
			write(t, file, before)
		} else {
			must(t, os.Remove(file))
		}
	}
	corrupt(sessionsFile, func() {
		_, e := w.managedSession("")
		wantError(t, e, "")
		wantError(t, w.runtimeOwner(), "")
		wantError(t, w.rotationStatus(Object{}), "")
		s.fail("lead", "rotation show", nil)
		s.fail("lead", "rotation cancel", refInput(r))
		s.fail("lead", "rotation prepare", handoverInput("lead", true))
	})
	corrupt(rotationsFile, func() {
		wantError(t, w.rotationStatus(Object{}), "")
		_, e := prepareRotation(w, input)
		wantError(t, e, "")
		_, e = checkRotation(w, rotationCheck{})
		wantError(t, e, "")
		_, e = routeOperations(w, opsRouteArgs{Request: "启动"})
		wantError(t, e, "")
		_, e = recoverRotation(w, ref)
		wantError(t, e, "")
		s.fail("lead", "rotation show", nil)
		s.fail("lead", "memory read", nil)
		write(t, s.file(meta+"/"+rotationsFile), "broken: null\n")
		s.refused("lead", "rotation show", nil, "异常")
	})
	corrupt(usageFile, func() {
		wantError(t, w.rotationStatus(Object{}), "")
		s.fail("lead", "rotation check", nil)
		s.fail("lead", "rotation defer", Object{"choice": "stage", "confirm": true})
	})
	_, err := checkRotation(rejectRecord(t, w, usageFile, 1), rotationCheck{Turns: samples(1, 3)})
	if !errors.Is(err, errInterrupted) {
		t.Fatal(err)
	}
	assertField(t, s.ok("lead", "rotation check", nil)["usage"].(Object), "turns", float64(0))
	s.fail("successor", "rotation archive", mapsWith(archiveInput(r, "plan"), "confirm", false))
	for _, name := range []string{acceptanceFile, instancesFile, "state/conflicts/case-corrupt.yaml", "state/operations/deployments", "local/experiments", "state/operations/deployments/ops.yaml", memoryFile,
		"local/experiments/demo/web.yaml", "tasks/broken/task.yaml"} {
		corrupt(name, func() {
			_, e := w.rotationScene(session{ID: "ops", Role: "operations"})
			if e == nil {
				t.Fatalf("ignored invalid handover state %s", name)
			}
		})
	}
	write(t, s.file(meta+"/state/operations/deployments/README"), "unrelated")
	af := s.file(meta + "/" + acceptanceFile)
	before := []byte(nil)
	if exists(af) {
		before = []byte(content(t, af))
	}
	write(t, s.file(meta+"/"+acceptanceFile), "active: {id: group}\n")
	s.refused("successor", "rotation accept", acceptInput(r), "验收")
	if before != nil {
		write(t, af, string(before))
	} else {
		must(t, os.Remove(af))
	}
	r = s.ok("successor", "rotation accept", acceptInput(r))
	corrupt(r["note"].(string), func() { s.refused("successor", "rotation archive", archiveInput(r, "plan"), "交接文档") })
	s.ok("successor", "rotation archive", archiveInput(r, "keep"))
	_, e = w.rotationEntries("../outside")
	wantError(t, e, "")
}

func TestRotationHandoverNeverOverwrites(t *testing.T) {
	s := lab(t)
	first, next, dst := s.file(".handover-first"), s.file(".handover-next"), s.file("0001.md")
	write(t, first, "published")
	write(t, next, "concurrent")
	must(t, publishHandover(first, dst))
	if exists(first) {
		// A mount using the link fallback still has the staging name.
		must(t, os.Remove(first))
	}
	if err := publishHandover(next, dst); err == nil || content(t, dst) != "published" || content(t, next) != "concurrent" {
		t.Fatal("handover publication replaced an existing file")
	}
}

func TestRotationHandoverFiles(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	a := handoverInput("", true)
	a["note"].(Object)["progress"] = strings.Repeat("x", 257<<10)
	s.refused("lead", "rotation prepare", a, "精简")
	write(t, s.file(meta+"/handovers"), "preserve")
	s.fail("lead", "rotation prepare", handoverInput("", true))
	if content(t, s.file(meta+"/handovers")) != "preserve" {
		t.Fatal("overwrote user data")
	}
	invalid := &rotation{Source: session{Role: "../escape"}, Note: "handovers/../escape/0001.md"}
	wantError(t, w.writeHandover(invalid, handoverNote{}, rotationScene{}), "")
	wantError(t, w.verifyNote(invalid), "")
	invalid.Source.Role = "primary"
	invalid.Note = "handovers/primary/.git"
	wantError(t, w.verifyNote(invalid), "")
	// An interrupted receipt must not clobber a previous note.
	must(t, os.Remove(s.file(meta+"/handovers")))
	_, e := w.rotationScene(session{ID: "lead", Role: "primary"})
	must(t, e)
	config := s.file(meta + "/conventions.yaml")
	if exists(config) {
		must(t, os.Remove(config))
	}
	r := s.ok("lead", "rotation prepare", handoverInput("", false))
	assertField(t, r, "note", "handovers/primary/0001.md")
	s.ok("lead", "rotation cancel", refInput(r))
	must(t, os.Mkdir(config, 0700))
	s.fail("lead", "rotation prepare", handoverInput("", false))
}

func TestRotationScopedMemory(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1001", "web")
	s.ok("lead", "task create", Object{"id": "1002", "title": "another", "non_code": true, "confirm": true})
	evidence := s.file("docs/version.md")
	write(t, evidence, "v1")
	for _, row := range []struct{ id, scope, state string }{
		{"unrelated-task", "task/1002", "active"}, {"unrelated-repo", "repo/api", "active"}, {"retired", "project", "archived"},
		{"local-task", "task/1001", "pending"}, {"local-repo", "repo/web", "active"}, {"old", "project", "active"}} {
		fact := Object{"id": row.id, "topic": row.id, "text": "演练", "evidence": "核实项目文件", "kind": "technical", "scope": row.scope, "source": "项目"}
		if row.id == "old" {
			fact["files"] = []string{"docs/version.md"}
		}
		s.ok("lead", "memory put", Object{"fact": fact, "state": row.state})
	}
	write(t, evidence, "v2")
	w := s.workspace("lead")
	x, e := w.managedSession("dev-1001")
	must(t, e)
	_, e = rejectRecord(t, w, memoryFile, 1).rotationScene(x)
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	r := s.ok("lead", "rotation prepare", handoverInput("dev-1001", false))
	body := content(t, s.file(meta+"/"+r["note"].(string)))
	for _, item := range []string{"local-task @1 (pending", "local-repo @1 (active", "old @2 (stale", "memory/pending/old.yaml"} {
		if !strings.Contains(body, item) {
			t.Fatalf("missing %s in %s", item, body)
		}
	}
	if strings.Contains(body, "unrelated-") || strings.Contains(body, "retired") {
		t.Fatal(body)
	}
}

func TestRotationWriterBoundaries(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1001", "web")
	w := s.workspace("lead")
	source, e := w.managedSession("dev-1001")
	must(t, e)
	r := &rotation{Source: source, Next: "new", Owned: []string{"web"}}
	r.Source.Task = "absent"
	_, e = w.rotationScene(r.Source)
	wantError(t, e, "")
	wantError(t, w.switchTask(r), "")
	wantError(t, w.promptSafety(r.Source), "")
	r.Source = source
	task := s.task("1001")
	row := task.Repos["web"]
	original := task.State
	bad := func() {
		t.Helper()
		must(t, task.save(w))
		if _, e := w.rotationScene(source); e == nil {
			t.Fatal("unsafe task passed scene verification")
		}
		if task.State == "closing" || row.Retired || row.Worktree == "elsewhere" {
			wantError(t, w.promptSafety(source), "")
		}
	}
	task.State = "closing"
	bad()
	task.State = original
	row.Retired = true
	bad()
	wantError(t, w.switchTask(r), "写入者")
	row.Retired = false
	path := row.Worktree
	row.Worktree = "elsewhere"
	bad()
	wantError(t, w.switchTask(r), "路径")
	row.Worktree = path
	rec := s.file(meta + "/" + recoveryName("1001", "web"))
	write(t, rec, "[")
	wantError(t, w.promptSafety(source), "")
	bad()
	write(t, rec, "phase: verified\n")
	tree := s.tree("1001", "web")
	live := filepath.Join(gitTest(t, tree, "rev-parse", "--absolute-git-dir"), "index.lock")
	write(t, live, "held")
	assertField(t, s.ok("dev-1001", "rotation check", Object{"manual": true}), "prompt", false)
	wantError(t, w.switchTask(r), "Git")
	must(t, os.Remove(live))
	private := filepath.Join(tree, ".env")
	write(t, private, "private")
	bad()
	must(t, os.Remove(private))
	must(t, w.promptSafety(source))
	row.Parked = "parked"
	must(t, task.save(w))
	scene, e := w.rotationScene(source)
	must(t, e)
	if len(scene.Owned) != 1 || len(scene.Trees) != 0 {
		t.Fatal(scene)
	}
	must(t, w.switchTask(r))
	if s.task("1001").Repos["web"].Owner != "new" {
		t.Fatal("parked owner unchanged")
	}
	blank := t.TempDir()
	gitTest(t, blank, "init", "-q", "-b", "main")
	_, e = rotationTree(at(blank))
	wantError(t, e, "")
}

func TestRotationMissingExperiments(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("lead")
	r := &rotation{Source: session{ID: "lead", Role: "primary"}, Next: "next", Experiments: []experiment{{}}}
	wantError(t, w.switchExperiments(r), "范围")
	item := experiment{ID: "lab", Repo: "web", Owner: "lead", State: "active", Worktree: "worktrees/experiments/lab/web"}
	r.Experiments[0] = item
	wantError(t, w.switchExperiments(r), "")
	for _, repo := range []string{"absent", "web"} {
		x := item
		x.Repo = repo
		x.Worktree = "worktrees/experiments/lab/" + repo
		name := "local/experiments/lab/" + repo + ".yaml"
		must(t, w.save(name, x))
		_, e := w.rotationScene(r.Source)
		wantError(t, e, "")
		x.Owner = "next"
		must(t, w.save(name, x))
	}
	must(t, w.switchExperiments(r))
}

func TestRotationDesktopRecovery(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	s.ok("lead", "init sessions", Object{"primary": "lead", "desktop": Object{"title": "rename", "operations": "bind", "history": "keep", "inventory": []string{}}, "observed_title": primaryTitle, "receipt": "已核实", "confirm": true})
	r := s.prepareAssigned("lead", "next", false)
	file := s.file(meta + "/" + desktopFile)
	original := content(t, file)
	write(t, file, "[")
	s.fail("next", "rotation accept", acceptInput(r))
	r = s.rotation("next", r)
	assertField(t, r, "stage", "switching")
	w := s.workspace("ops")
	if w.lifecycle(lifecycleEvent{Event: "Stop", Turn: "other"}) != "" || exists(s.file(meta+"/"+usageFile)) {
		t.Fatal("mutated during recovery")
	}
	write(t, file, original)
	s.ok("next", "rotation recover", refInput(r))
	d, e := w.desktopRecord()
	must(t, e)
	if d.Primary != "next" || d.Plan.Title != "keep" {
		t.Fatal(d)
	}
}
