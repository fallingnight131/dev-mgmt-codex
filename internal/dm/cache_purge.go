package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const cacheJournalPath = "local/cache-cleanup.yaml"

type cacheJournal struct {
	AvailableBefore *uint64           `json:"available_before,omitempty" yaml:"available_before,omitempty"`
	AvailableAfter  *uint64           `json:"available_after,omitempty" yaml:"available_after,omitempty"`
	Grant           cacheGrant        `json:"selection"`
	Roots           map[string]string `json:"roots"`
	Ticket          string            `json:"ticket"`
	Stage           string            `json:"stage"`
	Done            []string          `json:"removed,omitempty" yaml:"removed,omitempty"`
}

func (j cacheJournal) pending() bool {
	return j.Stage != "" && !slices.Contains([]string{"done", "restored", "partial"}, j.Stage)
}
func (j cacheJournal) paths(w *workspace, i int) (string, string, error) {
	if !cacheLocation(j.Grant.Paths[i]) || len(j.Ticket) != 32 || valid(j.Ticket) != nil {
		return "", "", errors.New("缓存恢复路径无效")
	}
	src, e := w.path(j.Grant.Paths[i])
	if e != nil {
		return "", "", e
	}
	dst := filepath.Join(filepath.Dir(src), fmt.Sprintf(".dm-reclaim-%s-%d", j.Ticket, i))
	return src, dst, nil
}

// Restoration never removes files or overwrites newly created cache data.
// After a crash during erasure only the remaining files can be restored.
func (j *cacheJournal) restore(w *workspace) error {
	var missing error
	for i := len(j.Grant.Paths) - 1; i >= 0; i-- {
		src, dst, e := j.paths(w, i)
		if e != nil {
			return e
		}
		info, e := os.Lstat(dst)
		if os.IsNotExist(e) {
			if j.Stage == "staging" && !exists(src) {
				missing = errors.New("隔离和原目录均不可用，请核对现场")
			}
			continue
		}
		if e != nil || !info.IsDir() || info.Mode()&os.ModeIrregular != 0 || exists(src) {
			return errors.New("恢复目标冲突，保留隔离目录和现有文件，请先核对")
		}
		st, e := cacheStat(dst, info)
		if e != nil || j.Roots[j.Grant.Paths[i]] != fingerprint([]uint64{st.disk, st.node}) {
			return errors.New("隔离目录身份变化，保留现场")
		}
		if e = renameNew(dst, src); e != nil {
			return e
		}
	}
	if missing != nil {
		return missing
	}
	if j.Stage == "staging" {
		j.Stage = "restored"
	} else {
		j.Stage = "partial"
	}
	return w.save(cacheJournalPath, j)
}

type cacheRecovery struct {
	Ticket  string `json:"ticket"`
	Confirm bool   `json:"confirm"`
	Idle    bool   `json:"idle"`
}

func recoverCache(w *workspace, a cacheRecovery) (any, error) {
	if e := w.require("primary", "operations"); e != nil {
		return nil, e
	}
	var j cacheJournal
	if e := optional(w.read(cacheJournalPath, &j)); e != nil {
		return nil, e
	}
	if !a.Confirm || !j.pending() {
		return j, nil
	}
	if !a.Idle || j.Ticket != a.Ticket || !slices.Contains([]string{"staging", "deleting"}, j.Stage) || len(j.Grant.Paths) == 0 {
		return j, errors.New("请先核对中断阶段、票据和占用")
	}
	if e := w.cacheWriters(); e != nil {
		return j, e
	}
	e := j.restore(w)
	return j, e
}

// Never recursively delete a path obtained from a caller or a recovery
// record. Stage all selected directories and verify them before the first
// unlink. Delete only rechecked entries through a confined directory handle.
func (w *workspace) purgeCaches(g cacheGrant, items []cacheChoice) (cacheJournal, error) {
	j := cacheJournal{Grant: g, Ticket: token(), Stage: "staging", Roots: map[string]string{}}
	if free, err := cacheFree(w.Root); err == nil {
		j.AvailableBefore = &free
	}
	stamps := map[string]string{}
	for _, item := range items {
		if item.Retain == "" && slices.Contains(g.Paths, item.Entry.Path) {
			j.Roots[item.Entry.Path], stamps[item.Entry.Path] = item.rootID, item.stamp
		}
	}
	if e := w.save(cacheJournalPath, j); e != nil {
		return j, e
	}
	fail := func(cause error) (cacheJournal, error) {
		err := j.restore(w)
		return j, errors.Join(cause, err)
	}
	manifests := make([][]cacheNode, len(g.Paths))
	staged := make([]string, len(g.Paths))
	for i, path := range g.Paths {
		src, dst, e := j.paths(w, i)
		if e != nil {
			return fail(e)
		}
		if e = renameNew(src, dst); e != nil {
			return fail(e)
		}
		scan, e := scanCache(dst, true)
		if e != nil || scan.stamp != stamps[path] || scan.unsafe(path) {
			return fail(errors.New("PLAN_CHANGED 缓存在隔离时已变化，停止清理"))
		}
		staged[i], manifests[i] = dst, scan.nodes
	}
	j.Stage = "deleting"
	if e := w.save(cacheJournalPath, j); e != nil {
		j.Stage = "staging"
		return fail(e)
	}
	for i, dir := range staged {
		if e := eraseCache(dir, manifests[i]); e != nil {
			return fail(e)
		}
		j.Done = append(j.Done, g.IDs[i])
		if e := w.save(cacheJournalPath, j); e != nil {
			return fail(e)
		}
	}
	j.Stage = "done"
	if free, err := cacheFree(w.Root); err == nil {
		j.AvailableAfter = &free
	}
	return j, w.save(cacheJournalPath, j)
}

func eraseCache(dir string, nodes []cacheNode) error {
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer root.Close()
	for i := len(nodes) - 1; i >= 0; i-- {
		n := nodes[i]
		info, err := root.Lstat(n.name)
		if err != nil || info.Mode() != n.mode {
			return errors.New("隔离目录或文件发生变化")
		}
		path := filepath.Join(dir, n.name)
		s, err := cacheStat(path, info)
		if err != nil || s.disk != n.stat.disk || s.node != n.stat.node ||
			!info.IsDir() && (s.links > n.stat.links || n.size != info.Size() || n.mtime != info.ModTime().UnixNano()) {
			return errors.New("隔离对象已被替换或修改，停止清理")
		}
		if i == 0 {
			if e = root.Close(); e != nil {
				return e
			}
			return os.Remove(dir)
		}
		if e = root.Remove(n.name); e != nil {
			return e
		}
	}
	return errors.New("没有经核对的隔离清单")
}
