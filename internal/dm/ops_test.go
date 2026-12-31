package dm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if os.Getenv("DM_TEST_TOOLS") == "isolated" && strings.EqualFold(strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), "docker") {
		os.Exit(fixtureDocker(os.Args[1:]))
	}
	if os.Getenv("DM_TEST_TOOLS") == "isolated" && len(os.Args) > 1 && os.Args[1] == "api" {
		os.Exit(fixtureAPI())
	}
	if len(os.Args) == 2 && os.Args[1] == "mock-service" && os.Getenv("DEV_MGMT_ROOT") != "" {
		if e := mockService(); e != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
func mockService() error {
	var in hookInput
	if e := json.NewDecoder(os.Stdin).Decode(&in); e != nil {
		return e
	}
	if in.Host != "server" {
		return fmt.Errorf("invalid target")
	}
	enc := json.NewEncoder(os.Stdout)
	if in.Instance != "" && in.Instance != "release" && in.Service != "" {
		return mockInstance(in, enc)
	}
	raw, _ := os.ReadFile("scenario")
	scenario := string(raw)
	if in.Action == "probe" {
		switch scenario {
		case "workspace outputs":
			return mockProjectOutputs(in, enc)
		case "bad schema":
			return enc.Encode(Object{"unknown_field": true})
		case "no json":
			_, e := fmt.Fprint(os.Stdout, "malformed")
			return e
		case "oversize":
			return enc.Encode(probe{State: "absent", Owner: strings.Repeat("a", 129<<10)})
		case "slow":
			time.Sleep(10 * time.Second)
		case "leaked":
			return enc.Encode(probe{State: "absent", Owner: fmt.Sprint(in.Credential)})
		case "missing resource":
			return enc.Encode(probe{State: "healthy", Revision: "ready"})
		case "invalid url":
			return enc.Encode(probe{State: "healthy", Resource: "svc", Revision: "1", URL: "https://name:fixture@host.invalid"})
		case "occupied":
			return enc.Encode(probe{State: "healthy", Resource: "svc", Revision: "1", Owner: in.Instance, Runtime: in.Runtime, Occupied: true})
		case "probe fails":
			fmt.Fprint(os.Stderr, "private failure details")
			return fmt.Errorf("probe failed")
		case "filtered env":
			if os.Getenv("DM_TEST_PRIVATE") != "" || os.Getenv("DEV_MGMT_ROOT") == "" || in.Credential == nil {
				return fmt.Errorf("unexpected environment or credential")
			}
			return enc.Encode(probe{State: "absent"})
		}
	}
	if in.Service == "" {
		if scenario == "refuse lease" {
			return enc.Encode(Object{"ok": false})
		}
		p := "lock"
		switch in.Action {
		case "acquire", "pin":
			f, e := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if e != nil {
				return e
			}
			if _, e = f.WriteString(in.Lease); e != nil {
				return e
			}
			if e = f.Close(); e != nil {
				return e
			}
			if scenario == "lost lease receipt" {
				return fmt.Errorf("reply lost after taking lease")
			}
			if scenario == "empty lease receipt" {
				return enc.Encode(Object{})
			}
			if in.Action == "pin" && scenario == "changed on pin" {
				if e := os.WriteFile("version-web", []byte("another-deployment"), 0600); e != nil {
					return e
				}
			}
			if in.Action == "acquire" {
				switch scenario {
				case "changed after lock":
					if e := os.WriteFile("version-web", []byte("somebody-else"), 0600); e != nil {
						return e
					}
				case "invalidated trust":
					if e := os.WriteFile(meta+"/local/connections.yaml", []byte("new: target"), 0600); e != nil {
						return e
					}
				case "changed build":
					if e := os.WriteFile("artifacts/builds/fixture.bin", []byte("changed"), 0600); e != nil {
						return e
					}
				}
			}
		case "release", "unpin":
			if scenario == "release fails" {
				return fmt.Errorf("lease still held")
			}
			data, e := os.ReadFile(p)
			if os.IsNotExist(e) {
				last, err := os.ReadFile("released")
				if err == nil && string(last) == in.Lease {
					return enc.Encode(Object{"ok": true})
				}
			}
			if e != nil || string(data) != in.Lease {
				return fmt.Errorf("owner mismatch")
			}
			if e = os.WriteFile("released", data, 0600); e != nil {
				return e
			}
			if e = os.Remove(p); e != nil {
				return e
			}
		default:
			return fmt.Errorf("invalid lease")
		}
		return enc.Encode(Object{"ok": true})
	}
	p := "version-" + in.Service
	switch in.Action {
	case "probe":
		current, e := os.ReadFile(p)
		if os.IsNotExist(e) {
			return enc.Encode(probe{State: "absent"})
		}
		if e != nil {
			return e
		}
		reply := probe{State: "healthy", Resource: "stable-" + in.Service, Owner: in.Instance, Runtime: in.Runtime, Revision: string(current), URL: "http://127.0.0.1:8000"}
		if exists("replaced") {
			if scenario == "owner replaced" {
				reply.Owner = "other"
			} else {
				reply.Resource = "other-instance"
			}
		}
		return enc.Encode(reply)
	case "build":
		if scenario == "recipe" && (in.Recipe == nil || in.Recipe.Module != "app" || os.Getenv("CARGO_INCREMENTAL") != "0" || os.Getenv("DEV_MGMT_BUILD_RECIPE") != "daily") {
			return fmt.Errorf("expected shared build recipe")
		}
		if scenario == "build fails" {
			return fmt.Errorf("build failure")
		}
		name := "artifacts/builds/" + in.Revision + ".bin"
		if scenario == "bad checksum" {
			return enc.Encode(buildOutput{name, digest([]byte("other"))})
		}
		if scenario == "changed build" {
			name = "artifacts/builds/fixture.bin"
		}
		if e := os.WriteFile(name, []byte(in.Revision), 0600); e != nil {
			return e
		}
		return enc.Encode(buildOutput{name, digest([]byte(in.Revision))})
	case "deploy", "reload", "start":
		if in.Output == nil || !exists(in.Output.Path) {
			return fmt.Errorf("missing build")
		}
		if !exists("lock") && in.Address != "local.invalid" {
			return fmt.Errorf("missing lease")
		}
		if scenario == "before mutation" {
			return fmt.Errorf("failed before deploy")
		}
		if e := os.WriteFile(p, []byte(in.Revision), 0600); e != nil {
			return e
		}
		switch scenario {
		case "owner replaced", "resource replaced":
			if e := os.WriteFile("replaced", []byte("new"), 0600); e != nil {
				return e
			}
			return fmt.Errorf("concurrent change")
		case "new owner":
			if e := os.WriteFile(p, []byte("new-owner"), 0600); e != nil {
				return e
			}
			return fmt.Errorf("lost update")
		case "unhealthy after":
			return os.WriteFile("scenario", []byte("missing resource"), 0600)
		case "wrong revision":
			return os.WriteFile(p, []byte("other-version"), 0600)
		case "rollback fails", "rollback lies":
			return fmt.Errorf("failed after deploy")
		}
		if exists("fail") || scenario == "fail "+in.Service {
			return fmt.Errorf("fail after deploy")
		}
		return nil
	case "rollback":
		if exists("rollback-order") {
			old, e := os.ReadFile("rollback-order")
			if e != nil {
				return e
			}
			if e = os.WriteFile("rollback-order", append(old, in.Service+"\n"...), 0600); e != nil {
				return e
			}
		}
		if scenario == "rollback fails" {
			return fmt.Errorf("restore failure")
		}
		if scenario == "rollback lies" {
			return nil
		}
		if in.Previous == "" {
			return os.Remove(p)
		}
		return os.WriteFile(p, []byte(in.Previous), 0600)
	case "stop":
		if scenario == "stop lies" {
			return nil
		}
		return os.Remove(p)
	}
	return fmt.Errorf("unexpected action")
}
func setupOps(s sandbox) {
	t := s.t
	name := "fixture"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe, e := os.Executable()
	must(t, e)
	must(t, copyNew(exe, s.file(meta+"/operations/scripts/"+name)))
	if runtime.GOOS != "windows" {
		must(t, os.Chmod(s.file(meta+"/operations/scripts/"+name), 0700))
	}
	action := []string{name, "mock-service"}
	svc := service{Build: []string{"web"}, Update: "build_and_restart", Actions: commands{"probe": action, "deploy": action, "build": action, "start": action, "rollback": action, "stop": action}}
	host := environment{Address: "fixture.invalid", Kind: "shared", Lease: commands{"acquire": action, "release": action, "pin": action, "unpin": action}}
	must(t, saveYAML(s.file(meta+"/services.yaml"), Object{"services": Object{"web": svc}}))
	must(t, saveYAML(s.file(meta+"/environments.yaml"), Object{"environments": Object{"server": host}}))
	must(t, saveYAML(s.file(meta+"/operations/profiles/local.yaml"), Object{"services": Object{"web": placement{Host: "server", Source: "preview"}}}))
	s.fail("ops", "ops plan", nil)
	config := s.ok("ops", "ops inspect", nil)
	s.ok("ops", "ops trust", Object{"hash": config["hash"], "confirm": true, "automatic": true})
}
func setupManaged(s sandbox) {
	s.t.Helper()
	setupOps(s)
	w := s.workspace("ops")
	spec, e := w.spec("")
	must(s.t, e)
	spec.Placements["web"] = placement{Host: "server", Source: "workspace", Runtime: "native"}
	approveCatalog(s.t, w, spec, true)
}
func TestOps(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	src := filepath.Join(s.tree("1", "web"), "main.txt")
	write(t, src, "v1")
	setupManaged(s)
	input := Object{"targets": []runTarget{instanceTarget("release", "1")}}
	server := s.file("version-web")
	p := s.ok("ops", "ops plan", input)
	apply := Object{"id": p["id"]}
	s.fail("ops", "ops apply", apply)
	apply["confirm"] = true
	apply["hosts"] = []string{"server"}
	write(t, server, "another-user")
	s.fail("ops", "ops apply", apply)
	if content(t, server) != "another-user" {
		t.Fatal("overwrote shared state")
	}
	must(t, os.Remove(server))
	p = s.ok("ops", "ops plan", input)
	apply["id"] = p["id"]
	res := s.ok("ops", "ops apply", apply)
	before := content(t, server)
	if before == "another-user" {
		t.Fatal(res)
	}
	s.fail("ops", "ops apply", apply)
	p = s.ok("ops", "ops plan", input)
	if len(p["scope"].(Object)["confirm_hosts"].([]any)) != 0 {
		t.Fatal("unnecessary prompt")
	}
	s.ok("dev-1", "acceptance request", Object{"instance_id": "release", "task": "1", "criteria": "可访问", "cases": []string{"入口"}})
	b := s.ok("ops", "acceptance start", Object{"instance_id": "release"})["active"].(Object)
	if !exists(s.file("lock")) {
		t.Fatal("no pin")
	}
	s.refused("ops", "ops plan", input, "FROZEN")
	s.ok("dev-1", "acceptance result", Object{"batch": b["id"], "task": "1", "outcome": "passed", "evidence": "访问通过"})
	s.ok("ops", "acceptance finish", Object{"batch": b["id"], "jobs_stopped": true})
	if exists(s.file("lock")) {
		t.Fatal("pin not released")
	}
	write(t, src, "v2")
	if content(t, s.preview("web", "main.txt")) != "v1" {
		t.Fatal("premature switch")
	}
	p = s.ok("ops", "ops plan", input)
	apply["id"] = p["id"]
	write(t, s.file("fail"), "test")
	s.fail("ops", "ops apply", apply)
	if content(t, s.preview("web", "main.txt")) != "v1" || content(t, server) != before || exists(s.file("lock")) {
		t.Fatal("rollback incomplete")
	}
	must(t, os.Remove(s.file("fail")))
	p = s.ok("ops", "ops plan", input)
	apply["id"] = p["id"]
	s.ok("ops", "ops apply", apply)
	if content(t, s.preview("web", "main.txt")) != "v2" || content(t, server) == before {
		t.Fatal("new deployment missing")
	}
	stop := s.ok("ops", "ops plan", Object{"action": "stop", "targets": []runTarget{{ID: "release"}}})
	apply["id"] = stop["id"]
	s.ok("ops", "ops apply", apply)
	if exists(server) {
		t.Fatal("still running")
	}
}
func TestPrivateJSON(t *testing.T) {
	s := lab(t)
	s.setup(Object{})
	args := Object{"ref": "dev.db.pass", "value": "fixture-placeholder", "confirm": true}
	s.fail("ops", "secret put", args)
	p := s.file(meta + "/workspace.yaml")
	write(t, p, strings.Replace(content(t, p), "secrets:\n  enabled: false", "secrets:\n  enabled: true", 1))
	result := s.ok("ops", "secret put", args)
	if strings.Contains(fmt.Sprint(result), "fixture-placeholder") {
		t.Fatal("leak")
	}
	s.fail("ops", "secret put", args)
	s.ok("ops", "secret check", Object{"ref": "dev.db.pass"})
	s.fail("ops", "secret check", Object{"ref": "test.db.pass"})
	var out bytes.Buffer
	if Main([]string{"--root", s.dir, "--session", "ops", "secret", "put", "--json", "{}"}, nil, &out) == 0 {
		t.Fatal("accepted inline secret")
	}
}
