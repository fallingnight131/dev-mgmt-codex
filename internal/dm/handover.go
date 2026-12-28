package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

type transferArgs struct {
	Previous string `json:"previous"`
	Evidence string `json:"evidence"`
	Confirm  bool   `json:"confirm"`
}

func transfer(w *workspace, in transferArgs) (any, error) {
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	if valid(w.Actor, in.Previous) != nil || in.Evidence == "" || safeText(in.Evidence) != nil {
		return nil, errors.New("请核实新旧会话与工作交接")
	}
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	if s.Primary.ID != in.Previous || s.find(w.Actor).ID != "" {
		return nil, errors.New("原主会话已变更或当前会话另有职责")
	}
	if e := w.runIdle(s.Primary.ID); e != nil {
		return nil, e
	}
	if e := w.save("local/transfer/"+token()+".yaml", Object{"old": s.Primary, "new": w.Actor, "evidence": in.Evidence, "at": now()}); e != nil {
		return nil, e
	}
	s.Primary = session{ID: w.Actor, Role: "primary", Title: "主工作会话"}
	return s, w.save(sessionsFile, s)
}

type historical struct {
	Release  bool     `json:"release_closed_research,omitempty" yaml:"release_closed_research,omitempty"`
	Session  string   `json:"session"`
	State    string   `json:"state"`
	Revision int      `json:"revision"`
	Path     string   `json:"original_path" yaml:"original_path"`
	Cursor   string   `json:"last_turn" yaml:"last_turn"`
	Facts    []string `json:"facts"`
	Tasks    []string `json:"tasks"`
	Evidence string   `json:"evidence"`
	Receipt  string   `json:"receipt"`
	Clear    bool     `json:"safe_to_archive" yaml:"safe_to_archive"`
	At       string   `json:"at"`
}

// Session IDs and original paths never enter portable project memory. The
// caller must read the actual chat and record the latest checked turn.
func historySession(w *workspace, in historical) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if e := valid(in.Session); e != nil {
		return nil, e
	}
	if e := safeObject(in); e != nil {
		return nil, e
	}
	if !slices.Contains([]string{"inventory", "blocked", "extracted", "verified", "archived", "already_archived"}, in.State) {
		return nil, errors.New("无效的历史交接阶段")
	}
	var s sessions
	if e := w.read(sessionsFile, &s); e != nil {
		return nil, e
	}
	var history map[string]historical
	const file = "local/history.yaml"
	if e := optional(w.read(file, &history)); e != nil {
		return nil, e
	}
	if history == nil {
		history = map[string]historical{}
	}
	old := history[in.Session]
	// A previous run may have persisted the desktop receipt and stopped
	// before removing the legacy binding. Only that exact proof may resume.
	if old.Release && old.Session == in.Session && old.State == "already_archived" && in.Release && in.Clear && in.State == old.State &&
		in.Receipt == old.Receipt && in.Cursor == old.Cursor && slices.Equal(in.Tasks, old.Tasks) {
		if s.find(in.Session).ID == "" {
			return old, nil
		}
		return old, w.releaseResearch(s, old)
	}
	if e := stale(in.Revision, old.Revision); e != nil {
		return old, e
	}
	if old.State == "archived" || old.State == "already_archived" {
		return old, errors.New("已核实归档，不重复归档")
	}
	if in.Path == "" {
		in.Path = old.Path
	}
	if strings.TrimSpace(in.Path) == "" || strings.TrimSpace(in.Evidence) == "" {
		return nil, errors.New("请说明项目原路径、提取依据或阻塞原因")
	}
	if in.State != "inventory" && in.State != "blocked" {
		if strings.TrimSpace(in.Cursor) == "" {
			return nil, errors.New("需要最后核对的轮次或更新时间")
		}
		idx, e := w.memoryIndex()
		if e != nil {
			return nil, e
		}
		for _, id := range in.Facts {
			if _, ok := idx.Records[id]; !ok {
				return nil, fmt.Errorf("未找到记忆 %s", id)
			}
		}
		for _, id := range in.Tasks {
			if _, e = w.task(id); e != nil {
				return nil, e
			}
		}
	}
	if in.Clear && in.State != "already_archived" {
		if err := w.pictureClear(session{ID: in.Session}); err != nil {
			return old, err
		}
	}
	if in.State == "archived" {
		d, err := w.desktopRecord()
		if err != nil {
			return nil, err
		}
		if d.Primary != w.Actor || d.Plan.check(s.Primary.ID, s.Operations.ID) != nil || !d.Plan.includes(in.Session) {
			return old, errors.New("本次会话交接未授权归档此会话，请重新确认清单")
		}
		if old.State != "verified" || old.Cursor != in.Cursor || !old.Clear || !in.Clear || strings.TrimSpace(in.Receipt) == "" || !slices.Equal(old.Tasks, in.Tasks) || !slices.Equal(old.Facts, in.Facts) {
			return old, errors.New("归档前需先复核最后进度、交接范围及实际回执")
		}
	}
	if in.State == "already_archived" && strings.TrimSpace(in.Receipt) == "" {
		return nil, errors.New("请提供平台已归档状态")
	}
	if in.Release {
		if !in.Clear || !slices.Contains([]string{"verified", "already_archived"}, in.State) {
			return old, errors.New("旧调研会话先核实交接，再登记已归档回执")
		}
		if in.State == "already_archived" && (!old.Release || old.State != "verified" || old.Cursor != in.Cursor ||
			!slices.Equal(old.Tasks, in.Tasks) || !slices.Equal(old.Facts, in.Facts) || old.Evidence != in.Evidence || old.Path != in.Path) {
			return old, errors.New("请先复核同一调研会话、最后轮次和交接依据")
		}
		if e := w.checkClosedResearch(s, in); e != nil {
			return old, e
		}
	} else if in.Clear || in.State == "archived" || in.State == "already_archived" {
		if s.find(in.Session).ID != "" {
			return nil, errors.New("保留当前长期会话和仍绑定的工作会话")
		}
	}
	in.At = now()
	in.Revision++
	history[in.Session] = in
	if err := w.save(file, history); err != nil {
		return in, err
	}
	if in.Release && in.State == "already_archived" {
		return in, w.releaseResearch(s, in)
	}
	return in, nil
}

func (w *workspace) checkClosedResearch(s sessions, in historical) error {
	x := s.find(in.Session)
	if x.Role != "research" || x.Task == "" || len(in.Tasks) != 1 || in.Tasks[0] != x.Task {
		return errors.New("只可补办已完结任务独占的调研会话")
	}
	t, err := w.task(x.Task)
	if err != nil || t.State != "closed" {
		return errors.New("调研任务尚未完结")
	}
	if err = w.guardRotation("task archived"); err != nil {
		return err
	}
	if ex, err := w.ownedExperiments(x.ID); err != nil || len(ex) != 0 {
		return errors.New("请先核实并收尾实验工作树")
	}
	if err = w.runIdle(x.ID); err != nil {
		return err
	}
	return w.pictureClear(x)
}

func (w *workspace) releaseResearch(s sessions, in historical) error {
	if err := w.checkClosedResearch(s, in); err != nil {
		return err
	}
	s.Others = slices.DeleteFunc(s.Others, func(x session) bool { return x.ID == in.Session })
	return w.save(sessionsFile, s)
}

type experiment struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Owner    string `json:"owner"`
	Base     string `json:"base"`
	Worktree string `json:"worktree"`
	Evidence string `json:"evidence"`
	State    string `json:"state"`
}
type experimentArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Base     string `json:"base"`
	Evidence string `json:"evidence"`
	Confirm  bool   `json:"confirm"`
}

func experimentCreate(w *workspace, a experimentArgs) (any, error) {
	if e := w.require("research", "development", "troubleshooting", "review"); e != nil {
		return nil, e
	}
	if e := approval(a.Confirm); e != nil {
		return nil, e
	}
	if e := valid(a.ID, a.Repo); e != nil {
		return nil, e
	}
	r, g, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	if a.Base == "" {
		a.Base = r.Base
	}
	sha, e := w.baseID(a.Repo, r, g, a.Base)
	if e != nil || sha == "" {
		return nil, errors.New("请指定本地可读取的实验基线")
	}
	file := "local/experiments/" + a.ID + "/" + a.Repo + ".yaml"
	var old experiment
	if e = optional(w.read(file, &old)); e != nil {
		return nil, e
	}
	x := experiment{ID: a.ID, Repo: a.Repo, Owner: w.Actor, Base: sha, Worktree: "worktrees/experiments/" + a.ID + "/" + a.Repo, State: "creating"}
	if old.ID != "" && old != x {
		return nil, errors.New("实验 ID 已使用或创建条件已变化")
	}
	path, e := w.path(x.Worktree)
	if e != nil {
		return nil, e
	}
	if exists(path) {
		if old.ID == "" {
			return nil, errors.New("目标目录已被占用")
		}
		// A previous invocation may have finished the Git operation and
		// exited before recording its receipt. Never adopt a different tree.
		check, err := linked(path, g, "")
		if err != nil {
			return nil, err
		}
		if head, err := check.rev("HEAD"); err != nil || head != x.Base {
			return nil, errors.New("实验工作树基线已变化，保留现场待核对")
		}
	} else {
		if e = w.save(file, x); e != nil {
			return nil, e
		}
		if _, e = g.run("worktree", "add", "--detach", path, sha); e != nil {
			return x, e
		}
	}
	x.State = "active"
	return x, w.save(file, x)
}
func experimentClose(w *workspace, a experimentArgs) (any, error) {
	if e := approval(a.Confirm); e != nil {
		return nil, e
	}
	if e := valid(a.ID, a.Repo); e != nil {
		return nil, e
	}
	if a.Evidence == "" || safeText(a.Evidence) != nil {
		return nil, errors.New("请先保存实验结果和复现方法")
	}
	file := "local/experiments/" + a.ID + "/" + a.Repo + ".yaml"
	var x experiment
	if e := w.read(file, &x); e != nil {
		return nil, e
	}
	if x.Owner != w.Actor || x.ID != a.ID || x.Repo != a.Repo || x.Worktree != "worktrees/experiments/"+a.ID+"/"+a.Repo || (x.State != "active" && x.State != "closing") {
		return nil, errors.New("请核对实验所有权、工作树和状态")
	}
	_, original, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	path, e := w.path(x.Worktree)
	if e != nil {
		return nil, e
	}
	if x.State == "closing" && !exists(path) {
		if x.Evidence != a.Evidence {
			return nil, errors.New("回收中断，实验结论已变化")
		}
		x.State = "closed"
		return x, w.save(file, x)
	}
	g, e := linked(path, original, "")
	if e != nil {
		return nil, e
	}
	if e = g.idle(); e != nil {
		return nil, e
	}
	if clean, e := g.clean(true); e != nil || !clean {
		return nil, errors.New("实验仍有本地文件，请先核实成果")
	}
	if sha, e := g.rev("HEAD"); e != nil || sha != x.Base {
		return nil, errors.New("实验有独立提交，不能直接回收")
	}
	x.State = "closing"
	x.Evidence = a.Evidence
	if e = w.save(file, x); e != nil {
		return nil, e
	}
	if _, e = original.run("worktree", "remove", path); e != nil {
		return nil, e
	}
	x.State = "closed"
	return x, w.save(file, x)
}
