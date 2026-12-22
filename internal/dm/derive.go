package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// Tip is always the commit on the parent's line, including when a private
// rebase gives its copy in the child a different ID (Applied). Main records
// the formal baseline brought in while the dependency is still outstanding.
type taskOrigin struct {
	Task       string   `json:"task"`
	Branch     string   `json:"branch"`
	Source     string   `json:"source"`
	Version    string   `json:"version"`
	Tip        string   `json:"tip"`
	Applied    string   `json:"applied_tip,omitempty" yaml:"applied_tip,omitempty"`
	Main       string   `json:"synced_main,omitempty" yaml:"synced_main,omitempty"`
	Files      []string `json:"files,omitempty" yaml:"files,omitempty"`
	Carry      string   `json:"carry_sha256,omitempty" yaml:"carry_sha256,omitempty"`
	Landed     string   `json:"landed,omitempty" yaml:"landed,omitempty"`
	Resolution string   `json:"resolution,omitempty" yaml:"resolution,omitempty"`
	Evidence   string   `json:"evidence,omitempty" yaml:"evidence,omitempty"`
}

type sourceQuery struct {
	Query string `json:"query"`
	ID    string `json:"id"`
}

// Resolve names locally. Never silently pick one of several matches.
func taskSources(w *workspace, q sourceQuery) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	all, e := w.tasks()
	if e != nil {
		return nil, e
	}
	query := strings.TrimSpace(q.Query)
	candidates := []Object{}
	for _, t := range all {
		if !canRoute(t) || q.ID != "" && t.ID != q.ID {
			continue
		}
		match := query == "" || t.ID == query || strings.Contains(strings.ToLower(t.Title), strings.ToLower(query)) || slices.Contains(t.Issues, query)
		for _, tr := range t.Repos {
			match = match || query == tr.Branch || query == tr.Review
		}
		if !match {
			continue
		}
		repos := Object{}
		for id, tr := range t.Repos {
			if tr.Retired {
				continue
			}
			info := Object{"branch": tr.Branch, "target": tr.Delivery.Target, "pushed": tr.Pushed, "pushed_at": tr.PushedAt, "review": tr.Review, "review_head": tr.ReviewHead, "state": tr.ReviewState, "parked": tr.Parked != ""}
			if tr.Pushed != "" {
				info["recommended"] = "pushed"
			} else {
				info["recommended"] = "local"
			}
			if tr.Delivery.PushRemote != "" {
				info["fetch_base"] = tr.Delivery.PushRemote + "/" + tr.Delivery.Source
			}
			if q.ID != "" {
				_, g, err := w.repo(id)
				if err != nil {
					return nil, err
				}
				head, err := g.rev("refs/heads/" + tr.Branch)
				if err != nil {
					return nil, err
				}
				info["local"] = head
				if tr.Parked == "" && t.State != "pending" {
					ck, err := w.checkout(t, id, false)
					if err != nil {
						return nil, err
					}
					changes, err := ck.run("status", "--porcelain=v1", "-z", "--untracked-files=all")
					if err != nil {
						return nil, err
					}
					info["dirty"] = changes != ""
				}
			}
			repos[id] = info
		}
		candidates = append(candidates, Object{"id": t.ID, "title": t.Title, "state": t.State, "revision": t.Rev, "from_task": t.Parent, "depends_on": t.Depends, "issues": t.Issues, "repositories": repos})
	}
	return Object{"candidates": candidates}, nil
}

func (w *workspace) deriveRepo(t task, id string, in repoRequest, p *preparedRepo, g git) error {
	parent, e := w.task(t.Parent)
	if e != nil {
		return e
	}
	prior := parent.Repos[id]
	if in.Commit != "" && in.Version != "commit" {
		return errors.New("自选提交需同时填写 from_version=commit 和完整 from_commit")
	}
	if in.Version == "baseline" || prior == nil && in.Version == "" {
		if len(in.Files) > 0 {
			return errors.New("只可从 working 带入文件")
		}
		return nil
	}
	if prior == nil || (prior.Retired && in.Version != "pushed" && in.Version != "remote") || p.basis.Missing {
		return errors.New("来源仓库或正式基线不可用")
	}
	if prior.PendingSync != nil {
		return errSyncPending
	}
	version := in.Version
	if version == "" {
		version = "local"
		if prior.Pushed != "" {
			version = "pushed"
		}
	}
	origin := &taskOrigin{Task: parent.ID, Branch: prior.Branch, Source: prior.Delivery.Source, Version: version}
	b := taskBaseline{Path: p.basis.Path, Origin: origin}
	remote := prior.Delivery.PushRemote
	ref := "refs/remotes/" + remote + "/" + prior.Delivery.Source
	switch version {
	case "pushed":
		if !objectID(prior.Pushed) {
			return errors.New("没有已核实的推送记录")
		}
		b.Ref, b.Start = ref, prior.Pushed
	case "remote":
		base := remote + "/" + prior.Delivery.Source
		var last fetched
		if e = w.read(fetchFile(id, base), &last); e != nil {
			return fmt.Errorf("请先按授权获取 %s: %w", base, e)
		}
		hash, err := g.remoteHash(remote, false)
		if err != nil || last.Ref != ref || last.Origin != hash || last.Origin != prior.Remotes["push"] || !objectID(last.SHA) {
			return errors.New("来源远端绑定或获取回执已变化")
		}
		b.Ref, b.Start, b.FetchedAt = ref, last.SHA, last.At
		b.Latest = &fetchArgs{Repo: id, Base: base, ExpectedRef: ref, ExpectedRemote: hash}
	case "commit":
		if !objectID(in.Commit) {
			return errors.New("需指定完整的父分支提交")
		}
		if ok, err := g.ancestor(in.Commit, "refs/heads/"+prior.Branch); err != nil || !ok {
			return errors.New("提交不在父分支历史中")
		}
		b.Ref, b.Start = in.Commit, in.Commit
	case "local", "working":
		b.Ref = "refs/heads/" + prior.Branch
	default:
		return errors.New("from_version 可选 pushed、remote、local、commit、working 或 baseline")
	}
	check := b.Ref
	if version == "pushed" {
		check = b.Start
	}
	head, err := g.rev(check)
	if err != nil || head == "" || b.Start != "" && head != b.Start {
		return errors.New("来源提交缺失或发生变化，请重新核实")
	}
	if prior.Parked != "" && version == "local" && prior.Parked != head {
		return errors.New("暂停的来源分支已变化，先核实恢复点")
	}
	b.Start, origin.Tip = head, head
	if version == "working" {
		if len(in.Files) == 0 {
			return errors.New("请用 carry_files 明确要带入的未提交文件")
		}
		origin.Files = slices.Clone(in.Files)
		patch, err := w.carryPatch(parent, id, head, origin.Files)
		if err != nil {
			return err
		}
		origin.Carry = digest(patch)
	} else if len(in.Files) > 0 {
		return errors.New("只可从 working 带入文件")
	}
	p.Start, p.StartRef, p.Synced, p.Origin, p.basis = head, b.Ref, head, origin, b
	return nil
}

// Build the selected working copy as an unstaged patch. Neither real index is touched.
func (w *workspace) carryPatch(parent task, id, head string, files []string) ([]byte, error) {
	g, e := w.checkout(parent, id, false)
	if e != nil {
		return nil, e
	}
	if e = g.idle(); e != nil {
		return nil, e
	}
	if actual, err := g.rev("HEAD"); err != nil || actual != head {
		return nil, errors.New("来源提交已变化")
	}
	changes, _, e := g.selectedSources(head, nil, files)
	if e != nil {
		return nil, e
	}
	for _, f := range files {
		if changes[f] == "" {
			return nil, errors.New("文件不在可带入改动中，检查未提交内容及受保护路径")
		}
	}
	idx, e := w.db("cache", token()+".index")
	if e != nil {
		return nil, e
	}
	defer os.Remove(idx)
	tmp := g.withIndex(idx)
	if _, e = tmp.run("read-tree", head); e != nil {
		return nil, e
	}
	if _, _, e = tmp.exec([]byte(strings.Join(files, "\x00")+"\x00"), "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"); e != nil {
		return nil, e
	}
	patch, _, e := tmp.exec(nil, "diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-renames", "--cached", head)
	if e != nil || len(patch) == 0 || secret.Match(patch) {
		return nil, errors.New("无法安全生成改动快照")
	}
	again, _, e := g.selectedSources(head, nil, files)
	if e != nil || fingerprint(again) != fingerprint(changes) {
		return nil, errors.New("SNAPSHOT_CHANGED 来源改动正在变化")
	}
	return patch, nil
}

func (w *workspace) applyCarry(t task, id string, g git) error {
	tr := t.Repos[id]
	parent, e := w.task(t.Parent)
	if e != nil {
		return e
	}
	patch, e := w.carryPatch(parent, id, tr.Start, tr.Origin.Files)
	if e != nil || digest(patch) != tr.Origin.Carry {
		return errors.New("SNAPSHOT_CHANGED 带入内容已变化，保留工作树待核实")
	}
	clean, err := g.clean(true)
	if err != nil {
		return err
	}
	if !clean {
		// A previous attempt may have applied the patch before saving the task.
		if _, _, err = g.exec(patch, "apply", "--reverse", "--check"); err != nil {
			return errors.New("目标树已有其他改动，保留现场")
		}
		return nil
	}
	_, _, e = g.exec(patch, "apply", "--whitespace=nowarn")
	return e
}
