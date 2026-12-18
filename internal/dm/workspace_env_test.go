package dm

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceEnv(t *testing.T) {
	s := lab(t)
	s.fail("lead", "workspace env", nil)
	if exists(s.file(meta)) {
		t.Fatal("initialized on a read")
	}
	s.setup(nil)
	s.fail("unknown", "workspace env", nil)
	for _, a := range []Object{{"profile": "../other"}, {"service": "../../escape"}, {"service": "C:\\outside"}, {"profile": ".git"}, {"env": Object{"HOME": "x"}}} {
		s.fail("lead", "workspace env", a)
	}
	if exists(s.file(meta + "/local/data")) {
		t.Fatal("invalid input created data directories")
	}
	t.Setenv("DM_TEST_PRIVATE", "unrelated")
	t.Setenv("npm_config_cache", "parent")
	t.Setenv("DOCKER_HOST", "test-docker-context")
	get := func(actor, profile, service string) Object {
		t.Helper()
		result := s.ok(actor, "workspace env", Object{"profile": profile, "service": service})
		if result["root"] != s.dir {
			t.Fatal("wrong root")
		}
		return result["env"].(Object)
	}
	first := get("lead", "", "api")
	if first["DEV_MGMT_DATA_DIR"] != s.file(meta+"/local/data/local/api") || first["DEV_MGMT_LOG_DIR"] != s.file(meta+"/local/logs/local/api") || first["DEV_MGMT_ROOT"] != s.dir {
		t.Fatal(first)
	}
	for name, p := range first {
		if name == "DEV_MGMT_ROOT" {
			continue
		}
		rel, e := filepath.Rel(s.file(meta), p.(string))
		if e != nil || !filepath.IsLocal(rel) {
			t.Fatalf("outside: %s", name)
		}
	}
	for _, key := range []string{"HOME", "USERPROFILE", "DOCKER_HOST", "DOCKER_CONFIG", "DATABASE_URL", "DM_TEST_PRIVATE"} {
		if _, ok := first[key]; ok {
			t.Fatal("overrode inherited state", key)
		}
	}
	for _, key := range []string{"TEMP", "TMP", "TMPDIR", "DEV_MGMT_TMP_DIR"} {
		if first[key] != s.file(meta+"/cache/tmp") {
			t.Fatal(key)
		}
	}
	for _, key := range []string{"DEV_MGMT_DOWNLOAD_DIR", "DEV_MGMT_TMP_DIR", "DEV_MGMT_DATA_DIR", "DEV_MGMT_LOG_DIR", "DEV_MGMT_CACHE_DIR"} {
		if !exists(first[key].(string)) {
			t.Fatal("missing directory", key)
		}
	}
	for _, key := range []string{"pnpm_config_store_dir", "pnpm_config_cache_dir", "pnpm_config_state_dir", "npm_config_cache", "YARN_CACHE_FOLDER", "PIP_CACHE_DIR", "UV_CACHE_DIR", "GOMODCACHE", "GOCACHE", "NUGET_PACKAGES"} {
		if !strings.HasPrefix(first[key].(string), first["DEV_MGMT_CACHE_DIR"].(string)+string(os.PathSeparator)) || exists(first[key].(string)) {
			t.Fatal("tool cache should be lazy", key)
		}
	}
	if os.Getenv("npm_config_cache") != "parent" || os.Getenv("DOCKER_HOST") != "test-docker-context" {
		t.Fatal("changed parent environment")
	}
	db := filepath.Join(first["DEV_MGMT_DATA_DIR"].(string), "local.db")
	write(t, db, "persist")
	for _, pair := range [][2]string{{"local", "worker"}, {"test", "api"}} {
		other := get("ops", pair[0], pair[1])
		if first["DEV_MGMT_DATA_DIR"] == other["DEV_MGMT_DATA_DIR"] || first["pnpm_config_store_dir"] != other["pnpm_config_store_dir"] {
			t.Fatal("unexpected service isolation")
		}
	}
	s.ok("lead", "init apply", Object{"confirm": true})
	if get("ops", "local", "api")["DEV_MGMT_DATA_DIR"] != first["DEV_MGMT_DATA_DIR"] || content(t, db) != "persist" {
		t.Fatal("lost persistent data")
	}
}

func TestWorkspaceEnvBoundaries(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	outside := t.TempDir()
	linkDir(t, outside, s.file(meta+"/cache/packages/pnpm"))
	s.fail("ops", "workspace env", nil)
	if files, e := os.ReadDir(outside); e != nil || len(files) > 0 {
		t.Fatal("followed cache link")
	}
	other := lab(t)
	other.setup(nil)
	path := other.file(meta + "/local/data/local/db")
	write(t, path, "existing")
	other.fail("lead", "workspace env", Object{"service": "db"})
	if content(t, path) != "existing" {
		t.Fatal("overwrote a file")
	}
}

// Run inside the real hook child, including Go's own choice of temp directory.
func mockProjectOutputs(in hookInput, enc *json.Encoder) error {
	root := os.Getenv("DEV_MGMT_ROOT")
	cwd, err := os.Getwd()
	if err != nil || !samePath(root, cwd) || os.Getenv("DOCKER_HOST") != "test-docker-context" || os.Getenv("DM_TEST_PRIVATE") != "" {
		return errors.New("unexpected hook environment")
	}
	if os.Getenv("pnpm_config_store_dir") != filepath.Join(root, meta, "cache", "packages", "pnpm", "store") || os.Getenv("npm_config_cache") != filepath.Join(root, meta, "cache", "packages", "npm") {
		return errors.New("unexpected package cache")
	}
	if !samePath(os.TempDir(), filepath.Join(root, meta, "cache", "tmp")) {
		return errors.New("temp dir outside project")
	}
	if err = os.WriteFile(filepath.Join(os.TempDir(), "child.tmp"), []byte("tmp"), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(os.Getenv("DEV_MGMT_DATA_DIR"), "service.db"), []byte("data"), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(os.Getenv("DEV_MGMT_LOG_DIR"), "app.log"), []byte("log"), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(os.Getenv("DEV_MGMT_DOWNLOAD_DIR"), "package.bin"), []byte("download"), 0600); err != nil {
		return err
	}
	// A reviewed script can still use an explicitly supplied destination.
	if err = os.WriteFile(in.Address, []byte("explicit"), 0600); err != nil {
		return err
	}
	return enc.Encode(probe{State: "absent"})
}

func TestWorkspaceEnvHook(t *testing.T) {
	s := lab(t)
	s.setup(nil)
	setupOps(s)
	w := s.workspace("ops")
	spec, _, err := w.trusted("")
	must(t, err)
	write(t, s.file("scenario"), "workspace outputs")
	outside := t.TempDir()
	for _, name := range []string{"TEMP", "TMP", "TMPDIR", "pnpm_config_store_dir", "npm_config_cache"} {
		t.Setenv(name, outside)
	}
	t.Setenv("DOCKER_HOST", "test-docker-context")
	t.Setenv("DM_TEST_PRIVATE", "private")
	host := spec.Hosts["server"]
	host.Address = filepath.Join(outside, "requested.txt")
	spec.Hosts["server"] = host
	_, err = w.probe(spec, "web")
	must(t, err)
	for name, want := range map[string]string{"cache/tmp/child.tmp": "tmp", "cache/downloads/package.bin": "download", "local/data/local/web/service.db": "data", "local/logs/local/web/app.log": "log"} {
		if content(t, s.file(meta+"/"+name)) != want {
			t.Fatal(name)
		}
	}
	if entries, e := os.ReadDir(outside); e != nil || len(entries) != 1 || content(t, host.Address) != "explicit" {
		t.Fatal("unexpected external file")
	}
	spec.Profile = "../outside"
	_, err = w.probe(spec, "web")
	wantError(t, err, "无效 ID")
}
