// Package codex performs short, read-only discovery requests against the local
// Codex CLI. It does not start a conversation or change trust decisions.
package codex

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"time"
)

// Discover lists hooks for one directory. Release validation also asks for
// skills. Neither request is made on normal workspace or hook invocations.
func Discover(ctx context.Context, dir, version string, skills, hooks any) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--stdio")
	cmd.Dir = dir
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	// A launcher may leave an inherited pipe open after its own exit.
	stop := context.AfterFunc(ctx, func() { _ = out.Close() })
	defer stop()
	defer func() {
		_ = in.Close()
		timer := time.AfterFunc(time.Second, cancel)
		defer timer.Stop()
		_ = cmd.Wait()
	}()
	return discover(out, in, dir, version, skills, hooks)
}

func discover(output io.Reader, input io.Writer, dir, version string, skills, hooks any) error {
	type object = map[string]any
	enc := json.NewEncoder(input)
	dec := json.NewDecoder(io.LimitReader(output, 8<<20))
	call := func(id int, method string, params object, dst any) error {
		if err := enc.Encode(object{"id": id, "method": method, "params": params}); err != nil {
			return err
		}
		for {
			var reply struct {
				ID            int
				Result, Error json.RawMessage
			}
			if err := dec.Decode(&reply); err != nil {
				return err
			}
			if reply.ID != id {
				continue // startup notification
			}
			if len(reply.Error) != 0 || len(reply.Result) == 0 || string(reply.Result) == "null" {
				return errors.New("Codex rejected " + method)
			}
			return json.Unmarshal(reply.Result, dst)
		}
	}
	if err := call(1, "initialize", object{
		"clientInfo":   object{"name": "dev_mgmt_check", "title": "dev-mgmt", "version": version},
		"capabilities": object{"experimentalApi": true},
	}, &struct{}{}); err != nil {
		return err
	}
	if err := enc.Encode(object{"method": "initialized", "params": object{}}); err != nil {
		return err
	}
	if skills != nil {
		if err := call(2, "skills/list", object{"cwds": []string{dir}, "forceReload": true}, skills); err != nil {
			return err
		}
	}
	return call(3, "hooks/list", object{"cwds": []string{dir}}, hooks)
}
