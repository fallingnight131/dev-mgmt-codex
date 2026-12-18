package dm

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
)

const memoryWriteFile = "state/memory-write.yaml"

// The index is the commit point. Only the two expected revisions can be
// reconciled. All paths are derived from validated IDs, never from the journal.
type memoryWrite struct {
	Before *memory
	After  memory
}

// Reconcile an individual materialized record only if its bytes are ours.
// A hand edit, including a comment or an unknown field, requires a review.
func (w *workspace) memoryView(name string, from, to *memory) error {
	p, e := w.db(name)
	if e != nil {
		return e
	}
	data, e := os.ReadFile(p)
	missing := os.IsNotExist(e)
	if e != nil && !missing {
		return e
	}
	matches := func(item *memory) bool {
		if item == nil {
			return missing
		}
		encoded, e := encodeYAML(item)
		return e == nil && bytes.Equal(encoded, data)
	}
	if matches(to) {
		return nil
	}
	if !matches(from) {
		return fmt.Errorf("记忆文件缺失或存在尚未登记的修改，请先核对 %s", name)
	}
	if to == nil {
		return os.Remove(p)
	}
	return w.save(name, to)
}

func (w *workspace) reconcileMemory(idx memoryIndex) error {
	var intent memoryWrite
	if e := w.read(memoryWriteFile, &intent); e != nil {
		return optional(e)
	}
	x, old := intent.After, intent.Before
	id := x.Fact.ID
	revision := 0
	if old != nil {
		if old.Fact.ID != id || old.Revision < 1 || old.Version >= x.Version {
			return errors.New("记忆恢复记录与旧版本不符")
		}
		revision = old.Revision
	}
	if valid(id) != nil || x.Revision != revision+1 || x.Version < 1 {
		return errors.New("记忆恢复记录无效")
	}
	stored, found := idx.Records[id]
	switch {
	case idx.Version+1 == x.Version && (old == nil && !found || old != nil && found && fingerprint(stored) == fingerprint(old)):
		// A failure before the index write must undo the staged view only.
		var prior *memory
		if old != nil && old.path() == x.path() {
			prior = old
		}
		if e := w.memoryView(x.path(), &x, prior); e != nil {
			return e
		}
	case idx.Version == x.Version && found && fingerprint(stored) == fingerprint(x):
		if e := w.memoryView(x.path(), &x, &x); e != nil {
			return e
		}
		if old != nil && slices.Contains([]string{"active", "pending", "stale"}, old.State) {
			archived := *old
			archived.State = "superseded"
			if e := w.memoryView(archived.path(), nil, &archived); e != nil {
				return e
			}
			if old.path() != x.path() {
				if e := w.memoryView(old.path(), old, nil); e != nil {
					return e
				}
			}
		}
	default:
		return errors.New("记忆索引与恢复记录不匹配，请保留现场核对")
	}
	p, e := w.db(memoryWriteFile)
	if e != nil {
		return e
	}
	return os.Remove(p)
}
