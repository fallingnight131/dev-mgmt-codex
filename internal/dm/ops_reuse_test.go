package dm

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOpsReuseVerified(t *testing.T) {
	s, w := instanceLab(t, "web")
	s.create("1", "web")
	tree := s.tree("1", "web")
	a, b := instanceTarget("a", "1"), instanceTarget("b", "1")
	resolve := func(target runTarget, want string) Object {
		t.Helper()
		resp := s.ok("ops", "ops resolve", Object{"targets": []runTarget{target}})
		if resp["state"] != "ready" {
			t.Fatal(resp["questions"])
		}
		advice := resp["reuse"].(Object)[target.ID].(Object)
		if advice["state"] != want {
			t.Fatalf("%v (wanted %s)", advice, want)
		}
		return advice
	}
	resolve(a, "unverified")
	applyTargets(s, "start", a)
	resolve(a, "reusable")
	write(t, filepath.Join(tree, "main.txt"), "business UI")
	resolve(a, "reusable")
	if resolve(b, "parameters_changed")["verified_instance"] != "a" {
		t.Fatal("missing previous instance")
	}
	fixed := b
	fixed.Fixed = true
	resolve(fixed, "check_at_plan")
	write(t, filepath.Join(tree, "package.json"), "{}\n")
	if !strings.Contains(fmt.Sprint(resolve(a, "structure_changed")["changed"]), "web") {
		t.Fatal("missing repository")
	}
	state, e := w.instances()
	must(t, e)
	advice, e := w.updateInstance(state["a"])
	must(t, e)
	if advice != "review" {
		t.Fatal("watcher launched a changed structure")
	}
	req := Object{"action": "update", "targets": []runTarget{{ID: "a"}}}
	p := s.ok("ops", "ops plan", req)
	if p["scope"].(Object)["reuse"].(Object)["a"].(Object)["state"] != "structure_changed" {
		t.Fatal("missing prompt")
	}
	s.fail("ops", "ops apply", Object{"id": p["id"]})
	write(t, filepath.Join(tree, "package.json"), "{\"updated\":true}\n")
	s.fail("ops", "ops apply", Object{"id": p["id"], "confirm": true, "hosts": []string{"server"}})
	applyTargets(s, "update", runTarget{ID: "a"})
	resolve(a, "reusable")
	applyTargets(s, "stop", runTarget{ID: "a"})
	resolve(a, "reusable")
	resolve(b, "parameters_changed")
	spec, e := w.spec("local")
	must(t, e)
	src := s.file(meta + "/operations/scripts/" + spec.Services["web"].Actions["start"][0])
	// Replace the executable as a new file. Linux can still hold the last
	// probe's executable open for a moment after the process exits.
	must(t, replaceFile(src, []byte("test-only script replacement"), func(path string) error {
		return os.Chmod(path, 0700)
	}))
	review := resolve(a, "review_required")
	if !strings.Contains(fmt.Sprint(review["changed"]), "script/") {
		t.Fatal(review)
	}
	s.fail("ops", "ops plan", Object{"targets": []runTarget{a}})
}

func TestOpsReuseReview(t *testing.T) {
	s, w := instanceLab(t, "web")
	x, e := w.spec("")
	must(t, e)
	if !w.reviewProfile(x).Trusted {
		t.Fatal("trust lost")
	}
	x.Placements["worker"] = x.Placements["web"]
	x.Services["worker"] = x.Services["web"]
	p := x.Placements["web"]
	p.Port = 28191
	x.Placements["web"] = p
	writeOpsConfig(t, w, x)
	write(t, s.file(meta+"/local/connections.yaml"), "connections: {}\n# changed\n")
	inspect := s.ok("lead", "ops inspect", nil)
	review := inspect["review"].(Object)
	changes := fmt.Sprint(review["changed"])
	for _, v := range []string{"connections", "placement/worker", "placement/web", "service/worker"} {
		if !strings.Contains(changes, v) {
			t.Fatal(changes)
		}
	}
	if review["trusted"] != false {
		t.Fatal(changes)
	}
	y, e := w.spec("")
	must(t, e)
	if _, _, e = w.trusted(""); e == nil {
		t.Fatal("accepted changed service")
	}
	must(t, w.save("local/trust/local.yaml", trust{Hash: x.Hash}))
	if !slices.Equal(w.reviewProfile(y).Changed, []string{"profile_hash"}) {
		t.Fatal("missing legacy re-review")
	}
	must(t, w.save("local/trust/local.yaml", trust{Hash: y.Hash}))
	if !w.reviewProfile(y).Trusted {
		t.Fatal("old receipt invalidated")
	}
	must(t, os.Rename(s.file(meta+"/local/trust/local.yaml"), s.file("prior.yaml")))
	if w.reviewProfile(y).Trusted {
		t.Fatal("trusted missing receipt")
	}
	if !slices.Equal(diffParts(map[string]string{"removed": "a"}, nil), []string{"removed"}) {
		t.Fatal("deletion")
	}
	if a := adviseReuse(y, runTarget{ID: "a"}, instances{"a": {Version: "running", Config: "previous"}}, nil, profileReview{Trusted: true}); a.State != "binding_changed" {
		t.Fatal(a)
	}
}

func TestOpsReuseMarkers(t *testing.T) {
	s, w := instanceLab(t, "web")
	spec, e := w.spec("")
	must(t, e)
	svc := spec.Services["web"]
	for _, file := range []string{".env", "../outside", "folder/*", "a[b]", "secret.key", "dir//file", "/abs", "x\\y"} {
		svc.Structure = map[string][]string{"web": {file}}
		if validateStructure(svc) == nil {
			t.Fatal(file)
		}
	}
	svc.Structure = map[string][]string{"other": {"worker.yaml"}}
	spec.Services["web"] = svc
	writeOpsConfig(t, w, spec)
	if _, e = w.spec(""); e == nil {
		t.Fatal("unknown input")
	}
	svc.Structure = map[string][]string{"web": {"worker/launch.yaml"}}
	spec.Services["web"] = svc
	writeOpsConfig(t, w, spec)
	spec, e = w.spec("")
	must(t, e)
	run := &instanceRun{Directories: map[string]string{"web": "repos/web"}, Direct: map[string]string{"web": "x"}}
	before, e := w.structure(spec, run)
	must(t, e)
	p := s.file("repos/web/worker/launch.yaml")
	write(t, p, "queues: 2\n")
	after, e := w.structure(spec, run)
	must(t, e)
	if after["web"] == before["web"] {
		t.Fatal("missed structure")
	}
	d := s.file("repos/web/Dockerfile")
	must(t, os.Mkdir(d, 0700))
	if _, e = w.structure(spec, run); e == nil {
		t.Fatal("directory as manifest")
	}
	run.Direct = nil
	if _, e = w.structure(spec, run); e == nil {
		t.Fatal("missing commit")
	}
	run.Code.Heads = map[string]string{"web": strings.Repeat("f", 40)}
	if _, e = w.structure(spec, run); e == nil {
		t.Fatal("missing tree")
	}
	run.Directories = map[string]string{"bad": "repos/bad"}
	run.Code.Heads["bad"] = strings.Repeat("a", 40)
	if _, e = w.structure(spec, run); e == nil {
		t.Fatal("missing repo")
	}
	run.Direct = map[string]string{"bad": "yes"}
	run.Directories["bad"] = "../invalid"
	if _, e = w.structure(spec, run); e == nil {
		t.Fatal("unsafe path")
	}
}
