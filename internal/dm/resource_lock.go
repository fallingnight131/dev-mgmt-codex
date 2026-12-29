package dm

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// A compatible workspace opts into resource leases. A process holding the
// shared barrier may yield the metadata lock, never its repository or task.
// Unclassified mutations still require the exclusive barrier.
func (w *workspace) claimResources(name string, data []byte, unlock *func()) (func(), error) {
	var ids struct {
		ID   string
		Repo string
		Kind string
	}
	_ = json.Unmarshal(data, &ids)
	var resources []string
	switch name {
	case "task results", "research find", "task finish-status", "session receipt", "status brief", "task context", "memory read", "git reviews", "ops resolve", "ops inspect", "ops route", "acceptance next":
		return w.readerLease("mutation")
	case "ops apply":
		// Only reviewed, isolated artifact build callbacks run outside
		// the metadata lock. One operator owns the deployment journal.
		resources = []string{"operations"}
		if ids.ID != "" {
			var d deployment
			if valid(ids.ID) != nil || w.read("state/operations/deployments/"+ids.ID+".yaml", &d) != nil || d.ID != ids.ID || d.Key != fingerprint(d.Scope) || len(d.Scope.Units) == 0 {
				return w.lock("mutation")
			}
			for _, unit := range d.Scope.Units {
				if unit.Run == nil {
					return w.lock("mutation")
				}
				for repo := range unit.Run.Code.Heads {
					resources = append(resources, repoLease(repo))
				}
				for _, id := range unit.Tasks {
					resources = append(resources, taskLease(id))
				}
			}
		}
	case "git fetch", "git push", "git commit", "git inspect-commit", "git precommit", "git commit-record", "git review", "git review-secrets", "forge review", "forge issue", "reconcile":
		if ids.Repo == "" || name == "reconcile" && ids.Kind == "instance" {
			return w.lock("mutation")
		}
		resources = []string{repoLease(ids.Repo)}
		if ids.ID != "" {
			resources = append(resources, taskLease(ids.ID))
		}
	default:
		return w.lock("mutation")
	}
	gate, e := w.readerLease("mutation")
	if e != nil {
		return nil, e
	}
	held := []func(){gate}
	release := func() {
		for i := len(held) - 1; i >= 0; i-- {
			held[i]()
		}
	}
	command, e := w.readerLease("commands")
	if e != nil {
		release()
		return nil, e
	}
	held = append(held, command)
	slices.Sort(resources)
	for _, key := range slices.Compact(resources) {
		free, e := w.lock(key)
		if e != nil {
			release()
			return nil, e
		}
		held = append(held, free)
	}
	w.external = func(action func() error) (err error) {
		(*unlock)()
		defer func() {
			// Re-enter under the same lock before any receipt is saved.
			for {
				take, e := w.lock("workspace")
				if e == nil {
					*unlock = sync.OnceFunc(take)
					break
				}
				if !strings.HasPrefix(e.Error(), "BUSY ") {
					err = errors.Join(err, e)
					w.saveRecord = func(string, any) error { return e }
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		return action()
	}
	return release, nil
}

type outsideClient struct {
	api         platformClient
	callOutside func(func() error) error
}

func (c outsideClient) call(method, path string, payload, dst any) error {
	return c.callOutside(func() error { return c.api.call(method, path, payload, dst) })
}

func repoLease(id string) string { return "repo-" + fingerprint(strings.ToLower(id)) }
func taskLease(id string) string { return "task-" + fingerprint(strings.ToLower(id)) }

// An arbitrary command may write beyond its current checkout. Share the
// command barrier only for explicitly isolated checks with a named repo.
func (w *workspace) claimRun(r runOptions, owner func()) (func(), error) {
	gate, e := w.readerLease("mutation")
	if e != nil {
		owner()
		return nil, e
	}
	release := func() { gate(); owner() }
	if !r.isolated {
		cmd, e := w.lock("commands")
		if e != nil {
			release()
			return nil, e
		}
		return func() { cmd(); release() }, nil
	}
	cmd, e := w.readerLease("commands")
	if e != nil {
		release()
		return nil, e
	}
	repo, e := w.lock(repoLease(r.repo))
	if e != nil {
		cmd()
		release()
		return nil, e
	}
	return func() { repo(); cmd(); release() }, nil
}
