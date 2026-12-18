package dm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cleanupFixture(t *testing.T) (sandbox, *workspace, artifact) {
	t.Helper()
	s := lab(t)
	s.setup(nil)
	s.ok("lead", "task create", Object{"id": "1", "title": "local", "non_code": true, "confirm": true})
	config := s.file(meta + "/workspace.yaml")
	write(t, config, strings.Replace(content(t, config), "auto_acceptance_keep_last: 5", "auto_acceptance_keep_last: 0", 1))
	w := s.workspace("lead")
	write(t, s.file("first.md"), "one")
	write(t, s.file("second.txt"), "two")
	x, e := w.importAsset(saveAssetArgs{ID: "example", Task: "1", Scene: "page", Source: "1", Reviewed: true, Files: []string{"first.md", "second.txt"}}, nil)
	must(t, e)
	return s, w, x
}
func cleanupInput(t *testing.T, w *workspace) cleanupArgs {
	t.Helper()
	initial, e := cleanupArtifacts(w, cleanupArgs{})
	must(t, e)
	plan := initial.(cleanupPlan)
	if len(plan.Candidates) != 1 || plan.Bytes != 6 {
		t.Fatalf("unexpected candidates %+v", plan)
	}
	return cleanupArgs{Plan: plan.ID, Confirm: true}
}

func TestArtifactRemovalRecovery(t *testing.T) {
	s, w, x := cleanupFixture(t)
	a := cleanupInput(t, w)
	src, dst, _, e := w.cleanupLocation(x)
	must(t, e)
	_, e = cleanupArtifacts(s.workspace("ops"), a)
	wantError(t, e, "职责")
	_, e = cleanupArtifacts(w, cleanupArgs{Plan: a.Plan})
	wantError(t, e, "REQUIRES_CONFIRMATION")
	_, e = cleanupArtifacts(rejectRecord(t, w, artifactFile, 1), a)
	wantError(t, e, errInterrupted.Error())
	if exists(dst) || !exists(src) {
		t.Fatal("did not roll back staged directory")
	}
	_, e = w.asset(x.ID)
	must(t, e)
	// Exit after the directory move and before the first index write.
	s.interrupt("lead", "artifact cleanup", Object{"confirm": true, "plan": a.Plan}, artifactFile, 1)
	if exists(src) || content(t, filepath.Join(dst, "first.md")) != "one" || content(t, filepath.Join(dst, "second.txt")) != "two" {
		t.Fatal("partial cleanup lost an original")
	}
	if next := cleanupInput(t, w); next.Plan != a.Plan {
		t.Fatal("unchanged files could not be identified")
	}
	// Protect an unrelated file created at the former location after the crash.
	write(t, filepath.Join(src, "note.txt"), "mine")
	_, e = cleanupArtifacts(w, a)
	wantError(t, e, "计划已变化")
	if content(t, filepath.Join(src, "note.txt")) != "mine" {
		t.Fatal("replaced new data")
	}
	must(t, os.Rename(src, s.file("notes")))
	result, e := cleanupArtifacts(w, a)
	must(t, e)
	if len(result.(cleanupPlan).Removed) != 1 || exists(dst) || exists(src) || content(t, s.file("notes/note.txt")) != "mine" || content(t, s.file("first.md")) != "one" {
		t.Fatal("wrong cleanup scope")
	}
	_, e = cleanupArtifacts(w, a)
	wantError(t, e, "计划已变化")
}

func TestArtifactPreservation(t *testing.T) {
	_, w, x := cleanupFixture(t)
	for _, rec := range []string{artifactFile, "issues/broken/issue.yaml", baselineFile, acceptanceFile} {
		brokenRecord(t, w, rec, func() error { _, e := cleanupArtifacts(w, cleanupArgs{}); return e })
	}
	for _, a := range []cleanupArgs{{IDs: []string{"other"}}, {Tasks: []string{"other"}}} {
		r, e := cleanupArtifacts(w, a)
		must(t, e)
		if len(r.(cleanupPlan).Candidates) != 0 {
			t.Fatal("ignored filter")
		}
	}
	src, _, _, e := w.cleanupLocation(x)
	must(t, e)
	write(t, filepath.Join(src, "manual"), "keep")
	r, e := cleanupArtifacts(w, cleanupArgs{})
	must(t, e)
	if r.(cleanupPlan).Protected[x.ID] == "" {
		t.Fatal("unexpected file not protected")
	}
	must(t, os.Remove(filepath.Join(src, "manual")))
	for _, dir := range []string{"../outside", "artifacts/../bad"} {
		altered := x
		altered.Dir = dir
		_, _, _, e = w.cleanupLocation(altered)
		wantError(t, e, "")
	}
	for _, p := range []string{"elsewhere", x.Dir + "/../file", x.Dir + "/missing"} {
		altered := x
		altered.Files = []storedFile{{Path: p}}
		wantError(t, w.verifyAsset(altered), "")
	}
	bad := x
	bad.Files = append([]storedFile{}, x.Files...)
	bad.Files[0].SHA = "bad"
	wantError(t, w.verifyAsset(bad), "校验")
	must(t, w.save(baselineFile, map[string]confirmedSample{"b": {Sample: baseline{Asset: "baseline"}}}))
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: "live"}, Completed: []string{"done"}}))
	_, e = cleanupArtifacts(w, cleanupArgs{})
	wantError(t, e, "")
	must(t, w.save("acceptance/done/outcomes.yaml", map[string]outcome{"1": {Result: resultArgs{Artifacts: []string{x.ID}}}}))
	list := assets{Items: []artifact{{ID: "live-output", Batch: "live"}, {ID: "comparison", Related: []string{"original"}}, x}}
	refs, e := w.artifactReferences(list)
	must(t, e)
	for _, id := range []string{"baseline", "original", "live-output", x.ID} {
		if refs[id] == "" {
			t.Fatal("missing protected reference", id)
		}
	}
	if r, e := cleanupArtifacts(w, cleanupArgs{}); e != nil || r.(cleanupPlan).Protected[x.ID] != "验收结论引用" {
		t.Fatal("retention based on outcome failed", e)
	}
}
func TestArtifactRollbackCollision(t *testing.T) {
	for _, after := range []string{"new directory", "modified evidence", "extra file"} {
		t.Run(after, func(t *testing.T) {
			s, w, x := cleanupFixture(t)
			a := cleanupInput(t, w)
			src, dst, _, e := w.cleanupLocation(x)
			must(t, e)
			v := *w
			v.saveRecord = func(path string, obj any) error {
				if w.rel(path) == meta+"/"+artifactFile {
					switch after {
					case "new directory":
						write(t, filepath.Join(src, "user.md"), "user")
						return errInterrupted
					case "modified evidence":
						write(t, filepath.Join(dst, "first.md"), "user")
					case "extra file":
						write(t, filepath.Join(dst, "user.md"), "user")
					}
				}
				return w.saveRecord(path, obj)
			}
			_, e = cleanupArtifacts(&v, a)
			wantError(t, e, "")
			switch after {
			case "new directory":
				if content(t, filepath.Join(src, "user.md")) != "user" || content(t, filepath.Join(dst, "first.md")) != "one" {
					t.Fatal("overwrote concurrent edits")
				}
			case "modified evidence":
				if content(t, filepath.Join(dst, "first.md")) != "user" {
					t.Fatal("removed changed file")
				}
			case "extra file":
				if content(t, filepath.Join(dst, "user.md")) != "user" {
					t.Fatal("removed unknown file")
				}
			}
			if content(t, s.file("first.md")) != "one" {
				t.Fatal("changed source")
			}
		})
	}
}
