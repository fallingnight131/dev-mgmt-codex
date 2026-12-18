package dm

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPinnedVersions(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	for _, name := range []string{previewFile, acceptanceFile, endpointsFile, "state/operations/deployments/bad.yaml", "issues/bad/issue.yaml", artifactFile, "state/conflicts/case-bad.yaml", "state/previews/preview-invalid.yaml"} {
		brokenRecord(t, w, name, func() error { _, e := prunePreviews(w, pruneArgs{}); return e })
	}
	_, e := prunePreviews(s.workspace("guest"), pruneArgs{})
	wantError(t, e, "职责")
	_, e = prunePreviews(w, pruneArgs{Keep: []string{"../bad"}})
	wantError(t, e, "保留版本")
	must(t, w.save(acceptanceFile, acceptance{Completed: []string{"../wrong"}}))
	_, e = w.pins()
	wantError(t, e, "批次")
	a := acceptance{Completed: []string{"done"}, Active: &batch{Version: version{ID: "active"}}, Queue: []queued{{Request: request{Version: "queued"}}}}
	must(t, w.save(acceptanceFile, a))
	_, e = w.pins()
	wantError(t, e, "")
	must(t, w.save("acceptance/done/manifest.yaml", batch{Version: version{ID: "previously-tested"}}))
	must(t, w.save(endpointsFile, runtimeStatus{Version: "running"}))
	pending := composition{Branch: "pending", Bases: map[string]target{}, Tasks: []inputTask{}}
	must(t, w.save(previewFile, previewState{Current: &version{ID: "current"}, Previous: "last", Candidate: &version{ID: "candidate"}, Pending: &pending}))
	must(t, (deployment{ID: "deployment", Scope: scope{Version: "new", Current: "old"}, State: "planned", Expires: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)}).save(w))
	must(t, (deployment{ID: "expired", Scope: scope{Version: "obsolete"}, State: "planned", Expires: "2000-01-01T00:00:00Z"}).save(w))
	write(t, s.file(meta+"/state/operations/deployments/info.txt"), "ignored")
	write(t, s.file(meta+"/state/previews/info.txt"), "ignored")
	i := issue{ID: "bug", Found: "preview-issue"}
	must(t, i.save(w))
	d := dispute{ID: "case-1", Report: conflictArgs{Evidence: "preview-conflict"}}
	must(t, d.save(w))
	must(t, w.save(artifactFile, assets{Items: []artifact{{ID: "report", Source: "preview-proof"}}}))
	for _, id := range []string{"issue", "conflict", "proof"} {
		must(t, w.save("state/previews/preview-"+id+".yaml", version{ID: "preview-" + id}))
	}
	raw, e := prunePreviews(w, pruneArgs{Keep: []string{"chosen"}})
	must(t, e)
	pins := raw.(prunePlan).Protected
	for _, id := range []string{"chosen", "previously-tested", "queued", "active", "running", "current", "last", "candidate", "preview-" + fingerprint(pending)[:24], "old", "new", "preview-issue", "preview-proof", "preview-conflict"} {
		if pins[id] == "" {
			t.Fatal("unprotected version", id, pins)
		}
	}
	if pins["obsolete"] != "" {
		t.Fatal("expired deployment still pinned")
	}
}

func TestPruneDamagedRecords(t *testing.T) {
	for _, tc := range []struct{ path, kind string }{
		{"state/operations/deployments", "link"}, {"state/operations/deployments", "file"},
		{"state/previews", "link"}, {"state/previews", "file"},
		{"state/previews/invalid.yaml", "file"}, {"state/previews/preview-bad.yaml", "file"},
		{"state/previews/preview-id.yaml", "invalid"},
	} {
		t.Run(tc.path+tc.kind, func(t *testing.T) {
			s := lab(t)
			s.setup(nil)
			w := s.workspace("lead")
			path := s.file(meta + "/" + tc.path)
			switch tc.kind {
			case "link":
				linkDir(t, t.TempDir(), path)
			case "invalid":
				write(t, path, "id: preview-id\n")
			case "file":
				write(t, path, "id: wrong\n")
			}
			_, e := prunePreviews(w, pruneArgs{})
			wantError(t, e, "")
		})
	}
}
func fixturePreview(t *testing.T, s sandbox, w *workspace, repos ...string) version {
	t.Helper()
	input := composition{Branch: "local/test", Bases: map[string]target{}, Tasks: []inputTask{}}
	v := version{Heads: map[string]string{}, Input: input}
	for _, id := range repos {
		sha := gitTest(t, s.file("repos/"+id), "rev-parse", "HEAD")
		input.Bases[id] = target{Base: "main", SHA: sha}
		v.Heads[id] = sha
	}
	v.ID = "preview-" + fingerprint(input)[:24]
	for id, sha := range v.Heads {
		gitTest(t, s.file("repos/"+id), "update-ref", "refs/dev-mgmt/previews/"+v.ID, sha)
	}
	must(t, w.save("state/previews/"+v.ID+".yaml", v))
	return v
}
func TestPruneRollback(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	w := s.workspace("ops")
	v := fixturePreview(t, s, w, "api", "web")
	ref := "refs/dev-mgmt/previews/" + v.ID
	primary := s.file("repos/api")
	alternate := changeCommit(t, primary, "new", "extra")
	raw, e := prunePreviews(w, pruneArgs{})
	must(t, e)
	a := pruneArgs{Plan: raw.(prunePlan).Plan, Confirm: true}
	for _, failed := range []*workspace{
		rejectRecord(t, w, "state/pruning/", 1), rejectGit(t, w, 2, "update-ref", "-d"),
		rejectRecord(t, w, "state/pruning/", 2), rejectGit(t, w, 3, "rev-parse", "--show-toplevel"),
	} {
		_, e = prunePreviews(failed, a)
		wantError(t, e, errInterrupted.Error())
		for id, sha := range v.Heads {
			if gitTest(t, s.file("repos/"+id), "rev-parse", ref) != sha {
				t.Fatal("lost ref", id)
			}
		}
	}
	// A new ref that appears during rollback must win over the old value.
	replace := interceptGit(t, w, 2, func(*exec.Cmd) ([]byte, error) {
		gitTest(t, primary, "update-ref", ref, alternate, "")
		return nil, errInterrupted
	}, "update-ref", "-d")
	_, e = prunePreviews(replace, a)
	wantError(t, e, errInterrupted.Error())
	if gitTest(t, primary, "rev-parse", ref) != alternate {
		t.Fatal("rollback overwrote concurrent reference")
	}
	_, e = w.retained(v)
	wantError(t, e, "已被修改")
	gitTest(t, primary, "update-ref", "-d", ref, alternate)
	_, e = w.retained(v)
	wantError(t, e, "部分缺失")
	_, e = rejectGit(t, w, 1, "rev-parse", "--quiet").retained(v)
	wantError(t, e, errInterrupted.Error())
	if !exists(filepath.Join(s.dir, meta, "state/pruning", a.Plan+".yaml")) {
		t.Fatal("missing preflight record")
	}
}
func TestRetainedRejectsBadIdentity(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("ops")
	for _, tc := range []struct{ base, head, want string }{{"web", "invalid", "记录异常"}, {"different", strings.Repeat("a", 40), "基线缺失"}, {"web", strings.Repeat("a", 40), "未登记"}} {
		input := composition{Bases: map[string]target{tc.base: {}}}
		_, e := w.retained(version{ID: "preview-" + fingerprint(input)[:24], Input: input, Heads: map[string]string{"web": tc.head}})
		wantError(t, e, tc.want)
	}
	if entries, e := os.ReadDir(s.file(meta + "/artifacts")); e != nil || len(entries) != 0 {
		t.Fatal("invalid version changed artifacts")
	}
}

func TestPruneProtectsInterruptedTransition(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	name := "state/preview-transition.yaml"
	brokenRecord(t, w, name, func() error { _, e := w.pins(); return e })
	must(t, w.save(name, Object{"target": "preview-1", "status": "preparing"}))
	pins, e := w.pins()
	must(t, e)
	if pins["preview-1"] == "" {
		t.Fatal("interrupted transition not protected")
	}
}
