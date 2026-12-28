package dm

import "testing"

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
