package dm

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const hookSpool = "local/hook-events"

var queuedName = regexp.MustCompile(`^[0-9]{19}-[0-9a-f]{64}\.json$`)
var errPendingHook = errors.New("HOOK_PENDING 会话事件未合并，保留现场并检查 local/hook-events")
var errBacklog = fmt.Errorf("%w，等待下一次补录", errPendingHook)

// No prompts, transcript paths, command lines or full replies. Snapshot the
// allowed images before a transient source can disappear. Never replay a path
// as a command or read an original again during delivery.
type hookEvent struct {
	Session    string
	Turn       string
	Compact    bool
	Count      bool
	Characters int
	Images     int
	Overflow   bool
	Pictures   []preparedPicture
}

func (w *workspace) hookWriter() session {
	var s sessions
	b, e := w.rotations()
	if e != nil || b.frozen(w.Actor) || w.read(sessionsFile, &s) != nil {
		return session{}
	}
	return s.find(w.Actor)
}

func (w *workspace) submitHook(a lifecycleEvent) {
	if a.Event != "Stop" || a.Reply == "" {
		return
	}
	pics := replyPictures(a.Reply)
	if len(pics) == 0 || w.hookWriter().ID == "" || w.readConfig() != nil || !w.Config.Figures.Capture {
		return
	}
	batch, err := w.preparePictures(historyInput{Session: w.Actor, Turn: a.Turn, At: now(), cwd: a.Cwd}, pics)
	if len(batch) == 0 {
		return
	}
	h := hookEvent{Session: w.Actor, Turn: a.Turn, Pictures: batch, Overflow: err != nil}
	unlock, e := w.lock("workspace")
	if e == nil {
		defer unlock()
		// Bound the work done inside a hook. CLI reads can drain the rest.
		if w.replayHooks(8) != errBacklog && w.applyEvent(h) == nil {
			return
		}
	}
	// Preserve the only copy on contention or partial write. The host must
	// still be allowed to finish the turn when even local storage is down.
	_ = w.enqueueEvent(h)
}

func (w *workspace) enqueueEvent(h hookEvent) error {
	payload, e := json.Marshal(h)
	if e != nil {
		return e
	}
	name := fmt.Sprintf("%019d-%s.json", time.Now().UnixNano(), digest(payload))
	path, e := w.db(hookSpool, name)
	if e != nil {
		return e
	}
	return atomic(path, payload)
}

func validEvent(h hookEvent) bool {
	if h.Overflow && len(h.Pictures) != 64 || valid(h.Session, h.Turn) != nil || min(h.Images, h.Characters) < 0 || max(h.Images, h.Characters) > 4<<20 || len(h.Pictures) > 64 || h.Compact && (len(h.Pictures) > 0 || h.Images != 0 || h.Characters != 0) {
		return false
	}
	for _, pic := range h.Pictures {
		c := pic.Item
		if c.Session != h.Session || c.Turn != h.Turn || valid(c.ID) != nil || !strings.HasPrefix(c.ID, "cap-") || c.State != "waiting" || !slices.Contains([]string{"link", "svg", "mmd"}, c.Kind) || safeObject(c) != nil {
			return false
		}
		if c.Original != "" && (protectedPicture(c.Original) || (!figureImage(c.Original) && !figureSource(c.Original))) {
			return false
		}
		if c.Original != "" {
			for _, p := range strings.Split(filepath.ToSlash(c.Original), "/") {
				if !portable(p) {
					return false
				}
			}
		}
		if c.Note != "" {
			if len(pic.Data) != 0 || c.Path != c.Original {
				return false
			}
		} else if c.Path != c.staged() || c.SHA != digest(pic.Data) || secret.Match(pic.Data) {
			return false
		}
	}
	return true
}

// Preserve captured bytes across retries. Ignore counter-only events from old clients.
func (w *workspace) applyEvent(h hookEvent) error {
	if len(h.Pictures) == 0 {
		return nil
	}
	actor := *w
	actor.Actor = h.Session
	self := actor.hookWriter()
	if self.ID == "" || actor.guardRotation("figure collect") != nil {
		return errPendingHook
	}
	if actor.Config.Figures.Capture {
		if h.Overflow {
			id := "cap-" + fingerprint([]string{h.Session, h.Turn, "overflow"})[:24]
			h.Pictures = append(h.Pictures, preparedPicture{Item: capture{ID: id, Session: h.Session, Turn: h.Turn, At: now(), Kind: "link", State: "waiting", Note: "本轮图片超过 64 项，请分批补录其余内容"}})
		}
		if _, e := actor.receivePictures(h.Pictures); e != nil {
			return e
		}
	}
	return nil
}

func (w *workspace) replayHooks(limit int) error {
	files, e := w.rotationEntries(hookSpool)
	if e != nil {
		return errPendingHook
	}
	var failed error
	processed := 0
	for _, f := range files {
		if !queuedName.MatchString(f.Name()) {
			continue
		}
		if limit > 0 && processed >= limit {
			if failed != nil {
				return failed
			}
			return errBacklog
		}
		processed++
		if w.replayFile(f.Name()) != nil {
			failed = errPendingHook
		}
	}
	return failed
}

func (w *workspace) replayFile(name string) error {
	if !queuedName.MatchString(name) {
		return errPendingHook
	}
	path, e := w.db(hookSpool, name)
	if e != nil {
		return e
	}
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 32<<20 {
		return errPendingHook
	}
	data, e := os.ReadFile(path)
	var h hookEvent
	if e != nil || !strings.HasSuffix(name, "-"+digest(data)+".json") || decode(data, &h) != nil || !validEvent(h) {
		return errPendingHook
	}
	if e = w.applyEvent(h); e != nil {
		return e
	}
	return os.Remove(path)
}
