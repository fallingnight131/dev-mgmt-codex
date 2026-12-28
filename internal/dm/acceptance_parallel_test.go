package dm

import (
	"os"
	"strings"
	"testing"
)

func enableParallel(t *testing.T, s sandbox) {
	t.Helper()
	input := Object{"max_concurrency": 2}
	v := s.ok("lead", "acceptance concurrency", input)
	input["confirm"] = true
	s.refused("lead", "acceptance concurrency", input, "PLAN_CHANGED")
	input["plan"] = v["plan"]
	s.refused("lead", "acceptance concurrency", input, "旧版")
	input["legacy_stopped"] = true
	old := content(t, s.file(meta+"/workspace.yaml"))
	res := s.ok("lead", "acceptance concurrency", input)
	if old != content(t, s.file(meta+"/"+res["backup"].(string))) || !strings.Contains(content(t, s.file(meta+"/workspace.yaml")), "max_concurrency: 2") {
		t.Fatal(res)
	}
}
func TestParallelAcceptanceAndRestart(t *testing.T) {
	for _, shared := range []bool{false, true} {
		s, w := instanceLab(t, "web")
		if !shared {
			configureInstance(t, w, []string{"web"}, []resourceUse{{"account", "login-{instance}", "exclusive", "acceptance"}}, 0)
		}
		s.fail("ops", "acceptance concurrency", Object{"max_concurrency": 2})
		s.fail("lead", "acceptance concurrency", Object{"max_concurrency": 0})
		enableParallel(t, s)
		must(t, w.readConfig())
		a, b := instanceTarget("a", "1"), instanceTarget("b", "2")
		a.Fixed, b.Fixed = true, true
		s.create("1", "web")
		s.create("2", "web")
		applyTargets(s, "start", a, b)
		s.ok("dev-1", "acceptance request", queueRequest("1", "a"))
		s.ok("dev-2", "acceptance request", queueRequest("2", "b"))
		start := func(id string) string {
			return s.ok("ops", "acceptance start", Object{"instance_id": id})["active"].(Object)["id"].(string)
		}
		first := start("a")
		s.fail("lead", "acceptance concurrency", Object{"max_concurrency": 1})
		active, e := w.acceptance()
		must(t, e)
		live, e := w.instances()
		must(t, e)
		wantError(t, w.parallelCheck(active, live["a"].Run), "FROZEN")
		active.Active.Pinned = []string{"shared"}
		wantError(t, w.parallelCheck(active, live["b"].Run), "等待")
		active.Active.Pinned = nil
		active.Parallel = []*batch{{ID: first, Instance: "b"}}
		must(t, w.save(acceptanceFile, active))
		_, e = w.acceptance()
		wantError(t, e, "异常")
		active.Parallel = nil
		must(t, w.save(acceptanceFile, active))
		if shared {
			assertField(t, s.ok("ops", "acceptance next", nil), "state", "waiting")
			s.refused("ops", "acceptance start", Object{"instance_id": "b"}, "等待")
			continue
		}
		assertField(t, s.ok("ops", "acceptance next", nil), "state", "candidate")
		second := start("b")
		s.refused("dev-1", "acceptance request", queueRequest("1", "a"), "验收中")
		state, e := w.acceptance()
		must(t, e)
		if len(state.batches()) != 2 || state.byBatch(first) == nil || state.byBatch(second) == nil {
			t.Fatal(state)
		}
		for _, id := range []string{"a", "b"} {
			s.refused("ops", "ops plan", Object{"action": "update", "targets": []runTarget{{ID: id}}}, "FROZEN")
			s.refused("ops", "ops hold", Object{"instance_id": id, "reason": "busy", "confirm": true}, "验收未释放")
		}
		// Restart with a stale single-batch config: never ignore the older batch.
		w.Config.Acceptance.Max = 1
		_, e = w.acceptance()
		wantError(t, e, "并行")
		must(t, w.readConfig())
		for i, id := range []string{first, second} {
			task := []string{"1", "2"}[i]
			s.ok("dev-"+task, "acceptance result", Object{"batch": id, "task": task, "outcome": "passed", "evidence": "隔离测试适配器已核验模拟登录", "login_verified": true})
			s.ok("ops", "acceptance finish", Object{"batch": id, "jobs_stopped": true})
			active, err := w.activeInstance()
			must(t, err)
			if len(active) != 1-i || active["a"] {
				t.Fatal(active)
			}
		}
		if _, err := os.Stat(s.file(meta + "/acceptance/" + first + "/result.md")); err != nil {
			t.Fatal(err)
		}
		x := acceptance{Active: &batch{ID: "two"}, Parallel: []*batch{{ID: "one"}}}
		x.removeBatch("two")
		if x.Active.ID != "one" || len(x.Parallel) != 0 {
			t.Fatal(x)
		}
	}
}

func TestProtectConcurrencyUpgrade(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	file := s.file(meta + "/workspace.yaml")
	update := func() error {
		input := concurrencyArgs{Max: 2}
		plan, e := setConcurrency(w, input)
		if e != nil {
			return e
		}
		input.Confirm, input.LegacyStopped = true, true
		input.Plan = plan.(Object)["plan"].(string)
		_, e = setConcurrency(w, input)
		return e
	}
	for _, src := range []string{"# blank\n", "[", "acceptance: disabled", "acceptance: &share {max_concurrency: 1}", "acceptance: {max_concurrency: &mode 1}"} {
		write(t, file, src)
		if update() == nil || content(t, file) != src {
			t.Fatal(src)
		}
	}
	src := "# local\nversion: 1\n"
	write(t, file, src)
	must(t, update())
	if !strings.Contains(content(t, file), "# local") {
		t.Fatal("lost comment")
	}
	write(t, file, src)
	backup := s.file(meta + "/local/migrations/acceptance-" + digest([]byte(src)) + ".yaml")
	write(t, backup, "user")
	wantError(t, update(), "备份")
	if content(t, backup) != "user" || content(t, file) != src {
		t.Fatal("overwrote backup")
	}
	write(t, s.file(meta+"/"+acceptanceFile), "[")
	if update() == nil {
		t.Fatal("bad batch")
	}
}
