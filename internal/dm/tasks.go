package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type taskRepo struct {
	AddedFor      string            `json:"added_for,omitempty" yaml:"added_for,omitempty"`
	PendingSync   *syncCheckpoint   `json:"pending_sync,omitempty" yaml:"pending_sync,omitempty"`
	Rewrite       *branchRewrite    `json:"rewrite,omitempty" yaml:"rewrite,omitempty"`
	Origin        *taskOrigin       `json:"origin,omitempty" yaml:"origin,omitempty"`
	ReviewTarget  string            `json:"review_target,omitempty" yaml:"review_target,omitempty"`
	ReviewHead    string            `json:"review_head,omitempty" yaml:"review_head,omitempty"`
	ReviewState   string            `json:"review_state,omitempty" yaml:"review_state,omitempty"`
	Parked        string            `json:"parked,omitempty" yaml:"parked,omitempty"`
	Branch        string            `json:"branch"`
	Base          string            `json:"base"`
	Start         string            `json:"start"`
	StartRef      string            `json:"start_ref,omitempty" yaml:"start_ref,omitempty"`
	BaseChoice    string            `json:"base_choice,omitempty" yaml:"base_choice,omitempty"`
	BaseFetchedAt string            `json:"base_fetched_at,omitempty" yaml:"base_fetched_at,omitempty"`
	AdoptHead     string            `json:"adopt_head,omitempty" yaml:"adopt_head,omitempty"`
	Synced        string            `json:"synced"`
	Owner         string            `json:"owner"`
	Worktree      string            `json:"worktree"`
	Delivery      delivery          `json:"delivery"`
	Pushed        string            `json:"pushed,omitempty"`
	PushedAt      string            `json:"pushed_at,omitempty" yaml:"pushed_at,omitempty"`
	Review        string            `json:"review,omitempty"`
	Merged        string            `json:"merged,omitempty"`
	Adopted       bool              `json:"adopted"`
	Attached      bool              `json:"attached"`
	Retired       bool              `json:"retired,omitempty"`
	Remotes       map[string]string `json:"remote_hashes,omitempty" yaml:"remote_hashes,omitempty"`
}
type task struct {
	Addition      *repoAddition        `json:"adding,omitempty" yaml:"adding,omitempty"`
	Removed       []removedRepo        `json:"removed,omitempty" yaml:"removed,omitempty"`
	Results       []taskResult         `json:"results,omitempty" yaml:"results,omitempty"`
	ResearchTopic string               `json:"research_topic,omitempty" yaml:"research_topic,omitempty"`
	Parent        string               `json:"from_task,omitempty" yaml:"from_task,omitempty"`
	ID            string               `json:"id"`
	Title         string               `json:"title"`
	State         string               `json:"state"`
	Rev           int                  `json:"revision" yaml:"revision"`
	Updated       string               `json:"updated"`
	Depends       []string             `json:"depends_on" yaml:"depends_on"`
	Issues        []string             `json:"issues"`
	Repos         map[string]*taskRepo `json:"repositories" yaml:"repositories"`
	Summary       string               `json:"summary"`
}
type byID struct {
	ID string `json:"id"`
}

func (w *workspace) task(id string) (task, error) {
	var t task
	if err := valid(id); err != nil {
		return t, err
	}
	if err := w.read("tasks/"+id+"/task.yaml", &t); err != nil {
		return t, err
	}
	if t.ID != id || t.Rev < 1 || t.Parent != "" && (t.Parent == id || valid(t.Parent) != nil) {
		return t, errors.New("任务 ID 或版本异常")
	}
	for rid, r := range t.Repos {
		if err := valid(rid); err != nil || r == nil {
			return t, errors.New("任务仓库记录损坏")
		}
		if o := r.Origin; o != nil && (t.Parent == "" || o.Task != t.Parent || !objectID(r.Start) || !o.validVersions() || !slices.Contains([]string{"", "independent", "inherit"}, o.Resolution)) {
			return t, errors.New("派生任务来源、版本或交付范围异常")
		}
	}
	return t, nil
}
func (t *task) save(w *workspace) error {
	t.Rev++
	t.Updated = now()
	return w.save("tasks/"+t.ID+"/task.yaml", t)
}
func (w *workspace) tasks() ([]task, error) {
	dir, err := w.db("tasks")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	all := []task{}
	for _, d := range entries {
		if !d.IsDir() || !exists(filepath.Join(dir, d.Name(), "task.yaml")) {
			continue
		}
		t, err := w.task(d.Name())
		if err != nil {
			return nil, err
		}
		all = append(all, t)
	}
	return all, nil
}
func (w *workspace) checkout(t task, id string, write bool) (git, error) {
	r, ok := t.Repos[id]
	if !ok || r.Retired {
		return git{}, errors.New("未登记该工作树或已回收")
	}
	if r.Parked != "" {
		return git{}, errors.New("该工作树已暂时释放，请先 task resume")
	}
	if write {
		if r.PendingSync != nil {
			return git{}, errSyncPending
		}
		if w.Actor == "" || r.Owner != w.Actor {
			return git{}, errors.New("WRITER_MISMATCH 仅该工作树负责会话可写")
		}
		if err := w.require("development"); err != nil {
			return git{}, err
		}
		if !w.isolatedCheckout {
			if err := w.runIdle(w.Actor); err != nil {
				return git{}, err
			}
		}
		if slices.Contains([]string{"pending", "creating", "paused", "closing", "closed"}, t.State) {
			return git{}, errors.New("当前任务状态不可写")
		}
	}
	expected := "worktrees/tasks/" + t.ID + "/" + id
	if r.Worktree != expected {
		return git{}, errors.New("工作树路径与任务不匹配")
	}
	p, err := w.path(expected)
	if err != nil {
		return git{}, err
	}
	_, original, err := w.repo(id)
	if err != nil {
		return git{}, err
	}
	g, err := linked(p, original, r.Branch)
	g.reviews = &reviewedMatches{w: w, path: "local/content-reviews/" + t.ID + "/" + id + ".yaml"}
	return g, err
}
func linked(path string, original git, branch string) (git, error) {
	g := original.checkoutAt(path)
	if err := g.root(); err != nil {
		return g, err
	}
	a, err := original.common()
	if err != nil {
		return g, err
	}
	b, err := g.common()
	if err != nil {
		return g, err
	}
	current, err := g.branch()
	if err != nil {
		return g, err
	}
	if !samePath(a, b) || current != branch || samePath(original.dir, path) {
		return g, errors.New("工作树的仓库或分支与登记不符")
	}
	return g, nil
}

type repoRequest struct {
	ownerChecked bool
	Version      string   `json:"from_version,omitempty"`
	Commit       string   `json:"from_commit,omitempty"`
	Files        []string `json:"carry_files,omitempty"`
	Branch       string   `json:"branch"`
	Base         string   `json:"base"`
	BaseChoice   string   `json:"base_choice,omitempty"`
	Target       string   `json:"target"`
	Owner        string   `json:"owner,omitempty"`
	AdoptHead    string   `json:"adopt_head,omitempty"`
}
type createTaskArgs struct {
	ResearchTopic string                 `json:"research_topic,omitempty"`
	Parent        string                 `json:"from_task,omitempty"`
	Plan          string                 `json:"plan,omitempty"`
	NonCode       bool                   `json:"non_code"`
	ID            string                 `json:"id"`
	Title         string                 `json:"title"`
	Owner         string                 `json:"owner"`
	Requirements  string                 `json:"requirements"`
	Repos         map[string]repoRequest `json:"repositories"`
	Depends       []string               `json:"depends_on"`
	Issues        []string               `json:"issues"`
	Confirm       bool                   `json:"confirm"`
}

func (w *workspace) dev(id, taskID string) error {
	var s sessions
	if err := w.read(sessionsFile, &s); err != nil {
		return err
	}
	x := s.find(id)
	if x.Role != "development" || x.Task != taskID {
		return fmt.Errorf("请先通过 session bind 绑定任务 %s 的真实开发会话", taskID)
	}
	return nil
}
func (w *workspace) prepareRepo(t task, id string, in repoRequest, adopt bool) (*preparedRepo, error) {
	if err := valid(id); err != nil {
		return nil, err
	}
	c, err := w.catalog()
	if err != nil {
		return nil, err
	}
	r, ok := c.Repos[id]
	if !ok {
		return nil, fmt.Errorf("未登记的内部仓库 %s", id)
	}
	g, err := w.original(r, !adopt)
	if err != nil {
		return nil, err
	}
	if err = g.idle(); err != nil {
		return nil, err
	}
	if in.Branch == "" {
		return nil, errors.New("请提供独立的任务分支名")
	}
	if err = g.branchName(in.Branch); err != nil {
		return nil, err
	}
	if in.Branch == r.Primary || in.Branch == r.Base || in.Branch == r.Delivery.Target {
		return nil, errors.New("任务分支不能是原仓库主分支、基线或交付目标")
	}
	legacy, err := w.legacyBranch()
	if err != nil {
		return nil, err
	}
	if in.Branch == legacy || strings.HasPrefix(in.Branch, "local/") {
		return nil, errors.New("不能使用个人主干")
	}
	if in.Base == "" {
		in.Base = r.Base
	}
	if in.Base == legacy || strings.HasPrefix(in.Base, "local/") {
		return nil, errors.New("不能从个人主干开始开发")
	}
	if in.Base != r.Base && in.Target == "" {
		return nil, errors.New("覆盖基线时请明确目标分支 target")
	}
	if !adopt && t.ID != "" {
		if !in.ownerChecked {
			if err = w.dev(in.Owner, t.ID); err != nil {
				return nil, err
			}
		}
	} else {
		in.Owner = ""
	}
	point, err := w.resolveBase(id, r, g, in.Base)
	missing := errors.Is(err, errMissingBase) && point.remoteRef != "" && t.ID == "" && !adopt
	if err != nil && !missing {
		return nil, err
	}
	baseID := point.sha
	if dep, e := w.prerequisite(t, id, in.Base); e != nil {
		return nil, e
	} else if dep != "" && baseID == "" {
		return nil, errors.New("前置任务没有正式提交")
	}
	existing, err := g.rev("refs/heads/" + in.Branch)
	if err != nil {
		return nil, err
	}
	if !adopt && existing != "" {
		return nil, errors.New("开发分支已存在，请明确接管，避免复用其他任务")
	}
	if existing == "" && !englishBranch.MatchString(in.Branch) {
		return nil, errors.New("新任务分支请使用英文名称，例如 feat/product-selection")
	}
	if adopt && existing == "" {
		head, e := g.rev("HEAD")
		if e != nil || head == "" || head != in.AdoptHead {
			return nil, errors.New("接管时新建分支需明确核对原提交 adopt_head")
		}
	} else if in.AdoptHead != "" {
		return nil, errors.New("仅在接管时新建分支才可提供 adopt_head")
	}
	delivery := r.Delivery
	if in.Target != "" {
		delivery.Target = in.Target
	}
	if delivery.Target == "" {
		delivery.Target = r.Primary
	}
	if delivery.Target == in.Branch {
		return nil, errors.New("开发分支与交付目标重名")
	}
	if err = g.branchName(delivery.Target); err != nil {
		return nil, err
	}
	if delivery.Source == "" {
		delivery.Source = "{branch}"
	}
	delivery.Source = strings.ReplaceAll(delivery.Source, "{branch}", in.Branch)
	if err = g.branchName(delivery.Source); err != nil {
		return nil, err
	}
	if delivery.PushRemote == "" {
		delivery.PushRemote = r.Remote
	}
	if delivery.TargetRemote == "" {
		delivery.TargetRemote = r.Remote
	}
	rel := ""
	if t.ID != "" {
		rel = "worktrees/tasks/" + t.ID + "/" + id
		p, err := w.path(rel)
		if err != nil {
			return nil, err
		}
		if exists(p) && !adopt {
			return nil, fmt.Errorf("目标工作树目录已存在 %s", p)
		}
	}
	remotes := map[string]string{}
	for _, item := range []struct {
		tag, remote string
		push        bool
	}{{"push", delivery.PushRemote, true}, {"target", delivery.TargetRemote, false}} {
		if item.remote == "" {
			continue
		}
		h, e := g.remoteHash(item.remote, item.push)
		if e != nil {
			return nil, e
		}
		remotes[item.tag] = h
	}
	tr := &taskRepo{Branch: in.Branch, Base: in.Base, Start: baseID, Synced: baseID, Owner: in.Owner, Worktree: rel, Delivery: delivery, Adopted: adopt, AdoptHead: in.AdoptHead, Remotes: remotes}
	p := &preparedRepo{taskRepo: tr}
	if !adopt {
		p.basis, err = describeBase(id, r, g, in.Base, point)
		p.basis.Missing = missing
		if err != nil {
			return nil, err
		}
		tr.StartRef = p.basis.Ref
	}
	if (adopt || t.Parent == "") && (in.Version != "" || in.Commit != "" || len(in.Files) > 0) {
		return nil, errors.New("指定来源版本或文件需通过 from_task 创建派生任务")
	}
	if !adopt && t.Parent != "" {
		if err := w.deriveRepo(t, id, in, p, g); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func createTask(w *workspace, a createTaskArgs) (any, error) { return w.createTask(a, false) }
func adoptTask(w *workspace, a createTaskArgs) (any, error)  { return w.createTask(a, true) }
func (w *workspace) createTask(a createTaskArgs, adopt bool) (any, error) {
	if err := w.require("primary"); err != nil {
		return nil, err
	}
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	if err := valid(a.ID); err != nil {
		return nil, err
	}
	if err := safeText(a.Title, a.Requirements); err != nil {
		return nil, err
	}
	if a.NonCode && len(a.Repos) != 0 || len(a.Repos) == 0 && (adopt || a.Plan != "") || strings.TrimSpace(a.Title) == "" {
		return nil, errors.New("请确认任务名称及本次仓库范围")
	}
	p, err := w.db("tasks", a.ID, "task.yaml")
	if err != nil {
		return nil, err
	}
	if exists(p) {
		return nil, errors.New("任务已存在，使用 task show/repair 核对后继续")
	}
	withCode := !adopt && len(a.Repos) != 0
	if withCode && a.Plan == "" {
		return nil, errors.New("REQUIRES_PLAN 请先用 task plan 核对新分支及起点，由用户确认基线")
	}
	t, plan, err := w.prepareTask(a, adopt)
	if err != nil {
		return nil, err
	}
	if withCode && plan.Plan != a.Plan {
		return plan, errors.New("PLAN_CHANGED 新分支、基线、交付目标或任务范围有变化，请重新确认")
	}
	// A "creating" record is sufficient for task repair, so the original
	// request must already be durable by the time this intent is visible.
	req, err := w.db("tasks", t.ID, "requirements.md")
	if err != nil {
		return t, err
	}
	body := "# " + a.Title + "\n\n" + a.Requirements + "\n"
	if err = seed(req, []byte(body)); err != nil {
		return t, err
	}
	if saved, e := os.ReadFile(req); e != nil || string(saved) != body {
		return t, errors.New("任务需求文件已存在且内容不符，保留原文件待核对")
	}
	if err = t.save(w); err != nil {
		return nil, err
	}
	return w.createTrees(t)
}
func repairTask(w *workspace, a struct {
	ID      string `json:"id"`
	Confirm bool   `json:"confirm"`
}) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	t, err := w.task(a.ID)
	if err != nil {
		return nil, err
	}
	if w.require("primary") != nil && (t.Addition == nil || t.Addition.Actor != w.Actor || w.taskSession(t.ID) != nil) {
		return nil, errors.New("请由主会话或发起追加的任务会话恢复")
	}
	if t.State != "creating" {
		return t, errors.New("只可修复创建中断的任务")
	}
	return w.createTrees(t)
}
func (w *workspace) createTrees(t task) (any, error) {
	// Repair only the newly authorized trees. Other repositories may have
	// progressed, be dirty, parked, or have an independent writer.
	ids := keys(t.Repos)
	if t.Addition != nil {
		if err := w.activateOwners(t); err != nil {
			return t, err
		}
		ids = t.Addition.Repos
	} else if err := w.linkIssues(t); err != nil {
		return t, err
	}
	pending := false
	for _, id := range ids {
		tr := t.Repos[id]
		c, err := w.catalog()
		if err != nil {
			return t, err
		}
		r, ok := c.Repos[id]
		if !ok {
			return t, errors.New("仓库已移出清单")
		}
		g, err := w.original(r, !tr.Adopted)
		if err != nil {
			return t, err
		}
		if err = g.branchName(tr.Branch); err != nil {
			return t, err
		}
		if tr.Worktree != "worktrees/tasks/"+t.ID+"/"+id {
			return t, errors.New("工作树路径不匹配")
		}
		dir, err := w.path(tr.Worktree)
		if err != nil {
			return t, err
		}
		if tr.Adopted {
			pending = true
			if err = w.takeover(t, id, g, r, dir); err != nil {
				return t, err
			}
		} else if !exists(dir) {
			args := []string{"worktree", "add", "--no-track", "-b", tr.Branch, dir, tr.Start}
			if tr.Start == "" {
				args = []string{"worktree", "add", "--orphan", "-b", tr.Branch, dir}
			}
			if _, err = g.run(args...); err != nil {
				return t, err
			}
		}
		check, err := linked(dir, g, tr.Branch)
		if err != nil {
			return t, err
		}
		if !tr.Adopted {
			head, err := check.rev("HEAD")
			if err != nil || head != tr.Start {
				return t, errors.New("目标分支与预期基线不符，保留工作树等待核对")
			}
			if tr.Origin != nil && tr.Origin.Carry != "" {
				if err := w.applyCarry(t, id, check); err != nil {
					return t, err
				}
			}
		}
	}
	if len(t.Repos) == 0 {
		t.State = "pending"
		if e := t.save(w); e != nil {
			return t, e
		}
		return t, nil
	}
	t.Addition = nil
	t.State = "developing"
	if pending {
		t.State = "pending"
	}
	return t, t.save(w)
}

func showTask(w *workspace, a byID) (any, error) { return w.task(a.ID) }

type handoffArgs struct {
	ID       string            `json:"id"`
	Owners   map[string]string `json:"owners"`
	Revision int               `json:"revision"`
	Confirm  bool              `json:"confirm"`
}

func handoffTask(w *workspace, a handoffArgs) (any, error) {
	if err := w.require("primary"); err != nil {
		return nil, err
	}
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	t, err := w.task(a.ID)
	if err != nil {
		return nil, err
	}
	if err = stale(a.Revision, t.Rev); err != nil {
		return t, err
	}
	if t.State == "closed" || t.State == "creating" || t.State == "closing" {
		return t, errors.New("当前状态不允许交接")
	}
	for id, newOwner := range a.Owners {
		if r := t.Repos[id]; r != nil {
			if err = w.runIdle(r.Owner); err != nil {
				return t, err
			}
		}
		if err = w.dev(newOwner, t.ID); err != nil {
			return t, err
		}
		g, err := w.checkout(t, id, false)
		if err != nil {
			return t, err
		}
		if err = g.idle(); err != nil {
			return t, err
		}
		t.Repos[id].Owner = newOwner
		t.Repos[id].Attached = false
	}
	for _, r := range t.Repos {
		if r.Owner == "" {
			return t, errors.New("仍有仓库未分配写入者")
		}
	}
	t.State = "developing"
	return t, t.save(w)
}

func attached(w *workspace, a struct {
	ID      string `json:"id"`
	Repo    string `json:"repo"`
	Path    string `json:"path"`
	Managed *bool  `json:"managed"`
}) (any, error) {
	t, err := w.task(a.ID)
	if err != nil {
		return nil, err
	}
	g, err := w.checkout(t, a.Repo, true)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(a.Path) || !samePath(g.dir, a.Path) || a.Managed == nil || *a.Managed {
		return nil, errors.New("需要桌面端回执中的非托管检出绝对路径")
	}
	t.Repos[a.Repo].Attached = true
	return t, t.save(w)
}
