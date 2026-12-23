package dm

import (
	"errors"
	"fmt"
	"os"
)

func nativeState(id, repo string) string {
	return "state/native-commits/" + id + "/" + repo + ".yaml"
}

func (w *workspace) nativeIdle(id, repo string) error {
	path, err := w.db(nativeState(id, repo))
	if err != nil {
		return err
	}
	if _, err = os.Lstat(path); os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("NATIVE_COMMIT_PENDING 先用 git commit-record 核实原生提交或取消尚未执行的交接，勿重复提交")
}

// Never take a cleanup path from a request or a saved receipt. The plan
// digest names an index exclusively owned by this handoff.
func (p commitPlan) nativeIndex(w *workspace) (string, error) {
	if p.Request.Staged {
		return "", nil
	}
	return w.db("cache", "native-"+p.Request.Plan+".index")
}

func (p commitPlan) handoff(w *workspace, g git, result Object) (any, error) {
	idx, err := p.nativeIndex(w)
	if err != nil {
		return nil, err
	}
	if idx != "" && exists(idx) {
		return nil, errors.New("原生提交的隔离索引已存在，请先核对现场")
	}
	// Persist first so an interrupted read-tree leaves a cancellable handoff.
	if err = w.save(nativeState(p.Request.ID, p.Request.Repo), p); err != nil {
		return nil, err
	}
	if idx != "" {
		if _, err = g.withIndex(idx).run("read-tree", p.Tree); err != nil {
			return nil, fmt.Errorf("NATIVE_COMMIT_PENDING 索引准备中断，先用 git commit-record 核实并取消交接: %w", err)
		}
	}
	result["action"] = "run_native_commit"
	result["worktree"], result["index_file"], result["message"] = g.dir, idx, p.message()
	return result, nil
}

type nativeRecordArgs struct {
	ID      string `json:"id"`
	Repo    string `json:"repo"`
	Plan    string `json:"plan"`
	Commit  string `json:"commit"`
	Cancel  bool   `json:"cancel"`
	Confirm bool   `json:"confirm"`
}

func gitCommitRecord(w *workspace, a nativeRecordArgs) (any, error) {
	t, err := w.task(a.ID)
	if err != nil {
		return nil, err
	}
	g, err := w.checkout(t, a.Repo, true)
	if err != nil {
		return nil, err
	}
	if err = g.idle(); err != nil {
		return nil, err
	}
	var p commitPlan
	state := nativeState(a.ID, a.Repo)
	if err = w.read(state, &p); err != nil {
		return nil, err
	}
	in := p.Request
	result := p.report()
	if !in.Confirm || !in.NativeAuthorized || in.Executor != "native" || in.ID != a.ID || in.Repo != a.Repo ||
		p.Owner != w.Actor || p.Branch != t.Repos[a.Repo].Branch || result["plan"] != in.Plan || safeObject(p) != nil {
		return nil, errors.New("原生交接记录与分支、会话或计划不符")
	}
	head, err := g.rev("HEAD")
	if err != nil {
		return nil, err
	}
	idx, err := p.nativeIndex(w)
	if err != nil {
		return nil, err
	}
	if !a.Confirm {
		result["action"], result["head"] = "check_native_commit", head
		result["worktree"], result["index_file"], result["message"] = g.dir, idx, p.message()
		return result, nil
	}
	if a.Plan != in.Plan {
		return nil, errors.New("PLAN_CHANGED 请核对原生交接计划")
	}
	var receipt any
	if a.Cancel {
		if head != p.Base || a.Commit != "" {
			return nil, errors.New("已经产生提交或 HEAD 变化，不能取消原生交接")
		}
		receipt = Object{"cancelled": true, "plan": in.Plan}
	} else {
		if !objectID(a.Commit) || head != a.Commit || head == p.Base {
			return nil, errors.New("请提供原生提交后当前 HEAD 的完整提交号，勿重复执行提交")
		}
		receipt, err = p.record(w, t, g, head, result)
		if err != nil {
			return receipt, err
		}
	}
	if idx != "" {
		if err = os.Remove(idx); err != nil && !os.IsNotExist(err) {
			return receipt, err
		}
	}
	path, err := w.db(state)
	if err != nil {
		return receipt, err
	}
	return receipt, os.Remove(path)
}
