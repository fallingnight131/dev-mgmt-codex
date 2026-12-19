package dm

import (
	"errors"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/fsnotify/fsnotify"
)

type watchArgs struct {
	Delay int  `json:"delay_ms"`
	Poll  int  `json:"poll_seconds"`
	Once  bool `json:"once"`
}
type watcherState struct {
	Instances map[string]string `json:"instances,omitempty" yaml:"instances,omitempty"`
	ID        string            `json:"id"`
	PID       int               `json:"pid"`
	At        string            `json:"at"`
	Status    string            `json:"status"`
	LastError string            `json:"last_error,omitempty" yaml:"last_error,omitempty"`
	PollOnly  bool              `json:"poll_only" yaml:"poll_only"`
}

func watchPreview(w *workspace, a watchArgs) (any, error) {
	if !w.initialized() {
		return nil, errors.New("NOT_INITIALIZED")
	}
	if e := w.guardRotation("preview watch"); e != nil {
		return nil, e
	}
	if e := w.runtimeOwner(); e != nil {
		return nil, e
	}
	unlock, e := w.lock("preview-watch")
	if e != nil {
		return nil, e
	}
	defer unlock()
	if a.Delay == 0 {
		a.Delay = 600
	}
	if a.Poll == 0 {
		a.Poll = 60
	}
	if a.Delay < 100 || a.Delay > 10000 || a.Poll < 2 || a.Poll > 3600 {
		return nil, errors.New("delay_ms 100–10000, poll_seconds 2–3600")
	}
	var events <-chan fsnotify.Event
	var watchErrors <-chan error
	watcher, e := fsnotify.NewWatcher()
	state := watcherState{ID: token(), PID: os.Getpid(), PollOnly: e != nil}
	if e == nil {
		defer watcher.Close()
		events = watcher.Events
		watchErrors = watcher.Errors
	}
	stop, err := w.db("state", "stop-"+state.ID)
	if err != nil {
		return nil, err
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	delay := time.NewTimer(time.Millisecond)
	defer delay.Stop()
	poll := time.NewTicker(time.Duration(a.Poll) * time.Second)
	defer poll.Stop()
	check := time.NewTicker(time.Second)
	defer check.Stop()
	dirty := map[string]bool{}
	full := true
	tick := func() error {
		un, e := w.lock("workspace")
		if e != nil {
			return e
		}
		defer un()
		if e = w.readConfig(); e != nil {
			return e
		}
		if e = w.runningWatchOwner(); e != nil {
			return e
		}
		if !w.Config.Preview.Refresh || !w.Config.Preview.Watch {
			state.Status = "disabled"
			return nil
		}
		live, e := w.instances()
		if e != nil {
			return e
		}
		dirs, e := w.watchSources(live)
		if e != nil {
			return e
		}
		if watcher != nil {
			available := map[string]bool{}
			for _, p := range watcher.WatchList() {
				available[p] = true
			}
			// Subscribe to the index itself (atomic renames are delivered on
			// its parent). Ignore deployment logs and watcher receipts.
			dir, e := w.db("state", "operations")
			if e != nil {
				return e
			}
			if !available[dir] && watcher.Add(dir) != nil {
				state.PollOnly = true
			}
			delete(available, dir)
			for _, rel := range dirs {
				dir, e := w.path(rel)
				if e != nil {
					return e
				}
				e = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					if !d.IsDir() {
						return nil
					}
					if p != dir && protected(d.Name()) {
						return fs.SkipDir
					}
					if available[p] {
						delete(available, p)
					} else {
						if e := watcher.Add(p); e != nil {
							state.PollOnly = true
							return fs.SkipDir
						}
					}
					return nil
				})
				if e != nil {
					state.PollOnly = true
				}
			}
			for p := range available {
				_ = watcher.Remove(p)
			}
		}
		if len(live) > 0 {
			if full {
				clear(dirty)
			}
			return w.watchInstances(live, &state, dirty)
		}
		if len(dirs) == 1 && !w.Config.Preview.Include {
			state.Status = "idle"
			return nil
		}
		s, e := w.refresh(refreshArgs{})
		state.Status = s.Status
		if e == nil && s.Status == "prepared" {
			e = w.autoUpdate()
		}
		return e
	}
	for {
		select {
		case <-signals:
			state.Status = "stopped"
		case <-check.C:
			if !exists(stop) {
				continue
			}
			state.Status = "stopped"
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			if ev.Op == fsnotify.Chmod || protected(filepath.Base(ev.Name)) {
				continue
			}
			rel := w.rel(ev.Name)
			switch {
			case strings.HasPrefix(rel, meta+"/state/operations/") && rel != meta+"/"+instancesFile:
				continue
			case strings.HasPrefix(rel, "worktrees/tasks/"):
				parts := strings.SplitN(rel, "/", 5)
				if len(parts) >= 4 {
					dirty[strings.Join(parts[:4], "/")] = true
				}
			default:
				full = true
			}
			delay.Reset(time.Duration(a.Delay) * time.Millisecond)
			continue
		case _, ok := <-watchErrors:
			if !ok {
				watchErrors = nil
				continue
			}
			state.PollOnly = true
			full = true
			delay.Reset(time.Second)
			continue
		case <-poll.C:
			full = true
			delay.Reset(time.Millisecond)
			continue
		case <-delay.C:
			state.LastError = ""
			if e = tick(); e != nil {
				state.Status = "retry"
				state.LastError = scrub([]byte(e.Error()))
			}
			clear(dirty)
			full = e != nil
		}
		state.At = now()
		if err = w.save("state/watcher.yaml", state); err != nil {
			return state, err
		}
		if state.Status == "stopped" || state.Status == "disabled" || a.Once {
			return state, e
		}
	}
}
func stopWatch(w *workspace, a byID) (any, error) {
	if e := w.runtimeOwner(); e != nil {
		return nil, e
	}
	var s watcherState
	if e := w.read("state/watcher.yaml", &s); e != nil {
		return nil, e
	}
	if a.ID != s.ID || valid(a.ID) != nil {
		return nil, errors.New("监听进程标识不匹配")
	}
	return Object{"requested": s.ID}, w.write("state/stop-"+s.ID, now())
}
