package dm

import (
	"errors"
	"os"
	"strings"
)

// Observations never grant permission to repeat a write. Only an explicit
// push check contacts a remote. Instance probes use trusted scripts.
type reconcileArgs struct {
	Kind      string           `json:"kind"`
	ID        string           `json:"id"`
	Repo      string           `json:"repo"`
	Head      string           `json:"head"`
	Tree      string           `json:"tree"`
	Base      string           `json:"base"`
	Identity  string           `json:"identity"`
	Decisions []secretDecision `json:"decisions"`
	Review    *reviewArgs      `json:"review"`
	Instance  string           `json:"instance_id"`
	Confirm   bool             `json:"confirm"`
	Plan      string           `json:"plan"`
}

func reconcile(w *workspace, a reconcileArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	switch a.Kind {
	case "instance":
		return w.reconcileInstance(a)
	case "review":
		if a.Review == nil {
			return listReviews(w, taskRepoQuery{a.ID, a.Repo})
		}
		in := *a.Review
		if in.ID != "" && in.ID != a.ID || in.Repo != "" && in.Repo != a.Repo {
			return nil, errors.New("回执与待核对的任务或仓库不符")
		}
		in.ID, in.Repo = a.ID, a.Repo
		return checkReview(w, in, a.Confirm)
	case "git", "commit", "push":
	default:
		return nil, errors.New("核对范围请选择 git、commit、push、review 或 instance")
	}
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	g, e := w.checkout(t, a.Repo, false)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[a.Repo]
	head, e := g.rev("HEAD")
	if e != nil || !objectID(head) {
		return nil, errors.New("无法核实本地提交")
	}
	result := Object{"task": t.ID, "repo": a.Repo, "head": head, "branch": tr.Branch, "owner": tr.Owner, "pushed": tr.Pushed, "review_head": tr.ReviewHead, "operation": "observation"}
	if a.Head != "" && head != a.Head {
		return result, errors.New("PLAN_CHANGED 实际头提交与指定版本不符")
	}
	if a.Kind == "git" {
		if a.Confirm {
			return result, errors.New("git 仅盘点，请指定待补记的事实类型")
		}
		result["pending_sync"] = tr.PendingSync != nil
		result["rewrite"] = tr.Rewrite
		if tr.Origin != nil {
			contains, err := g.ancestor(tr.Origin.boundary(), head)
			result["boundary_verified"] = err == nil && contains
		}
		inventory, e := g.pendingChanges()
		if e != nil {
			return result, e
		}
		result["changes"] = inventory.Changes
		return result, nil
	}
	if a.Confirm {
		if e = w.taskRole(t, "primary"); e != nil {
			return result, e
		}
		if tr.PendingSync != nil {
			return result, errSyncPending
		}
		if e = w.nativeIdle(t.ID, a.Repo); e != nil {
			return result, e
		}
		if e = g.idle(); e != nil {
			return result, e
		}
	}
	dir := "commits"
	if a.Kind == "push" {
		dir = "push"
		if e = w.checkBinding(t, a.Repo, g); e != nil {
			return result, e
		}
		d := tr.Delivery
		heads, e := g.remoteBranches(d.PushRemote)
		if e != nil {
			return result, e
		}
		result["delivery"], result["binding"], result["remote_actual"] = d, tr.Remotes, heads[d.Source]
		if heads[d.Source] != head {
			return result, errors.New("REMOTE_CHANGED 未核实该版本已推送，请先比较远端源分支")
		}
		if e = w.checkSourceRange(a.Repo, tr, g, head); e != nil {
			return result, e
		}
	} else if e = w.inspectObserved(a, g, head, result); e != nil {
		return result, e
	}
	path := "tasks/" + t.ID + "/" + dir + "/" + a.Repo + "/" + head + ".yaml"
	var receipt Object
	err := w.read(path, &receipt)
	if err == nil {
		if a.Kind == "push" && receipt["verified"] != head || a.Kind == "commit" && receipt["commit"] != head {
			return result, errors.New("原回执与实际版本不一致，请核查")
		}
		if a.Kind != "push" || tr.Pushed == head {
			result["recorded"] = true
			return result, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	result["plan"] = fingerprint([]any{result, t.Rev, a.Decisions})
	if !a.Confirm {
		return result, nil
	}
	if a.Plan != result["plan"] {
		return result, errors.New("PLAN_CHANGED 补记对象或核对依据已变化")
	}
	if again, e := g.rev("HEAD"); e != nil || again != head {
		return result, errors.New("PLAN_CHANGED 补记前本地版本已变化")
	}
	result["observed_at"], result["recorded_by"] = now(), w.Actor
	if a.Kind == "push" {
		if e = w.archivePointer(t.ID, a.Repo, tr); e != nil {
			return result, e
		}
		return w.recordPushFact(t, a.Repo, g, head, result)
	}
	result["commit"] = head
	return result, w.save(path, result)
}
func (w *workspace) inspectObserved(a reconcileArgs, g git, head string, result Object) error {
	who, e := w.person(a.Repo, a.Identity)
	if e != nil {
		return e
	}
	raw, e := g.run("show", "-s", "--no-show-signature", "--format=%T%x00%P%x00%an%x00%ae%x00%cn%x00%ce", head)
	if e != nil {
		return e
	}
	fields := strings.Split(raw, "\x00")
	if len(fields) != 6 || !objectID(fields[0]) || fields[1] != "" && !objectID(fields[1]) {
		return errors.New("合并提交需要单独核实父版本，不能按普通提交补记")
	}
	tree, base := fields[0], fields[1]
	result["tree"], result["base"] = tree, base
	if a.Tree != "" && tree != a.Tree || a.Base != "" && a.Base != base {
		return errors.New("PLAN_CHANGED 实际提交树或父提交不符")
	}
	result["identity_matches"] = fields[2] == who.Name && fields[3] == who.Email && fields[4] == who.Name && fields[5] == who.Email
	scan := newCommitScan(base, commitArgs{Executor: "native"}, nil)
	scan.group = fingerprint([]string{a.ID, a.Repo, head, tree})
	names, e := g.scanTree(base, tree, scan)
	if e != nil {
		return e
	}
	result["files"] = names
	if len(scan.findings) > 0 {
		result["findings"] = scan.findings
	}
	if e = scan.check(a.Decisions, true); e != nil {
		return e
	}
	if !result["identity_matches"].(bool) {
		return errors.New("实际提交身份与项目所选身份不符，请单独核实")
	}
	return nil
}
func (w *workspace) reconcileInstance(a reconcileArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if a.Confirm {
		return nil, errors.New("实例核对只读，需恢复中断时使用 ops recover")
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	r, ok := live[a.Instance]
	if !ok || r.Run == nil {
		return nil, errors.New("请指定已登记的实例")
	}
	s, e := w.boundSpec(r.Run, r.Config)
	if e != nil {
		return nil, e
	}
	observed := map[string]probe{}
	result := Object{"instance_id": a.Instance, "recorded": r.Services, "observed": observed}
	var changed []string
	for _, id := range keys(r.Services) {
		p, e := w.probe(s, id)
		if e != nil {
			return result, e
		}
		observed[id] = p
		prior := r.Services[id]
		if prior.State == "stopped" && p.State == "absent" {
			continue
		}
		if !prior.matches(p) || p.State != prior.State || p.URL != prior.URL || !watchMatches(p, s.Services[id], r.Run) {
			changed = append(changed, id)
		}
	}
	result["changed"] = changed
	result["matches"] = len(changed) == 0
	return result, nil
}
func nextStep(err error) Object {
	for _, entry := range []struct{ code, blocked, check, alternative string }{
		{"PLAN_CHANGED", "执行旧计划", "核对 data 中的实际版本、范围和归属", "仅重算有变化的部分，范围扩大时再确认"},
		{"REMOTE_CHANGED", "远端改写", "比较真实源引用与原预期值", "保留本地结果，另行核对新提交"},
		{"SHARED_BRANCH", "按未知协作关系发布", "核实协作者与下游", "明确只需本地时可用 git sync-plan 的 local_base"},
		{"OPERATIONS_REQUIRED", "修改运行实例", "核对已绑定负责人和在途请求", "先查 ops resolve，按本次授权选择执行方"},
		{"WRITER_MISMATCH", "写入其他工作树", "reconcile kind=git 查看 owner", "由当前负责人执行，或授权交接"},
		{"UNKNOWN_RECEIPT", "重复外部写入", "先用原请求编号查平台或实际版本", "用 reconcile 补记已核实的事实"},
		{"未能核实推送回执", "重复推送", "reconcile kind=push 对比远端源分支", "保留原提交，核实后补记"},
		{"SECRET_REVIEW_REQUIRED", "有关文件的提交或复制", "核实脱敏命中的来源和历史", "其他独立分组可继续，不得掩盖真实凭据"},
	} {
		if strings.HasPrefix(err.Error(), entry.code) {
			return Object{"code": entry.code, "blocked": entry.blocked, "check": entry.check, "alternative": entry.alternative}
		}
	}
	return nil
}
