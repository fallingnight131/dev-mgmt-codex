package dm

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mockInstance(in hookInput, enc *json.Encoder) error {
	id := in.Instance
	if os.Getenv("DEV_MGMT_INSTANCE_ID") != id || !strings.Contains(os.Getenv("DEV_MGMT_LOG_DIR"), id) {
		return fmt.Errorf("wrong instance directory")
	}
	path := "running-" + id + "-" + in.Service
	scenario, _ := os.ReadFile("scenario-" + id)
	if id == "stack" && in.Action != "probe" {
		f, e := os.OpenFile("actual-calls", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintf(f, "%s %s\n", in.Service, in.Action)
		f.Close()
		if e != nil {
			return e
		}
	}
	switch in.Action {
	case "build":
		if string(scenario) == "build fail" || in.Directories["web"] == "" || in.BuildKey == "" {
			return fmt.Errorf("bad build")
		}
		path := "artifacts/builds/" + in.Service + "-" + in.BuildKey + "-" + in.Lease
		if e := os.MkdirAll("artifacts/builds", 0700); e != nil {
			return e
		}
		if e := os.WriteFile(path, []byte(in.BuildKey), 0600); e != nil {
			return e
		}
		return enc.Encode(buildOutput{path, digest([]byte(in.BuildKey))})
	case "probe":
		b, e := os.ReadFile(path)
		p := probe{State: "absent"}
		if e == nil {
			p = probe{State: "healthy", Resource: path, Owner: id, Revision: string(b), URL: fmt.Sprintf("http://127.0.0.1:%d", in.Port)}
		}
		if id == "stack" && in.Service == "web" && e == nil {
			d, _ := os.ReadFile("web-root")
			p.Directory = string(d)
		}
		if string(scenario) == "foreign" {
			p.State = "healthy"
			p.Owner = "foreign"
		}
		if string(scenario) == "wrong resources" {
			in.Uses = []resourceUse{{Kind: "database", Key: "another"}}
		}
		if string(scenario) == "wrong upstream" {
			in.Dependencies = nil
		}
		if string(scenario) == "wrong port" {
			in.Port++
		}
		if string(scenario) == "wrong identity" {
			p.Resource = "running-a-web"
		}
		if string(scenario) == "occupied" {
			p.Occupied = true
		}
		p.Runtime = in.Runtime
		if string(scenario) == "missing runtime" {
			p.Runtime = ""
		}
		if string(scenario) == "wrong runtime" {
			p.Runtime = "docker"
		}
		return enc.Encode(struct {
			probe
			Resources    []resourceUse              `json:"resources"`
			Port         int                        `json:"port"`
			Dependencies map[string]serviceEndpoint `json:"dependencies"`
		}{p, in.Uses, in.Port, in.Dependencies})
	case "start", "reload", "deploy":
		if id == "stack" && in.Service == "web" {
			if e := os.WriteFile("web-root", []byte(in.Directories["web"]), 0600); e != nil {
				return e
			}
		}
		if id == "stack" && in.Service == "api" {
			if in.Output == nil {
				return fmt.Errorf("missing artifact")
			}
			data, e := os.ReadFile(in.Output.Path)
			if e != nil || string(data) != in.BuildKey {
				return fmt.Errorf("artifact mismatch")
			}
		}
		if string(scenario) == "record runtime" {
			if err := os.WriteFile("runtime-"+id+"-"+in.Service, []byte(strings.Join([]string{in.Runtime, in.Mode, in.Database, in.Host}, "/")), 0600); err != nil {
				return err
			}
		}
		for repo, dir := range in.Directories {
			b, e := os.ReadFile(filepath.Join(dir, "main.txt"))
			if e != nil {
				return e
			}
			if e = os.WriteFile("observed-"+id+"-"+repo, b, 0600); e != nil {
				return e
			}
		}
		if e := os.WriteFile(path, []byte(in.Revision), 0600); e != nil {
			return e
		}
		if string(scenario) == "fail" {
			return fmt.Errorf("failed after write")
		}
	case "stop":
		return os.Remove(path)
	case "rollback":
		if in.Previous == "" {
			return os.Remove(path)
		}
		return os.WriteFile(path, []byte(in.Previous), 0600)
	}
	return nil
}

func instanceLab(t *testing.T, names ...string) (sandbox, *workspace) {
	t.Helper()
	s := lab(t)
	m := Object{}
	for _, id := range names {
		s.repo(id, "main")
		m[id] = Object{"path": "repos/" + id}
	}
	s.setup(m)
	setupOps(s)
	w := s.workspace("ops")
	configureInstance(t, w, names, []resourceUse{{"sso", "one", "exclusive", "acceptance"}}, 0)
	return s, w
}

func configureInstance(t *testing.T, w *workspace, names []string, resources []resourceUse, port int) {
	t.Helper()
	var cat struct{ Services map[string]service }
	must(t, w.read("services.yaml", &cat))
	v := cat.Services["web"]
	v.Update = "hot_reload"
	v.Build = names
	v.Actions["reload"] = v.Actions["start"]
	cat.Services["web"] = v
	must(t, w.save("services.yaml", cat))
	must(t, w.save("environments.yaml", Object{"environments": Object{"server": environment{Kind: "local"}}}))
	b := placement{Host: "server", Source: "workspace", Runtime: "native", Port: port, Resources: resources}
	if port != 0 {
		b.PortEnd = port + 10
	}
	must(t, w.save("operations/profiles/local.yaml", Object{"name": "自建数据库版", "aliases": []string{"本机"}, "services": Object{"web": b}}))
	spec, e := w.spec("local")
	must(t, e)
	_, e = trustOps(w, opsArgs{Hash: spec.Hash, Confirm: true, Automatic: true})
	must(t, e)
}
func instanceTarget(id string, tasks ...string) runTarget {
	t := runTarget{ID: id, Profile: "local", Source: runSource{Kind: "worktrees", Content: "working"}}
	for _, id := range tasks {
		t.Source.Items = append(t.Source.Items, sourceItem{Task: id})
	}
	return t
}
func applyTargets(s sandbox, action string, targets ...runTarget) Object {
	s.t.Helper()
	p := s.ok("ops", "ops plan", Object{"action": action, "targets": targets})
	if p["state"] != "planned" {
		s.t.Fatalf("unexpected plan: %+v", p)
	}
	return s.ok("ops", "ops apply", Object{"id": p["id"], "hosts": p["scope"].(Object)["confirm_hosts"], "confirm": true})
}

func TestInstanceParallelAndStop(t *testing.T) {
	s, w := instanceLab(t, "web")
	configureInstance(t, w, []string{"web"}, []resourceUse{{"worker", "queue-{instance}", "exclusive", ""}}, 35540)
	s.create("1", "web")
	s.create("2", "web")
	a, b := instanceTarget("a", "1"), instanceTarget("b", "2")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "left")
	write(t, filepath.Join(s.tree("2", "web"), "main.txt"), "right")
	opts := s.ok("ops", "ops resolve", nil)
	assertField(t, opts, "state", "needs_choice")
	assertField(t, s.ok("ops", "ops resolve", Object{"targets": []runTarget{a, b}}), "state", "ready")
	if exists(s.file(meta + "/operations/preview.yaml")) {
		t.Fatal("enrolled")
	}
	s.fail("lead", "ops plan", Object{"targets": []runTarget{a, b}})
	applyTargets(s, "start", a, b)
	live, e := w.instances()
	must(t, e)
	if len(live) != 2 || live["a"].Run.Ports["web"] == live["b"].Run.Ports["web"] || content(t, s.file("observed-a-web")) != "left" || content(t, s.file("observed-b-web")) != "right" {
		t.Fatal(live)
	}
	if refs := gitTest(t, s.file("repos/web"), "for-each-ref", "refs/dev-mgmt/snapshots"); refs != "" {
		t.Fatal(refs)
	}
	if exists(s.file(meta+"/"+previewFile)) || exists(s.file("worktrees/integration/a")) {
		t.Fatal("implicit integration")
	}
	rev := content(t, s.file("running-b-web"))
	applyTargets(s, "restart", runTarget{ID: "a"})
	applyTargets(s, "stop", runTarget{ID: "a"})
	if exists(s.file("running-a-web")) || content(t, s.file("running-b-web")) != rev {
		t.Fatal("wrong stop")
	}
}

func TestInstanceCombineAndSaved(t *testing.T) {
	s, w := instanceLab(t, "web", "api")
	s.create("1", "web", "api")
	s.create("2", "api")
	write(t, filepath.Join(s.tree("1", "web"), "main.txt"), "frontend")
	write(t, filepath.Join(s.tree("1", "api"), "other.txt"), "one")
	write(t, filepath.Join(s.tree("2", "api"), "main.txt"), "two")
	target := instanceTarget("combo", "1", "2")
	target.Fixed = true
	applyTargets(s, "start", target)
	path := s.file("worktrees/integration/combo/api")
	if content(t, filepath.Join(path, "other.txt")) != "one" || content(t, filepath.Join(path, "main.txt")) != "two" {
		t.Fatal("missing combination")
	}
	live, e := w.instances()
	must(t, e)
	saved := live["combo"].Version
	write(t, filepath.Join(s.tree("2", "api"), "main.txt"), "next")
	applyTargets(s, "update", runTarget{ID: "combo"})
	if content(t, filepath.Join(path, "main.txt")) != "next" {
		t.Fatal("stale")
	}
	applyTargets(s, "start", runTarget{ID: "prior", Source: runSource{Kind: "saved", Version: saved}})
	if content(t, s.file("observed-prior-api")) != "two" {
		t.Fatal("lost saved version")
	}
}
