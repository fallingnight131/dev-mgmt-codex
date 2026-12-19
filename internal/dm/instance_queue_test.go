package dm

import (
	"os"
	"path/filepath"
	"testing"
)

func queueRequest(id, instance string) Object {
	return Object{"task": id, "id": "req-" + id, "instance_id": instance, "criteria": "检查真实角色", "cases": []string{"登录"}}
}

func TestInstanceSingleSignOnQueue(t *testing.T) {
	s, w := instanceLab(t, "web")
	a, b := instanceTarget("a", "1"), instanceTarget("b", "2")
	a.Fixed, b.Fixed = true, true
	s.create("1", "web")
	s.create("2", "web")
	s.ok("dev-1", "acceptance request", queueRequest("1", "a"))
	assertField(t, s.ok("ops", "acceptance next", nil), "state", "waiting")
	applyTargets(s, "start", a, b)
	s.ok("dev-2", "acceptance request", queueRequest("2", "b"))
	hold := Object{"instance_id": "b", "reason": "人工联调", "confirm": true}
	s.ok("ops", "ops hold", hold)
	assertField(t, s.ok("ops", "acceptance next", nil), "state", "waiting")
	s.fail("ops", "acceptance start", Object{"instance_id": "a"})
	hold["release"] = true
	s.ok("ops", "ops hold", hold)
	assertField(t, s.ok("ops", "acceptance next", nil)["next"].(Object), "instance_id", "a")
	active := s.ok("ops", "acceptance start", Object{"instance_id": "a"})["active"].(Object)
	assertField(t, active, "instance_id", "a")
	id := active["id"]
	assertField(t, s.ok("lead", "acceptance next", nil), "state", "busy")
	hold["release"] = false
	assertField(t, s.ok("ops", "ops hold", hold), "state", "blocked")
	s.fail("ops", "ops plan", Object{"action": "stop", "targets": []runTarget{{ID: "a"}}})
	// An isolated instance can still run. The conflict is *using* login, not
	// launching the process. A's deployed tree stays frozen while its author edits.
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "new work")
	write(t, filepath.Join(s.tree("2", "web"), "main.txt"), "next task")
	applyTargets(s, "update", runTarget{ID: "b"})
	if content(t, s.file("worktrees/integration/a/web/main.txt")) != "base\n" {
		t.Fatal("changed frozen copy")
	}
	result := Object{"batch": id, "task": "1", "outcome": "passed", "evidence": "测试回执"}
	s.fail("dev-1", "acceptance result", result)
	result["login_verified"] = true
	s.ok("dev-1", "acceptance result", result)
	end := s.ok("ops", "acceptance finish", Object{"batch": id, "jobs_stopped": true})
	assertField(t, end["queue"].(Object)["next"].(Object), "instance_id", "b")
	if exists(s.file(meta + "/" + previewFile)) {
		t.Fatal("global refresh")
	}
	write(t, filepath.Join(s.tree("2", "web"), "main.txt"), "edit while queued")
	queued := s.ok("ops", "acceptance start", Object{"instance_id": "b"})
	if queued["active"] != nil {
		t.Fatal("stale version accepted")
	}
	applyTargets(s, "update", runTarget{ID: "b"})
	active = s.ok("ops", "acceptance start", Object{"instance_id": "b"})["active"].(Object)
	write(t, s.file("running-b-web"), "unknown")
	result["batch"], result["task"] = active["id"], "2"
	s.fail("dev-2", "acceptance result", result)
	_, e := w.batchVersion(&startBatch{Instance: "unknown"})
	wantError(t, e, "固定")
}

func TestInstanceWatchIsolation(t *testing.T) {
	s, w := instanceLab(t, "web")
	a, b := instanceTarget("a", "1"), instanceTarget("b", "2")
	a.Watch = true
	s.create("1", "web")
	s.create("2", "web")
	applyTargets(s, "start", a, b)
	live, e := w.instances()
	must(t, e)
	dirs, e := w.watchSources(live)
	must(t, e)
	if len(dirs) != 2 || dirs[1] != "worktrees/tasks/1/web" {
		t.Fatal(dirs)
	}
	once := Object{"once": true}
	assertField(t, s.ok("ops", "preview watch", once)["instances"].(Object), "a", "unchanged")
	write(t, s.file("worktrees/tasks/1/web/main.txt"), "A")
	write(t, s.file("worktrees/tasks/2/web/main.txt"), "B")
	assertField(t, s.ok("ops", "preview watch", once)["instances"].(Object), "a", "updated")
	if content(t, s.file("observed-a-web")) != "A" || content(t, s.file("observed-b-web")) == "B" {
		t.Fatal("unrelated hot reload")
	}
	s.ok("ops", "acceptance request", queueRequest("1", "a"))
	s.fail("ops", "acceptance start", Object{"instance_id": "a"})
	hold := Object{"confirm": true, "instance_id": "a", "reason": "人工检查"}
	s.ok("ops", "ops hold", hold)
	assertField(t, s.ok("ops", "preview watch", once)["instances"].(Object), "a", "frozen")
	hold["release"] = true
	s.ok("ops", "ops hold", hold)
	must(t, os.Remove(s.file(meta+"/local/trust/local.yaml")))
	s.fail("ops", "preview watch", once)
}
