package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Run the test executable as a short-lived client to check pipe lifetime and
// cancellation without depending on a Codex installation or a user profile.
func TestMain(m *testing.M) {
	if len(os.Args) != 3 || os.Args[1] != "app-server" || os.Args[2] != "--stdio" {
		os.Exit(m.Run())
	}
	if os.Getenv("DEV_MGMT_TEST_STALL") == "1" {
		time.Sleep(time.Minute)
		return
	}
	dec, enc := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	for {
		var req struct{ ID int }
		if dec.Decode(&req) != nil {
			return
		}
		if req.ID != 0 {
			_ = enc.Encode(map[string]any{"id": req.ID, "result": map[string]bool{"ok": true}})
		}
	}
}

func TestDiscoveryProcess(t *testing.T) {
	dir := t.TempDir()
	name := "codex"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, name), data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DEV_MGMT_TEST_STALL", "")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var out struct{ OK bool }
	if err = Discover(ctx, dir, "test", nil, &out); err != nil || !out.OK {
		t.Fatal(out, err)
	}
	t.Setenv("DEV_MGMT_TEST_STALL", "1")
	short, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	if err = Discover(short, dir, "test", nil, &out); err == nil || short.Err() == nil || ctx.Err() != nil {
		t.Fatal("failed to stop stalled client", err)
	}
}

func TestDiscoveryProtocol(t *testing.T) {
	const replies = `{"method":"notification"}
{"id":1,"result":{}}
{"id":2,"result":{"data":[1]}}
{"id":3,"result":{"data":[2]}}`
	type list struct{ Data []int }
	for _, askSkills := range []bool{false, true} {
		var skills, hooks list
		var dst any
		want := []string{"initialize", "initialized"}
		if askSkills {
			dst = &skills
			want = append(want, "skills/list")
		}
		want = append(want, "hooks/list")
		var sent bytes.Buffer
		if err := discover(strings.NewReader(replies), &sent, "client", "test", dst, &hooks); err != nil {
			t.Fatal(err)
		}
		if hooks.Data[0] != 2 || askSkills && skills.Data[0] != 1 {
			t.Fatal(skills, hooks)
		}
		d := json.NewDecoder(&sent)
		for _, method := range want {
			var req struct {
				Method string
				Params struct{ Cwds []string }
			}
			if err := d.Decode(&req); err != nil || req.Method != method {
				t.Fatal(req.Method, err)
			}
			if strings.HasSuffix(method, "/list") && (len(req.Params.Cwds) != 1 || req.Params.Cwds[0] != "client") {
				t.Fatal(req)
			}
		}
		if d.Decode(&struct{}{}) != io.EOF {
			t.Fatal("unexpected additional command")
		}
	}
}

func TestDiscoveryFailures(t *testing.T) {
	for _, replies := range []string{
		"invalid", `{"id":1,"error":{"message":"private"}}`, `{"id":1,"result":{}}`,
		`{"id":1,"result":{}} {"id":2,"result":null}`,
		`{"id":1,"result":{}} {"id":2,"result":{}} {"id":3,"error":{"message":"private"}}`,
	} {
		err := discover(strings.NewReader(replies), io.Discard, "client", "test", &struct{}{}, &struct{}{})
		if err == nil || strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if err := Discover(context.Background(), t.TempDir(), "test", nil, &struct{}{}); err == nil {
		t.Fatal("missing client")
	}
}
