package dm

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveWatcher(t *testing.T) {
	s, _ := instanceLab(t, "web")
	s.create("1", "web")
	dev := filepath.Join(s.tree("1", "web"), "main.txt")
	write(t, dev, "v1")
	a := instanceTarget("one", "1")
	a.Watch = true
	applyTargets(s, "start", a)
	watcher, e := openWorkspace(s.dir, "ops")
	must(t, e)
	reader, e := openWorkspace(s.dir, "ops")
	must(t, e)
	done := make(chan error, 1)
	go func() { _, e := watchPreview(watcher, watchArgs{Delay: 150, Poll: 180}); done <- e }()
	start := time.Now()
	var state watcherState
	defer func() {
		if state.ID != "" {
			_, _ = stopWatch(reader, byID{state.ID})
			select {
			case <-done:
			case <-time.After(15 * time.Second):
				t.Error("watcher still active")
			}
		}
	}()
	waitFor := func(want string) {
		t.Helper()
		for time.Since(start) < 60*time.Second {
			_ = reader.read("state/watcher.yaml", &state)
			if state.ID != "" && state.Status != "retry" {
				if data, e := os.ReadFile(s.file("observed-one-web")); e == nil && string(data) == want {
					return
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("preview did not show %s, state %#v", want, state)
	}
	waitFor("v1")
	if _, e := watchPreview(reader, watchArgs{Once: true}); e == nil {
		t.Fatal("second watcher accepted")
	}
	write(t, dev, "v2")
	write(t, dev, "v3")
	waitFor("v3")
	if state.PollOnly {
		t.Fatal("no native file events")
	}
}
