package dm

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The isolated docker binary only accepts local, read-only inventory commands.
func fixtureDocker(args []string) int {
	if slices.Equal(args, []string{"context", "inspect", "--format", "{{.Endpoints.docker.Host}}"}) {
		if os.Getenv("DM_TEST_SOCKET") == "" {
			return 3
		}
		fmt.Println(os.Getenv("DM_TEST_SOCKET"))
		return 0
	}
	if len(args) != 6 || !strings.HasPrefix(args[0], "--host=") || !slices.Equal(args[1:5], []string{"container", "ls", "--all", "--format"}) || os.Getenv("DOCKER_CONTEXT") != "" || os.Getenv("DOCKER_HOST") != "" || strings.Contains(args[5], "Env") || os.Getenv("DM_TEST_ROWS") == "" {
		return 2
	}
	fmt.Print(os.Getenv("DM_TEST_ROWS"))
	return 0
}

func TestRuntimeInventory(t *testing.T) {
	s := lab(t)
	fixtureTools(t, "docker")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DM_TEST_SOCKET", "")
	t.Setenv("DM_TEST_ROWS", "")
	w := &workspace{Root: s.file(".")}
	roots := []string{".", "repos/bidding-system"}
	check := func(want string) []containerHint {
		t.Helper()
		state, items := w.dockerInventory(roots)
		if state != want {
			t.Fatal(state, items)
		}
		return items
	}
	check("unavailable")
	t.Setenv("DOCKER_HOST", "ssh://server.invalid")
	check("nonlocal_skipped")
	t.Setenv("DOCKER_CONTEXT", "desktop")
	t.Setenv("DM_TEST_SOCKET", "unix:///var/run/docker.sock")
	check("unavailable")
	t.Setenv("DM_TEST_ROWS", strings.Join([]string{
		"malformed",
		"another-service|running|||",
		"bidding-system-dev-local-worker|exited|||",
		"bidding-system2-db|created|||",
		"unrelated|exited|bidding-system|api|" + t.TempDir(),
		"compose-worker|running|local|worker|" + s.file("repos/bidding-system"),
		"db|running|bidding-system|../bad|",
		"bad name|running|||",
	}, "\n"))
	items := check("checked")
	if len(items) != 3 || items[0].Match != "name_only" || items[0].State != "exited" || items[1].Match != "workspace" || items[1].Runtime != "compose" || items[2].Service != "" {
		t.Fatal(items)
	}
	d := w.runtimeEvidence(roots, true)
	if !slices.Equal(d.Candidates["worker"], []string{"compose"}) {
		t.Fatal(d)
	}
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "npipe:////./pipe/docker_engine")
	check("checked")
	p, e := exec.LookPath("docker")
	must(t, e)
	w.Root = filepath.Dir(p)
	check("unavailable")
	t.Setenv("PATH", t.TempDir())
	check("unavailable")
}

func TestRuntimeDiscovery(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	write(t, s.file("repos/web/README.md"), "API 本机运行，Worker 通过 Docker。web 用 pnpm dev；Temporal 本地进程\nWorker Docker compose up\n")
	write(t, s.file("repos/web/AGENTS.md"), "worker 使用 Docker 运行")
	write(t, s.file("repos/web/Justfile"), "worker-dev:\n    docker run worker\napi:\n    cargo run --bin api\nlaunch:\n    docker compose up\n")
	write(t, s.file("repos/web/Dockerfile"), "FROM scratch")
	write(t, s.file("repos/web/Dockerfile.api"), "FROM scratch")
	write(t, s.file("repos/web/deploy/docker-compose.dev.yml"), "services:\n  api: {}\n  'bad/key': {}\n  web:\n    environment:\n      - FAKE=do-not-return\n")
	write(t, s.file("repos/web/scripts/local/start-pg.sh"), "docker start postgres\n# worker.exe\n")
	write(t, s.file("repos/web/scripts/run-missing.sh"), strings.Repeat("x", 512<<10+1))
	write(t, s.file("repos/web/compose.yaml"), "bad: [")
	write(t, s.file("repos/web/.env"), "never-return")
	write(t, s.file("repos/web/scripts/Secrets/start.sh"), "docker run redis")
	write(t, s.file("worktrees/tasks/1/web/run-local.cmd"), "docker.exe run mysql")
	launch := s.file(meta + "/operations/scripts/dev/start-dev.ps1")
	write(t, launch, "Start-Process worker.exe\nworker.exe --fixture do-not-return\n")
	write(t, s.file(meta+"/operations/scripts/api.ps1"), "Start-Process api.exe")
	external := t.TempDir()
	write(t, filepath.Join(external, "worker.sh"), "docker run redis")
	linkDir(t, external, s.file("repos/web/scripts/linked"))
	w := s.workspace("lead")
	d, e := w.discover(runtimeArgs{Tasks: []string{"1"}})
	must(t, e)
	if d.State != "setup_required" || d.Docker != "not_checked" || len(d.Review) < 3 || !slices.Contains(d.Conflicts, "worker") || !slices.Equal(d.Candidates["worker"], []string{"compose", "docker", "native"}) || !slices.Equal(d.Candidates["mysql"], []string{"docker"}) || !slices.Contains(d.Candidates["web"], "native") || len(d.Candidates["redis"]) != 0 {
		t.Fatalf("bad evidence %+v", d)
	}
	raw, e := json.Marshal(d)
	must(t, e)
	for _, v := range []string{"do-not-return", "never-return", "bad/key", "Start-Process", s.file(".")} {
		if strings.Contains(string(raw), v) {
			t.Fatalf("leaked: %q", v)
		}
	}
	if !strings.Contains(string(raw), "start-dev.ps1") || !strings.Contains(string(raw), "Dockerfile.api") {
		t.Fatal("missed historical launch evidence")
	}
	before := d.Stamp
	write(t, launch, "Start-Process api.exe")
	d, e = w.discover(runtimeArgs{Tasks: []string{"1"}})
	must(t, e)
	if d.Stamp == before {
		t.Fatal("changes not detected")
	}
	for _, name := range []string{"README.md", "Dockerfile.dev", "AGENTS.md", "Makefile", "justfile", "start-worker.ps1", "run-api.cmd", "dev.sh", "compose.yml", "docker-compose.test.yaml", "launch.bash", "worker.py"} {
		if !runtimeCandidate(name) {
			t.Fatal(name)
		}
	}
	for _, name := range []string{"service.log", "compose.env", "my.env", "prod.key", "other.txt", "launch.json"} {
		if runtimeCandidate(name) {
			t.Fatal(name)
		}
	}
}

func TestInitInventoryHints(t *testing.T) {
	s := lab(t)
	write(t, s.file("compose.yaml"), "services:\n  worker: {}\n")
	write(t, s.file("start-dev.ps1"), "Start-Process worker.exe\n")
	got := s.ok("lead", "init plan", nil)["runtime_evidence"].(Object)
	if got["docker"] != "not_checked" || !slices.Equal(got["conflicts"].([]any), []any{"worker"}) || exists(s.file(meta)) {
		t.Fatal("failed static inventory", got)
	}
	fixtureTools(t, "docker")
	t.Setenv("DOCKER_HOST", "tcp://example.invalid")
	t.Setenv("DOCKER_CONTEXT", "")
	got = s.ok("lead", "init plan", Object{"containers": true})["runtime_evidence"].(Object)
	if got["docker"] != "nonlocal_skipped" || exists(s.file(meta)) {
		t.Fatal(got)
	}
	for i := 0; i < 98; i++ {
		write(t, s.file(fmt.Sprintf("start-%03d.sh", i)), "docker run redis\n")
	}
	w := &workspace{Root: s.file(".")}
	d := w.runtimeEvidence([]string{".", "."}, false)
	if !slices.Contains(d.Review, "扫描达到 96 文件上限") {
		t.Fatal(d.Review)
	}
	_, e := w.manifestBytes("../outside")
	wantError(t, e, "")
}

func TestParameterizedLaunchers(t *testing.T) {
	var d runtimeEvidence
	d.inspect(".justfile", []byte("worker image='app:dev' name='job':\n    docker run {{image}}\n"))
	d.inspect("start-dev.ps1", []byte(`foreach ($name in 'Web', 'API', 'Worker') {
    Start-DevService $name "$dir\$name.exe"
}
foreach ($id in @('postgres','redis')) {
    # Start-Process "$id.exe"
    Stop-Service $id
}
Start-Process "$id.exe"
foreach ($x in $values) {}
`))
	d.summarize()
	if !slices.Equal(d.Conflicts, []string{"worker"}) || !slices.Equal(d.Candidates["api"], []string{"native"}) || len(d.Candidates["redis"])+len(d.Candidates["postgres"]) != 0 {
		t.Fatal(d)
	}
}
