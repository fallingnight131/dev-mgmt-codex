package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// A recovery record deliberately outlives a failed operation. Never pick the
// newest user stash on retry: the object ID is the only recovery source.
type recovery struct {
	Action   string `json:"action"`
	Head     string `json:"head"`
	Branch   string `json:"branch"`
	Stash    string `json:"stash"`
	Marker   string `json:"marker,omitempty" yaml:"marker,omitempty"`
	Changes  string `json:"changes"`
	Boundary string `json:"boundary"`
	Phase    string `json:"phase"`
	Updated  string `json:"updated"`
}

func recoveryName(t, id string) string { return "state/recovery/" + t + "/" + id + ".yaml" }
func (g git) changes() (string, error) {
	diff, err := g.run("diff", "--no-ext-diff", "--binary", "--no-renames")
	if err != nil {
		return "", err
	}
	staged, err := g.run("diff", "--cached", "--no-ext-diff", "--binary", "--no-renames")
	if err != nil {
		return "", err
	}
	if err = safeText(diff, staged); err != nil {
		return "", err
	}
	untracked, err := g.run("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	changed, err := g.run("diff", "HEAD", "--no-renames", "--name-only", "-z")
	if err != nil {
		return "", err
	}
	index, err := g.run("diff", "--cached", "--no-renames", "--name-only", "-z")
	if err != nil {
		return "", err
	}
	names := append(append(paths(untracked), paths(changed)...), paths(index)...)
	sort.Strings(names)
	hashes := map[string]string{}
	for _, n := range slices.Compact(names) {
		if protected(n) {
			return "", fmt.Errorf("请单独保护本机或敏感文件 %s", n)
		}
		p, e := within(g.dir, n)
		if e != nil {
			return "", e
		}
		if !exists(p) {
			hashes[n] = "deleted"
			continue
		}
		if e = inspectContent(p); e != nil {
			return "", e
		}
		h, e := sumFile(p)
		if e != nil {
			return "", e
		}
		hashes[n] = h
	}
	return fingerprint([]any{diff, staged, hashes}), nil
}
func (w *workspace) protect(g git, taskID, id, action string) (recovery, error) {
	name := recoveryName(taskID, id)
	var old recovery
	if err := optional(w.read(name, &old)); err != nil {
		return old, err
	}
	if old.Phase != "" && old.Phase != "verified" {
		return old, fmt.Errorf("仍有未恢复记录 %s，请按已记录的对象 ID 检查", name)
	}
	if err := g.idle(); err != nil {
		return recovery{}, err
	}
	head, err := g.rev("HEAD")
	if err != nil {
		return old, err
	}
	b, err := g.branch()
	if err != nil {
		return old, err
	}
	r := recovery{Action: action, Head: head, Branch: b, Updated: now()}
	clean, err := g.clean(false)
	if err != nil || clean {
		return r, err
	}
	if head == "" {
		return r, errors.New("无初始提交时保留现有文件，请先交接内容")
	}
	if samePath(g.dir, w.Root) {
		// Never pass workspace metadata or linked checkouts to git stash.
		tracked, e := g.run("ls-files", "-z", "--", meta, "worktrees", "artifacts")
		if e != nil || tracked != "" {
			return r, errors.New("根仓库已跟踪管理目录，需先单独交接")
		}
		for _, dir := range []string{meta, "worktrees", "artifacts"} {
			if _, e = g.run("check-ignore", "--", dir+"/"); e != nil {
				return r, errors.New("请先保护根仓库的管理目录")
			}
		}
		other, e := g.run("ls-files", "--others", "--exclude-standard", "-z", "--", "AGENTS.md", "repos", "references")
		if e != nil || other != "" {
			return r, errors.New("根仓库含未跟踪的项目指引或嵌套资料，先单独交接")
		}
	}
	r.Changes, err = g.changes()
	if err != nil {
		return r, err
	}
	r.Phase = "saving"
	// The process can exit between stash push and recording the object ID.
	// Persist a unique message first, so a later user stash cannot be mistaken
	// for this operation.
	r.Marker = "dev-mgmt-" + token()
	r.Boundary, err = g.boundary()
	if err != nil {
		return r, err
	}
	if err = w.save(name, r); err != nil {
		return r, err
	}
	before, err := g.rev("refs/stash")
	if err != nil {
		return r, err
	}
	if _, err = g.run("stash", "push", "--include-untracked", "--message", r.Marker); err != nil {
		return r, err
	}
	r.Stash, err = g.rev("refs/stash")
	if err != nil {
		return r, err
	}
	subject, e := g.run("log", "-1", "--format=%s", "refs/stash")
	if e != nil || r.Stash == "" || r.Stash == before || !strings.HasSuffix(subject, ": "+r.Marker) {
		return r, errors.New("stash 指针变化，保留现场")
	}
	r.Phase = "saved"
	if err = w.save(name, r); err != nil {
		return r, err
	}
	if _, err = g.run("update-ref", "refs/dev-mgmt/recovery/"+taskID+"/"+id, r.Stash); err != nil {
		return r, err
	}
	if clean, e := g.clean(false); e != nil || !clean {
		return r, errors.New("暂存保护后仍有改动，未切换分支")
	}
	return r, nil
}
func (w *workspace) restore(g git, tid, id string, r recovery, identical bool) error {
	if r.Stash == "" {
		return nil
	}
	if _, err := g.run("stash", "apply", "--index", r.Stash); err != nil {
		return fmt.Errorf("恢复冲突，保留恢复引用 %s: %w", r.Stash, err)
	}
	if identical {
		after, e := g.changes()
		if e != nil || after != r.Changes {
			return fmt.Errorf("暂存边界或文件变化，请核对恢复引用 %s", r.Stash)
		}
	}
	if r.Boundary != "" {
		current, e := g.boundary()
		if e != nil || current != r.Boundary {
			return fmt.Errorf("恢复后暂存边界或增量变化，请核对 %s", r.Stash)
		}
	}
	r.Phase = "verified"
	r.Updated = now()
	if err := w.save(recoveryName(tid, id), r); err != nil {
		return err
	}
	// Drop only this operation's temporary stash, never a user's concurrent one.
	if top, e := g.rev("refs/stash"); e == nil && top == r.Stash {
		if _, e = g.run("stash", "drop", "stash@{0}"); e != nil {
			return e
		}
	}
	_, err := g.run("update-ref", "-d", "refs/dev-mgmt/recovery/"+tid+"/"+id, r.Stash)
	return err
}

func (w *workspace) takeover(t task, id string, g git, r repository, dir string) error {
	tr := t.Repos[id]
	var prev recovery
	if err := optional(w.read(recoveryName(t.ID, id), &prev)); err != nil {
		return err
	}
	if prev.Phase != "" && prev.Phase != "verified" {
		return errors.New("接管曾中断，先核对恢复记录")
	}
	if exists(dir) {
		_, err := linked(dir, g, tr.Branch)
		return err
	}
	branch, err := g.branch()
	if err != nil {
		return err
	}
	sha, err := g.rev("refs/heads/" + tr.Branch)
	if err != nil {
		return err
	}
	if tr.Adopted {
		if tr.AdoptHead != "" {
			head, e := g.rev("HEAD")
			if e != nil || sha != "" || head != tr.AdoptHead {
				return errors.New("接管起点或分支已变化，保留原工作区待核对")
			}
		} else if sha == "" {
			return errors.New("原待接管的分支不存在，不自动新建分支")
		}
	}
	current := branch == tr.Branch || sha == "" && (branch == r.Primary || branch == "")
	var saved recovery
	if current {
		who, e := w.person(id, "")
		if e != nil {
			return e
		}
		if e = who.verify(g); e != nil {
			return e
		}
		g = g.as(who)
		saved, e = w.protect(g, t.ID, id, "adopt")
		if e != nil {
			return e
		}
		if saved.Head == "" {
			return errors.New("没有原提交，请用新任务接管空仓库")
		}
		if e = switchPrimary(g, r); e != nil {
			if same, _ := g.rev("HEAD"); same == saved.Head {
				if rollback := w.restore(g, t.ID, id, saved, true); rollback != nil {
					return errors.Join(e, rollback)
				}
			}
			return e
		}
	}
	var args []string
	switch {
	case sha != "":
		args = []string{"worktree", "add", dir, tr.Branch}
	case current:
		args = []string{"worktree", "add", "--no-track", "-b", tr.Branch, dir, saved.Head}
	default:
		return errors.New("待接管的分支不存在")
	}
	if _, err = g.run(args...); err != nil {
		return err
	}
	actual, err := linked(dir, g, tr.Branch)
	if err != nil {
		return err
	}
	if saved.Stash != "" {
		if err = w.restore(actual, t.ID, id, saved, true); err != nil {
			return err
		}
	}
	return nil
}

// Refuse updates that could overwrite a local untracked or ignored file.
func (g git) overlap(next string) error {
	extra, err := g.run("ls-files", "--others", "-z")
	if err != nil {
		return err
	}
	if extra == "" {
		return nil
	}
	changed, err := g.run("diff", "HEAD", next, "--name-only", "--no-renames", "-z")
	if err != nil {
		return err
	}
	files := map[string]bool{}
	dirs := map[string]bool{}
	for _, p := range paths(extra) {
		files[strings.ToLower(p)] = true
		for q := filepath.ToSlash(filepath.Dir(strings.ToLower(p))); q != "."; q = filepath.ToSlash(filepath.Dir(q)) {
			dirs[q] = true
		}
	}
	for _, p := range paths(changed) {
		if dirs[strings.ToLower(p)] {
			return fmt.Errorf("存在本机目录冲突 %s", p)
		}
		for q := strings.ToLower(p); q != "."; q = filepath.ToSlash(filepath.Dir(q)) {
			if files[q] {
				return fmt.Errorf("存在本机文件冲突 %s", q)
			}
		}
	}
	return nil
}

// Match both the unique message and the base commit. A read-only inspection
// never writes a guessed ID into the recovery record.
func (g git) pendingStash(r recovery) (string, error) {
	if !strings.HasPrefix(r.Marker, "dev-mgmt-") || !objectID(r.Head) {
		return "", errors.New("缺少可靠的恢复标记，请手工核实")
	}
	entries, e := g.run("stash", "list", "--format=%H%x00%P%x00%s")
	if e != nil {
		return "", e
	}
	found := ""
	for _, entry := range strings.Split(entries, "\n") {
		fields := strings.SplitN(entry, "\x00", 3)
		if len(fields) != 3 || !strings.HasSuffix(fields[2], ": "+r.Marker) {
			continue
		}
		if !objectID(fields[0]) || !strings.HasPrefix(fields[1], r.Head+" ") || found != "" {
			return "", errors.New("恢复对象不唯一或基线变化，请保留现场")
		}
		found = fields[0]
	}
	return found, nil
}

func recoveryStatus(w *workspace, a byID) (any, error) {
	t, err := w.task(a.ID)
	if err != nil {
		return nil, err
	}
	results := Object{}
	for id := range t.Repos {
		var r recovery
		if err = w.read(recoveryName(t.ID, id), &r); err == nil {
			if r.Phase == "saving" && r.Marker != "" {
				g, e := w.recoveryCheckout(t, id, r)
				if e != nil {
					return nil, e
				}
				r.Stash, e = g.pendingStash(r)
				if e != nil {
					return nil, e
				}
			}
			results[id] = r
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return results, nil
}
