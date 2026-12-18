package dm

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type sandbox struct {
	t   *testing.T
	dir string
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func write(t *testing.T, p, s string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(p), 0700))
	must(t, os.WriteFile(p, []byte(s), 0600))
}
func content(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	must(t, err)
	return string(b)
}
func gitTest(t *testing.T, p string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = p
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}
func lab(t *testing.T) sandbox {
	t.Helper()
	dir := t.TempDir()
	for _, n := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL", "GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_DIR", "GIT_COMMON_DIR"} {
		t.Setenv(n, "")
		must(t, os.Unsetenv(n))
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
	t.Setenv("DEV_MGMT_HOME", filepath.Join(dir, "identities"))
	write(t, os.Getenv("GIT_CONFIG_GLOBAL"), "[user]\n name = Wrong Default\n email = wrong@example.invalid\n[core]\n autocrlf = false\n")
	root := filepath.Join(dir, "project 测试")
	must(t, os.MkdirAll(root, 0700))
	root, err := canonical(root)
	must(t, err)
	return sandbox{t, root}
}
func (s sandbox) invoke(actor, op string, input Object, wantOK bool) Object {
	s.t.Helper()
	if input == nil {
		input = Object{}
	}
	b, err := json.Marshal(input)
	must(s.t, err)
	args := append([]string{"--root", s.dir, "--session", actor, "--input", "-"}, strings.Fields(op)...)
	var out bytes.Buffer
	code := Main(args, bytes.NewReader(b), &out)
	var resp Object
	must(s.t, json.Unmarshal(out.Bytes(), &resp))
	if (code == 0) != wantOK || resp["ok"] != wantOK {
		s.t.Fatalf("%s %v -> %s", op, input, out.String())
	}
	if !wantOK {
		return resp
	}
	result, ok := resp["data"].(Object)
	if !ok {
		s.t.Fatalf("expected object: %s", out.String())
	}
	return result
}
func (s sandbox) ok(actor, op string, input Object) Object {
	s.t.Helper()
	return s.invoke(actor, op, input, true)
}
func (s sandbox) fail(actor, op string, input Object) Object {
	s.t.Helper()
	return s.invoke(actor, op, input, false)
}
func (s sandbox) file(name string) string { return filepath.Join(s.dir, name) }
func (s sandbox) repo(id, b string) string {
	t := s.t
	t.Helper()
	p := s.file("repos/" + id)
	must(t, os.MkdirAll(p, 0700))
	gitTest(t, p, "init", "-q", "-b", b)
	write(t, filepath.Join(p, "main.txt"), "base\n")
	write(t, filepath.Join(p, ".gitignore"), "*.ignored\n")
	gitTest(t, p, "add", ".")
	gitTest(t, p, "commit", "-qm", "fixture")
	return p
}

// Fixture projects use the organize workflow. Explicitly resolve only known
// test branches; any new kind of prompt should fail the setup.
func (s sandbox) initInput(in Object) Object {
	s.t.Helper()
	a := Object{"mode": organizeMode}
	for k, v := range in {
		if k != "confirm" && k != "plan" && k != "answers" {
			a[k] = v
		}
	}
	plan := s.ok("lead", "init plan", a)
	answers := Object{}
	for _, raw := range plan["conflicts"].([]any) {
		q := raw.(Object)
		id := q["id"].(string)
		switch {
		case strings.HasPrefix(id, "root:"):
			answers[id] = "keep" // legacy root-checkout fixtures explicitly test keeping the original here
		case strings.HasPrefix(id, "branch:"):
			answers[id] = "adopt"
			for _, opt := range q["options"].([]any) {
				if opt == "switch_primary" {
					answers[id] = opt
				}
			}
		case strings.HasPrefix(id, "setting:"):
			answers[id] = q["options"].([]any)[0]
		default:
			s.t.Fatalf("unexpected fixture choice %v", q)
		}
	}
	a["plan"], a["answers"], a["confirm"] = plan["plan"], answers, true
	return a
}

func (s sandbox) initProject(in Object) Object {
	s.t.Helper()
	return s.ok("lead", "init apply", s.initInput(in))
}

func (s sandbox) setup(repos Object) Object {
	s.t.Helper()
	s.ok("lead", "identity add", Object{"id": "test", "name": "Tester", "email": "test@example.invalid", "confirm": true})
	return s.initProject(Object{"default_identity": "test", "operations_session": "ops", "catalog": Object{"repositories": repos}})
}
func TestInit(t *testing.T) {
	s := lab(t)
	p := s.repo("app", "main")
	gitTest(t, p, "switch", "-c", "feature")
	write(t, s.file("AGENTS.md"), "initial rules\n")
	write(t, s.file("notes.md"), "my notes")
	s.ok("lead", "init plan", nil)
	s.fail("lead", "init apply", Object{})
	if exists(s.file(meta)) {
		t.Fatal("dry run touched workspace")
	}
	repos := Object{"app": Object{"path": "repos/app"}}
	s.setup(repos)
	if got := gitTest(t, p, "branch", "--show-current"); got != "main" {
		t.Fatal(got)
	}
	req := Object{"moves": []Object{{"from": "notes.md", "to": "docs/research/notes.md"}}, "confirm": true}
	for range 2 {
		s.initProject(req)
	}
	rules := content(t, s.file("AGENTS.md"))
	if rules != "initial rules\n" || content(t, s.file("docs/research/notes.md")) != "my notes" {
		t.Fatal("migration")
	}
	s.fail("lead", "init plan", Object{"mode": organizeMode, "moves": []Object{{"from": "../gitconfig", "to": "docs/g"}}})
	s.fail("other", "identity use", Object{"id": "test", "confirm": true})
	s.fail("lead", "identity add", Object{"id": "test", "name": "other", "email": "other@example.invalid", "confirm": true})
	if got := gitTest(t, p, "config", "user.name"); got != "Wrong Default" {
		t.Fatal("mutated identity", got)
	}
	w, err := openWorkspace(s.dir, "lead")
	must(t, err)
	person, err := w.person("app", "")
	must(t, err)
	t.Setenv("GIT_AUTHOR_EMAIL", "ambient@example.invalid")
	must(t, person.verify(at(p)))
	if person.Name != "Tester" {
		t.Fatal(person)
	}
	before := s.ok("lead", "status", nil)
	unlock, err := w.lock("workspace")
	must(t, err)
	s.fail("ops", "status", nil)
	unlock()
	if !reflect.DeepEqual(before, s.ok("lead", "status", nil)) {
		t.Fatal("status changed")
	}
}
func TestMessage(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	a := Object{"id": "m1", "status": "pending", "target": "ops", "summary": "start"}
	s.ok("lead", "session record", a)
	a["status"] = "sent"
	s.fail("lead", "session record", a)
	a["receipt"] = "receipt1"
	s.ok("lead", "session record", a)
	a["status"] = "pending"
	s.fail("lead", "session record", a)
}
func TestExactRemote(t *testing.T) {
	s := lab(t)
	p := s.repo("app", "release/2.x")
	gitTest(t, p, "tag", "main")
	gitTest(t, p, "branch", "x/release")
	gitTest(t, p, "remote", "add", "origin", p)
	heads := s.ok("lead", "repo inspect", Object{"path": "repos/app", "remote": "origin"})["remote_heads"].(Object)
	if heads["main"] != nil || heads["release/2.x"] == nil {
		t.Fatal(heads)
	}
	s.fail("lead", "init apply", s.initInput(Object{"catalog": Object{"repositories": Object{"app": Object{"path": "repos/app", "primary_branch": "release"}}}}))
	s.setup(Object{"app": Object{"path": "repos/app", "primary_branch": "release/2.x"}})
	if gitTest(t, p, "for-each-ref", "refs/remotes") != "" {
		t.Fatal("automatic fetch")
	}
}
