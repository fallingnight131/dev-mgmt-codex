package dm

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRuntimeMigration(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	w := s.workspace("ops")
	path := s.file(meta + "/workspace.yaml")
	original := "\ufeff" + strings.ReplaceAll(legacySettings(s)+"# keep this comment\ncompany:\n  rule: team-local\n", "\n", "\r\n")
	write(t, path, original)
	write(t, s.file(meta+"/operations/preview.yaml"), "tasks: [old]\n")
	write(t, s.file(meta+"/operations/scripts/start.sh"), "docker run worker\n")
	write(t, s.file("worktrees/preview/web/untouched"), "manual")
	s.fail("outsider", "ops migrate", nil)
	in := s.ok("lead", "ops migrate", nil)
	assertField(t, in, "state", "review")
	if len(in["changes"].([]any)) != 4 || in["profiles"].(Object)["local"] != "setup_required" || content(t, path) != original {
		t.Fatal(in)
	}
	stale := Object{"plan": in["plan"], "confirm": true}
	write(t, path, original+"# changed\r\n")
	s.refused("lead", "ops migrate", stale, "PLAN_CHANGED")
	write(t, path, original)
	backup := s.file(meta + "/local/migrations/workspace-" + digest([]byte(original)) + ".yaml")
	write(t, backup, "local file")
	s.refused("ops", "ops migrate", stale, "备份不一致")
	if content(t, backup) != "local file" || content(t, path) != original {
		t.Fatal("overwrote user data")
	}
	must(t, os.Remove(backup))
	out := s.ok("ops", "ops migrate", stale)
	assertField(t, out, "state", "migrated")
	b := content(t, path)
	if content(t, backup) != original || !strings.HasPrefix(b, "\ufeff") || strings.Contains(strings.ReplaceAll(b, "\r\n", ""), "\n") || !strings.Contains(b, "# keep this comment") || !strings.Contains(b, "rule: team-local") || !strings.Contains(b, "environment: instance") || strings.Contains(b, "personal_branch") || strings.Contains(b, "auto_include") || strings.Contains(b, "auto_refresh") {
		t.Fatalf("bad migration: %q", b)
	}
	if content(t, s.file(meta+"/operations/preview.yaml")) != "tasks: [old]\n" || content(t, s.file("worktrees/preview/web/untouched")) != "manual" || content(t, s.file(meta+"/operations/scripts/start.sh")) != "docker run worker\n" {
		t.Fatal("legacy files changed")
	}
	plan := s.ok("lead", "ops migrate", nil)
	assertField(t, plan, "state", "current")
	s.ok("ops", "ops migrate", Object{"plan": plan["plan"], "confirm": true})
	if content(t, path) != b {
		t.Fatal("migration was not idempotent")
	}
	_, e := migrateOperations(w, migrationInput{})
	must(t, e)
}

func TestRuntimeMigrationRefusals(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	legacySettings(s)
	s.create("1", "web")
	w := s.workspace("lead")
	check := func(why string) {
		t.Helper()
		plan := s.ok("lead", "ops migrate", nil)
		if plan["state"] != "blocked" || !strings.Contains(plan["blocked"].([]any)[0].(string), why) {
			t.Fatal(plan)
		}
		s.refused("lead", "ops migrate", Object{"plan": plan["plan"], "confirm": true}, "活动占用")
	}
	release, e := w.lock("preview-watch")
	must(t, e)
	check("监听")
	release()
	must(t, w.save("state/preview-transition.yaml", Object{"status": "preparing"}))
	check("旧预览切换")
	must(t, w.save("state/preview-transition.yaml", Object{"status": "complete"}))
	must(t, w.save(acceptanceFile, acceptance{Active: &batch{ID: "in-progress"}}))
	check("验收")
	must(t, w.save(acceptanceFile, acceptance{}))
	must(t, w.save(endpointsFile, runtimeStatus{Version: "running"}))
	check("交接")
	must(t, w.save(endpointsFile, runtimeStatus{}))
	s.files("web", "1")
	check("运行实例")
	applyTargets(s, "stop", runTarget{ID: "release"})
	for _, file := range []string{"operations/profiles/local.yaml", endpointsFile, instancesFile, acceptanceFile, "workspace.yaml", "state/operations/deployments/broken.yaml"} {
		t.Run(file, func(t *testing.T) {
			corruptRecord(t, w, file)
			_, e := migrateOperations(w, migrationInput{})
			wantError(t, e, "")
		})
	}
	for _, v := range []string{"[", "preview: {auto_refresh: bad}", "preview: {auto_refresh: null}", "preview: {auto_refresh: true, auto_refresh: false}"} {
		_, _, e = migratedSettings([]byte(v))
		wantError(t, e, "")
	}
	for _, text := range []string{"preview:\n  auto_refresh: false", "preview: {watch_user_saves: true, auto_refresh: false}"} {
		b, changes, e := migratedSettings([]byte("other: keep\ngit: {personal_branch: 'dev/{alias}'}\n" + text + "\n"))
		must(t, e)
		if !slices.Contains(changes, "preview.auto_refresh") || !strings.Contains(string(b), "watch_user_saves: false") || !strings.Contains(string(b), "dev/{alias}") {
			t.Fatal(string(b))
		}
	}
}

// A live legacy service may be stopped, but no call is allowed to create,
// refresh or replace its branch. Fabricate receipts as written by v0.7.
func legacyEndpoint(s sandbox, w *workspace) (string, version) {
	t := s.t
	t.Helper()
	old := s.file("worktrees/preview/web")
	head := gitTest(t, s.file("repos/web"), "rev-parse", "HEAD")
	branch := "local/legacy"
	gitTest(t, s.file("repos/web"), "worktree", "add", "-b", branch, old, head)
	v := version{Input: composition{Branch: branch, Bases: map[string]target{"web": {Base: "main", SHA: head}}, Tasks: []inputTask{}}, Heads: map[string]string{"web": head}, Created: now()}
	v.ID = "preview-" + fingerprint(v.Input)[:24]
	must(t, w.save(previewFile, previewState{Current: &v}))
	return old, v
}

func TestLegacyActiveBatchCanFinish(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	w := s.workspace("ops")
	old, v := legacyEndpoint(s, w)
	raw := content(t, s.file(".dev-mgmt/"+previewFile))
	run, err := w.verifiedRuntime("local", &v)
	must(t, err)
	b := batch{ID: "previous", Version: v, Profile: "local", Runtime: run, Tasks: map[string]queued{"1": {Request: request{ID: "old", Task: "1", Profile: "local"}}}}
	must(t, w.save(acceptanceFile, acceptance{Active: &b}))
	in := Object{"batch": b.ID, "task": "1", "outcome": "passed", "evidence": "旧版固定内容一致"}
	file := filepath.Join(old, "main.txt")
	write(t, file, "extra")
	s.refused("dev-1", "acceptance result", in, "PREVIEW_MODIFIED")
	write(t, file, "base\n")
	s.ok("dev-1", "acceptance result", in)
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "later")
	s.ok("ops", "acceptance finish", Object{"batch": b.ID, "jobs_stopped": true})
	a, err := w.acceptance()
	must(t, err)
	if a.Active != nil || !slices.Contains(a.Completed, b.ID) || content(t, file) != "base\n" || content(t, s.file(".dev-mgmt/"+previewFile)) != raw {
		t.Fatal("legacy acceptance refreshed a preview")
	}
}

func TestLegacyStopOnly(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	setupOps(s)
	w := s.workspace("ops")
	spec, _, e := w.trusted("")
	must(t, e)
	old, v := legacyEndpoint(s, w)
	head, branch := v.Heads["web"], v.Input.Branch
	rev, e := w.serviceVersion(spec, "web", &v, nil)
	must(t, e)
	prior := runtimeStatus{Version: v.ID, Profile: "local", Config: spec.Hash, Services: map[string]serviceStatus{"web": {Managed: true, Revision: rev, Resource: "stable-web", State: "healthy"}}}
	must(t, w.save(endpointsFile, prior))
	write(t, s.file("version-web"), rev)
	for _, args := range []Object{nil, {"restart": []string{"web"}}} {
		s.refused("ops", "ops plan", args, "ON_DEMAND_REQUIRED")
	}
	s.refused("ops", "ops plan", Object{"targets": []runTarget{{ID: "new", Source: runSource{Kind: "baseline"}}}}, "仍在使用")
	s.refused("ops", "ops choose", Object{"plan": s.ok("ops", "ops discover", nil)["plan"], "services": Object{"web": "native"}, "confirm": true}, "运行中")
	file := filepath.Join(old, "main.txt")
	write(t, file, "preserve")
	s.refused("ops", "ops plan", Object{"stop": true}, "PREVIEW_MODIFIED")
	if content(t, file) != "preserve" || content(t, s.file("version-web")) != rev {
		t.Fatal("modified live service")
	}
	write(t, file, "base\n")
	plan := s.ok("ops", "ops plan", Object{"stop": true})
	s.fail("ops", "ops apply", Object{"id": plan["id"]})
	s.ok("ops", "ops apply", Object{"id": plan["id"], "confirm": true, "hosts": []string{"server"}})
	if exists(s.file("version-web")) || gitTest(t, old, "rev-parse", "HEAD") != head || gitTest(t, old, "branch", "--show-current") != branch {
		t.Fatal("legacy checkout changed or service not stopped")
	}
	s.fail("ops", "ops plan", Object{"stop": true})
}

func TestLegacyQueueRequiresExplicitTarget(t *testing.T) {
	s, w, _ := acceptanceProject(t, false)
	r := request{ID: "old", Task: "1", Profile: "local", Criteria: "expected", Cases: []string{"export"}}
	must(t, w.save(acceptanceFile, acceptance{Queue: []queued{{Request: r}}}))
	s.refused("ops", "acceptance start", nil, "instance_id")
	assertField(t, s.ok("lead", "acceptance next", nil), "state", "waiting")
	if got := s.ok("ops", "acceptance start", Object{"instance_id": "release"}); got["active"] != nil {
		t.Fatal(got)
	}
	if got := s.ok("ops", "acceptance start", Object{"instance_id": "release", "requests": []string{"old"}}); got["active"] == nil {
		t.Fatal(got)
	}
}
