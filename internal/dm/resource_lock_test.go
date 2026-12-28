package dm

import (
	"errors"
	"os"
	"sync"
	"testing"
	"time"
)

func TestIndependentCheckLeases(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1", "web", "api")
	w := s.workspace("dev-1")
	if unlock, err := w.readerLease("../workspace"); err == nil {
		unlock()
		t.Fatal("reader escaped the state directory")
	}
	args, e := parseRun([]string{"--repo", "web", "--isolated", "--service", "lint", "--", "program"})
	must(t, e)
	web, e := w.reserveRun(args)
	must(t, e)
	defer web.release()
	_, e = w.reserveRun(args)
	wantError(t, e, "BUSY")
	args.repo = "api"
	api, e := w.reserveRun(args)
	must(t, e)
	if api.env["DEV_MGMT_LOG_DIR"] == web.env["DEV_MGMT_LOG_DIR"] || api.dir == web.dir {
		t.Fatal("escaped isolation")
	}
	api.release()
	wantError(t, w.runIdle(w.Actor), "RUN_ACTIVE")
	args.isolated = false
	_, e = w.reserveRun(args)
	wantError(t, e, "RUN_ACTIVE")
	web.release()
	must(t, w.runIdle(w.Actor))
	args.isolated = true
	args.Instance = "shared"
	_, e = w.reserveRun(args)
	wantError(t, e, "独立仓库")
	_, e = s.workspace("lead").reserveRun(args)
	wantError(t, e, "独立仓库")
}
func TestResourceLeases(t *testing.T) {
	s, _, _, _ := publishedBranch(t)
	w := s.workspace("dev-1")
	enableParallel(t, s)
	must(t, w.readConfig())
	unlock, e := w.lock("workspace")
	must(t, e)
	unlock = sync.OnceFunc(unlock)
	defer func() { unlock() }()
	gate, e := w.claimResources("git push", []byte(`{"id":"1","repo":"web"}`), &unlock)
	must(t, e)
	defer gate()
	other := s.workspace("lead")
	e = w.external(func() error {
		s.ok("lead", "status brief", nil)
		s.refused("lead", "git precommit", Object{"id": "1", "repo": "web"}, "BUSY")
		s.refused("lead", "acceptance concurrency", Object{"max_concurrency": 1}, "BUSY")
		freed, err := other.claimResources("git fetch", []byte(`{"repo":"other"}`), nil)
		must(t, err)
		freed()
		_, err = other.claimResources("git fetch", nil, nil)
		wantError(t, err, "BUSY")
		ops, err := other.claimResources("ops apply", nil, nil)
		if err == nil {
			ops()
		}
		if err != nil {
			t.Fatal(err)
		}
		// Delay release to exercise re-entry after another short metadata write.
		drop, err := other.lock("workspace")
		must(t, err)
		go func() { time.Sleep(20 * time.Millisecond); drop() }()
		return errInterrupted
	})
	if !errors.Is(e, errInterrupted) {
		t.Fatal(e)
	}
	_, e = w.lock("workspace")
	wantError(t, e, "BUSY")
	_, e = w.git(s.tree("1", "web")).remoteBranches("origin")
	must(t, e)
	f := outsideClient{api: platformFunc(func(m, path string, in, dst any) error { return errInterrupted }), callOutside: w.external}
	wantError(t, f.call("GET", "status", nil, nil), errInterrupted.Error())
}

func TestResourceLeasesWithChildProcesses(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web", "api")
	s.create("1", "web", "api")
	w := s.workspace("dev-1")
	full := runOptions{envArgs: envArgs{Service: "tests"}, repo: "web"}
	global, e := w.reserveRun(full)
	must(t, e)
	limit := Object{"max_concurrency": 2, "legacy_stopped": true}
	limit["plan"] = s.ok("lead", "acceptance concurrency", limit)["plan"]
	limit["confirm"] = true
	s.refused("lead", "acceptance concurrency", limit, "RUN_ACTIVE")
	global.release()
	enableParallel(t, s)
	isolated := full
	isolated.isolated = true
	web, e := w.reserveRun(isolated)
	must(t, e)
	o := s.workspace("lead")
	_, e = o.claimResources("git fetch", []byte(`{"repo":"web"}`), nil)
	wantError(t, e, "BUSY")
	isolated.repo = "api"
	api, e := w.reserveRun(isolated)
	must(t, e)
	api.release()
	_, e = o.reserveRun(runOptions{envArgs: envArgs{Service: "shell"}})
	wantError(t, e, "BUSY")
	unit := scope{Tasks: []string{"1"}, Run: &instanceRun{Code: version{Heads: map[string]string{"web": "head"}}}}
	dep := o.newDeployment(scope{Units: []scope{unit, unit}})
	must(t, dep.save(o))
	payload := []byte(`{"id":"` + dep.ID + `"}`)
	_, e = o.claimResources("ops apply", payload, nil)
	wantError(t, e, "BUSY")
	web.release()
	done, e := o.claimResources("ops apply", payload, nil)
	must(t, e)
	isolated.repo = "web"
	_, e = w.reserveRun(isolated)
	wantError(t, e, "BUSY")
	done()
	unrestricted, e := w.reserveRun(full)
	must(t, e)
	_, e = o.claimResources("git push", []byte(`{"id":"2","repo":"api"}`), nil)
	wantError(t, e, "BUSY")
	s.ok("lead", "status brief", nil)
	unrestricted.release()
	done, e = o.claimResources("ops apply", []byte(`{"id":"missing"}`), nil)
	must(t, e)
	_, e = w.reserveRun(full)
	wantError(t, e, "BUSY")
	done()
	done, e = o.lock("commands")
	must(t, e)
	_, e = w.reserveRun(isolated)
	wantError(t, e, "BUSY")
	done()
	must(t, w.runIdle(w.Actor))
}

func TestResourceLeaseRecoveryBlocked(t *testing.T) {
	s := lab(t)
	setupRepos(s)
	w := s.workspace("lead")
	unlock, e := w.lock("workspace")
	must(t, e)
	unlock = sync.OnceFunc(unlock)
	defer func() { unlock() }()
	release, e := w.claimResources("git fetch", []byte(`{"repo":"web"}`), &unlock)
	must(t, e)
	defer release()
	// Replace the unlocked registry file in this isolated workspace with a
	// directory to simulate a failure to regain write ownership.
	p := s.file(meta + "/state/workspace.lock")
	e = w.external(func() error {
		if e := os.Remove(p); e != nil {
			return e
		}
		return os.Mkdir(p, 0700)
	})
	if e == nil || w.save("unsafe.yaml", Object{"unexpected": true}) == nil || exists(s.file(meta+"/unsafe.yaml")) {
		t.Fatal("wrote without regaining lock")
	}
}
