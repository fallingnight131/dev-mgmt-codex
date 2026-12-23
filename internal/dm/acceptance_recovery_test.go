package dm

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func acceptanceProject(t *testing.T, shared bool) (sandbox, *workspace, string) {
	t.Helper()
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "export")
	w := s.workspace("ops")
	if shared {
		setupManaged(s)
		applyTargets(s, "start", instanceTarget("release", "1"))
	} else {
		s.files("web", "1")
	}
	m, e := w.instances()
	must(t, e)
	return s, w, m["release"].Version
}

func currentBatch(t *testing.T, w *workspace, phase string) *batch {
	t.Helper()
	a, e := w.acceptance()
	must(t, e)
	frozen, e := w.frozen()
	must(t, e)
	if !frozen || a.Active == nil || a.Active.Phase != phase || len(a.Queue) != 0 {
		t.Fatalf("expected frozen phase %q, got %+v", phase, a)
	}
	return a.Active
}

func TestSharedAcceptanceCheckpoints(t *testing.T) {
	s, w, ver := acceptanceProject(t, true)
	r := request{Instance: "release", ID: "export", Task: "1", Criteria: "output", Cases: []string{"export"}, Version: ver}
	_, e := requestAcceptance(w, r)
	must(t, e)
	lock := s.file("lock")
	server := s.file("version-web")
	original := content(t, server)
	queued := func() {
		t.Helper()
		a, e := w.acceptance()
		must(t, e)
		if a.Active != nil || len(a.Queue) != 1 || a.Queue[0].Request.ID != r.ID || exists(lock) {
			t.Fatal("failed acquisition lost request or leaked lock", a)
		}
	}
	for _, tt := range []struct {
		file string
		n    int
	}{
		{"cases.yaml", 1}, {"manifest.yaml", 1}, {acceptanceFile, 1}, {acceptanceFile, 2},
	} {
		_, e = beginAcceptance(rejectRecord(t, w, tt.file, tt.n), startBatch{Instance: "release"})
		wantError(t, e, errInterrupted.Error())
		queued()
	}
	write(t, s.file("scenario"), "refuse lease")
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	wantError(t, e, "拒绝")
	queued()
	write(t, s.file("scenario"), "changed on pin")
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	wantError(t, e, "实际版本发生变化")
	queued()
	if content(t, server) != "another-deployment" {
		t.Fatal("overwrote external change")
	}
	write(t, server, original)
	write(t, s.file("scenario"), "")
	// Terminate after obtaining the lease and before making the batch usable.
	s.interrupt("ops", "acceptance start", Object{"instance_id": "release"}, acceptanceFile, 2)
	b := currentBatch(t, w, "pinning")
	if content(t, lock) != b.ID || !slices.Equal(b.Pinned, []string{"server"}) {
		t.Fatal("lost lease owner")
	}
	s.refused("ops", "acceptance start", nil, "FROZEN")
	result := resultArgs{Batch: b.ID, Task: "1", Outcome: "passed", Evidence: "not trusted"}
	_, e = resultAcceptance(w, result)
	wantError(t, e, "禁止登记结果")
	_, e = finishAcceptance(w, finishArgs{Batch: b.ID, JobsStopped: true})
	wantError(t, e, "核实")
	interrupted := Object{"batch": b.ID, "jobs_stopped": true, "interrupt": true, "reason": "断电，需复验", "confirm": true}
	// Terminate after unpin but before recording completion. The frozen state
	// must prevent new runs from being appended to an already released batch.
	s.interrupt("ops", "acceptance finish", interrupted, acceptanceFile, 2)
	released := currentBatch(t, w, "releasing")
	old := released.Results["1"]
	if exists(lock) || released.ID != b.ID || old.Result.Outcome != "interrupted" || old.ID == "" {
		t.Fatal("lost completed evidence")
	}
	_, e = resultAcceptance(w, result)
	wantError(t, e, "禁止登记结果")
	_, e = finishAcceptance(w, finishArgs{Batch: b.ID, JobsStopped: true})
	must(t, e)
	a, e := w.acceptance()
	must(t, e)
	if a.Active != nil || !slices.Equal(a.Completed, []string{b.ID}) {
		t.Fatal("duplicate completion", a)
	}
	var outcomes map[string]outcome
	must(t, w.read("acceptance/"+b.ID+"/outcomes.yaml", &outcomes))
	if outcomes["1"].ID != old.ID {
		t.Fatal("retry replaced original evidence")
	}
	files, e := os.ReadDir(s.file(meta + "/acceptance/" + b.ID + "/runs"))
	must(t, e)
	if len(files) != 1 {
		t.Fatal("duplicate interrupted result")
	}
}

func TestSharedAcceptanceRelease(t *testing.T) {
	s, w, ver := acceptanceProject(t, true)
	_, e := requestAcceptance(w, request{Instance: "release", ID: "test", Task: "1", Cases: []string{"manual"}, Criteria: "healthy", Version: ver})
	must(t, e)
	_, e = beginAcceptance(w, startBatch{Instance: "release"})
	must(t, e)
	b := currentBatch(t, w, "")
	server := s.file("version-web")
	write(t, server, "changed")
	_, e = resultAcceptance(w, resultArgs{Batch: b.ID, Task: "1", Outcome: "passed", Evidence: "stale"})
	wantError(t, e, "复验")
	_, e = resultAcceptance(w, resultArgs{Batch: b.ID, Task: "1", Outcome: "blocked", Evidence: "外部版本变更"})
	must(t, e)
	finish := finishArgs{Batch: b.ID, JobsStopped: true}
	lock := s.file("lock")
	for _, file := range []string{"outcomes.yaml", acceptanceFile} {
		_, e = finishAcceptance(rejectRecord(t, w, file, 1), finish)
		wantError(t, e, errInterrupted.Error())
		if content(t, lock) != b.ID {
			t.Fatal("released despite journal failure")
		}
		currentBatch(t, w, "")
	}
	brokenRecord(t, w, "services.yaml", func() error { _, e := finishAcceptance(w, finish); return e })
	conn := s.file(meta + "/local/connections.yaml")
	original := content(t, conn)
	write(t, conn, "new: value")
	_, e = finishAcceptance(w, finish)
	wantError(t, e, "NEEDS_REVIEW")
	x, e := w.spec("")
	must(t, e)
	_, e = trustOps(w, opsArgs{Confirm: true, Hash: x.Hash})
	must(t, e)
	_, e = finishAcceptance(w, finish)
	wantError(t, e, "绑定已经变化")
	if content(t, lock) != b.ID {
		t.Fatal("released on unverified target")
	}
	write(t, conn, original)
	_, e = trustOps(w, opsArgs{Confirm: true, Hash: b.SpecHash})
	must(t, e)
	write(t, s.file("scenario"), "release fails")
	_, e = finishAcceptance(w, finish)
	wantError(t, e, "执行失败")
	currentBatch(t, w, "releasing")
	if content(t, lock) != b.ID {
		t.Fatal("lost lease on failed release")
	}
	write(t, s.file("scenario"), "")
	_, e = finishAcceptance(w, finish)
	must(t, e)
	if exists(lock) || content(t, server) != "changed" {
		t.Fatal("bad cleanup")
	}
}

func TestLostPinReceipt(t *testing.T) {
	s, w, ver := acceptanceProject(t, true)
	for _, mode := range []string{"lost lease receipt", "empty lease receipt"} {
		t.Run(mode, func(t *testing.T) {
			_, e := requestAcceptance(w, request{Instance: "release", Task: "1", Version: ver, Criteria: "verified", Cases: []string{"export"}})
			must(t, e)
			write(t, s.file("scenario"), mode)
			_, e = beginAcceptance(w, startBatch{Instance: "release"})
			wantError(t, e, "占用回执不完整")
			active := currentBatch(t, w, "pinning")
			if content(t, s.file("lock")) != active.ID {
				t.Fatal("lost actual lease owner")
			}
			_, e = beginAcceptance(w, startBatch{Instance: "release"})
			wantError(t, e, "FROZEN")
			write(t, s.file("scenario"), "")
			_, e = finishAcceptance(w, finishArgs{Batch: active.ID, JobsStopped: true, Interrupt: true, Confirm: true, Reason: "已核实原批次，重新验收"})
			must(t, e)
			if exists(s.file("lock")) {
				t.Fatal("failed to release confirmed owner")
			}
		})
	}
}
