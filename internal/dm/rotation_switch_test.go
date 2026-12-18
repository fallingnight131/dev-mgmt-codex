package dm

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testAccept(t *testing.T, a Object) acceptArgs {
	t.Helper()
	data, e := json.Marshal(a)
	must(t, e)
	var request acceptArgs
	must(t, decode(data, &request))
	return request
}

func TestRotationCrossRepo(t *testing.T) {
	s := lab(t)
	setupRepos(s, "api", "web", "docs")
	s.create("1001", "api", "web", "docs")
	s.bind("other", "1001")
	s.ok("lead", "task handoff", Object{"id": "1001", "revision": s.task("1001").Rev, "owners": Object{"docs": "other"}, "confirm": true})
	api, web := s.tree("1001", "api"), s.tree("1001", "web")
	main := filepath.Join(api, "main.txt")
	write(t, main, "staged\n")
	gitTest(t, api, "add", "main.txt")
	write(t, main, "work in progress\n")
	write(t, filepath.Join(web, "extra"), "draft")
	write(t, filepath.Join(web, "local.ignored"), "private")
	w := s.workspace("lead")
	recoveryFile := recoveryName("1001", "web")
	must(t, w.save(recoveryFile, recovery{Phase: "saving"}))
	a := handoverInput("dev-1001", true)
	s.refused("lead", "rotation prepare", a, "恢复")
	must(t, w.save(recoveryFile, recovery{Phase: "verified"}))
	dir := gitTest(t, api, "rev-parse", "--absolute-git-dir")
	lock := filepath.Join(dir, "index.lock")
	write(t, lock, "held")
	s.refused("dev-1001", "rotation prepare", a, "Git")
	must(t, os.Remove(lock))
	r := s.prepareAssigned("dev-1001", "replacement", true)
	assertField(t, r, "note", "handovers/tasks/1001/development/0001.md")
	s.fail("dev-1001", "task attached", Object{"id": "1001", "repo": "web", "managed": false, "path": web})
	s.fail("lead", "task handoff", Object{"id": "1001", "confirm": true})
	for _, paths := range [][]string{{}, {api, api}, {api, "relative"}, {api, s.tree("1001", "docs")}} {
		s.fail("replacement", "rotation accept", acceptInput(r, paths...))
	}
	got := acceptInput(r, api, web)
	got["trees"].([]Object)[0]["managed"] = true
	s.fail("replacement", "rotation accept", got)
	write(t, main, "manual edit after handoff\n")
	s.refused("replacement", "rotation accept", acceptInput(r, web, api), "STALE_HANDOVER")
	if s.task("1001").Repos["web"].Owner != "dev-1001" {
		t.Fatal("premature transfer")
	}
	a["id"], a["revision"] = r["id"], r["revision"]
	r = s.ok("dev-1001", "rotation prepare", a)
	rev := s.task("1001").Rev
	// Stop after task writes but before session rebinding, then continue.
	next := s.workspace("replacement")
	acc := testAccept(t, acceptInput(r, web, api))
	_, e := acceptRotation(rejectRecord(t, next, sessionsFile, 1), acc)
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	s.refused("replacement", "task show", Object{"id": "1001"}, "RECOVERY_REQUIRED")
	s.refused("dev-1001", "memory put", nil, "RECOVERY_REQUIRED")
	r = s.rotation("lead", r)
	assertField(t, r, "stage", "switching")
	s.fail("dev-1001", "rotation recover", refInput(r))
	r = s.ok("lead", "rotation recover", refInput(r))
	assertField(t, r, "stage", "accepted")
	current := s.task("1001")
	if current.Rev != rev+1 || current.Repos["docs"].Owner != "other" {
		t.Fatal("changed unrelated writer or repeated task save")
	}
	for _, id := range []string{"web", "api"} {
		tr := current.Repos[id]
		if tr.Owner != "replacement" || !tr.Attached || tr.Branch != "feat/1001" {
			t.Fatal(tr)
		}
	}
	if gitTest(t, api, "show", ":main.txt") != "staged" || content(t, main) != "manual edit after handoff\n" || content(t, filepath.Join(web, "local.ignored")) != "private" || content(t, filepath.Join(web, "extra")) != "draft" {
		t.Fatal("lost changes")
	}
	s.fail("dev-1001", "task attached", Object{"id": "1001", "repo": "web", "managed": false, "path": web})
	s.ok("replacement", "task attached", Object{"id": "1001", "repo": "web", "managed": false, "path": web})
	s.ok("other", "task attached", Object{"id": "1001", "repo": "docs", "managed": false, "path": s.tree("1001", "docs")})
}

func TestRotationExperiments(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	testSession(s, "lab", "research")
	s.ok("lab", "experiment create", Object{"id": "layout", "repo": "web", "confirm": true})
	other := s.file(meta + "/local/experiments")
	write(t, filepath.Join(other, "README"), "unrelated")
	write(t, filepath.Join(other, "layout/README"), "unrelated")
	write(t, filepath.Join(other, "layout/other.yaml"), "owner: somebody\n")
	file := "local/experiments/layout/web.yaml"
	w := s.workspace("lab")
	var original experiment
	must(t, w.read(file, &original))
	modified := original
	modified.State = "closing"
	must(t, w.save(file, modified))
	s.fail("lab", "rotation prepare", handoverInput("lab", false))
	must(t, w.save(file, original))
	p := s.file(original.Worktree)
	write(t, filepath.Join(p, "main.txt"), "uncommitted research\n")
	r := s.prepareAssigned("lab", "researcher", false)
	acc := testAccept(t, acceptInput(r, p))
	next := s.workspace("researcher")
	_, e := acceptRotation(rejectRecord(t, next, sessionsFile, 1), acc)
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	r = s.rotation("lead", r)
	must(t, w.save(file, modified))
	s.fail("lead", "rotation recover", refInput(r))
	must(t, w.save(file, original))
	_, e = recoverRotation(rejectRecord(t, next, file, 1), rotationRef{ID: r["id"].(string), Revision: int(r["revision"].(float64)), Confirm: true})
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	s.ok("researcher", "rotation recover", refInput(r))
	var x experiment
	must(t, w.read(file, &x))
	if x.Owner != "researcher" || content(t, filepath.Join(p, "main.txt")) != "uncommitted research\n" {
		t.Fatal(x)
	}
}
func TestRotationResumeInterrupted(t *testing.T) {
	for _, fault := range []struct {
		name, file string
		n          int
	}{{"before", rotationsFile, 1}, {"binding", sessionsFile, 1}, {"receipt", rotationsFile, 2}} {
		t.Run(fault.name, func(t *testing.T) {
			s := lab(t)
			setupRepos(s)
			r := s.prepareAssigned("ops", "new", true)
			next := s.workspace("new")
			_, e := acceptRotation(rejectRecord(t, next, fault.file, fault.n), testAccept(t, acceptInput(r)))
			if !errors.Is(e, errInterrupted) {
				t.Fatal(e)
			}
			r = s.rotation("new", r)
			if fault.name == "before" {
				assertField(t, r, "stage", "assigned")
				s.ok("lead", "rotation cancel", refInput(r))
				return
			}
			assertField(t, r, "stage", "switching")
			var bindings sessions
			must(t, next.read(sessionsFile, &bindings))
			conflict := bindings
			conflict.Operations.ID = "another"
			must(t, next.save(sessionsFile, conflict))
			s.fail("new", "rotation recover", refInput(r))
			must(t, next.save(sessionsFile, bindings))
			r = s.ok("new", "rotation recover", refInput(r))
			assertField(t, r, "stage", "accepted")
			r = s.ok("new", "rotation archive", archiveInput(r, "plan"))
			var record archiveArgs
			payload, e := json.Marshal(archiveInput(r, "record"))
			must(t, e)
			must(t, decode(payload, &record))
			_, e = archiveRotation(rejectRecord(t, next, rotationsFile, 1), record)
			if !errors.Is(e, errInterrupted) {
				t.Fatal(e)
			}
			// Once the external archive succeeded only the local receipt is retried.
			assertField(t, s.rotation("new", r), "stage", "archive_ready")
			r = s.ok("new", "rotation archive", archiveInput(r, "record"))
			assertField(t, r, "stage", "archived")
		})
	}
}
