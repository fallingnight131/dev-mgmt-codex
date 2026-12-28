package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPhasedClose(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	q := Object{"id": "1"}
	rev := s.ok("lead", "task context", q)["task"].(Object)["revision"]
	note := Object{"progress": "已核对工作树", "next": "等待清理决定"}
	draft := Object{"id": "1", "revision": rev, "note": note}
	file := filepath.Join(s.tree("1", "web"), "my-note")
	write(t, file, "keep")
	s.fail("other", "task checkpoint", draft)
	s.fail("lead", "task checkpoint", Object{"id": "1", "revision": rev})
	s.fail("lead", "task checkpoint", Object{"id": "1"})
	s.fail("lead", "task checkpoint", Object{"id": "?"})
	doc := s.ok("dev-1", "task checkpoint", draft)
	assertField(t, s.ok("lead", "task checkpoint", draft), "at", doc["at"])
	note["next"] = "核实未跟踪文件"
	s.ok("dev-1", "task checkpoint", draft)
	if s.ok("lead", "task context", q)["checkpoint"] == nil {
		t.Fatal("missing checkpoint")
	}
	s.fail("other", "task finish-status", q)
	s.fail("lead", "task finish-status", Object{"id": "?"})
	phase := func(stage, archive, wt string) Object {
		t.Helper()
		d := s.ok("lead", "task finish-status", q)
		r := d["members"].(Object)["1"].(Object)
		v := r["repositories"].(Object)["web"].(Object)
		if d["stage"] != stage || r["archive"] != archive || v["worktree"] != wt || v["local"] != "present" || r["checkpoint"] == nil {
			t.Fatal(d)
		}
		return r
	}
	phase("not_prepared", "unverified", "present")
	if len(s.ok("lead", "task close", Object{"id": "1", "mode": "park"})["blocked"].([]any)) == 0 || content(t, file) != "keep" {
		t.Fatal("lost note")
	}
	must(t, os.Remove(file))
	archive := s.archiveInput(s.finishInput("1", "park", false))
	r := phase("prepared", "unverified", "present")
	assertField(t, r, "handover", "saved")
	s.ok("lead", "task archived", archive)
	phase("done", "receipt_recorded", "absent")
	write(t, s.file(meta+"/"+r["path"].(string)), "changed")
	assertField(t, phase("done", "receipt_recorded", "absent"), "handover", "changed_or_missing")
	write(t, s.file(meta+"/"+finishFile("1")), "stage: invalid\n")
	s.fail("lead", "task finish-status", q)
}
func TestFinishedBranchFacts(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	a := s.archiveInput(s.finishInput("1", "single", true))
	s.ok("lead", "task archived", a)
	d := s.ok("lead", "task finish-status", Object{"id": "1"})
	v := d["members"].(Object)["1"].(Object)["repositories"].(Object)["web"].(Object)
	if v["local"] != "absent" || v["worktree"] != "absent" || v["remote_receipt"] != "not_checked" {
		t.Fatal(d)
	}
}
