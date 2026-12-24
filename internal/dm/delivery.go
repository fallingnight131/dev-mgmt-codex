package dm

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

type pushArgs struct {
	ForceWithLease     string `json:"force_with_lease,omitempty"`
	ImpactAcknowledged bool   `json:"impact_acknowledged,omitempty"`
	Coordinated        bool   `json:"coordinated,omitempty"`
	IncludeInherited   bool   `json:"include_inherited"`
	ID                 string `json:"id"`
	Repo               string `json:"repo"`
	Account            string `json:"account"`
	Plan               string `json:"plan"`
	Confirm            bool   `json:"confirm"`
}

func (w *workspace) checkBinding(t task, id string, g git) error {
	if e := w.deliveryClear(t.ID); e != nil {
		return e
	}
	tr := t.Repos[id]
	if tr.PendingSync != nil {
		return errSyncPending
	}
	r, _, e := w.repo(id)
	if e != nil {
		return e
	}
	d := tr.Delivery
	personal, e := w.legacyBranch()
	if e != nil {
		return e
	}
	if d.Source == r.Primary || d.Source == r.Delivery.Target || d.Source == d.Target || d.Source == personal || strings.HasPrefix(d.Source, "local/") || tr.Branch == personal || strings.HasPrefix(tr.Branch, "local/") || g.branchName(d.Source) != nil || g.branchName(d.Target) != nil {
		return errors.New("禁止向正式分支、个人主干或未知目标推送")
	}
	for _, item := range []struct {
		tag, remote string
		push        bool
	}{{"push", d.PushRemote, true}, {"target", d.TargetRemote, false}, {"push", d.PushRemote, false}} {
		hash, e := g.remoteHash(item.remote, item.push)
		if e != nil || hash != tr.Remotes[item.tag] {
			return errors.New("远端缺失、已变化或读写地址不同，请先核实并重新绑定")
		}
	}
	for _, idp := range t.Depends {
		p, err := w.task(idp)
		if err != nil {
			return err
		}
		if a := p.Repos[id]; legacyBase(tr, a) && a.Merged == "" {
			return errors.New("未交付的旧任务基线请先核实 task link，运行依赖无需转换")
		}
	}
	if tr.Origin != nil && (d.Source == tr.Origin.Source || d.Target == tr.Origin.Source || d.Target == tr.Origin.Branch) {
		return errors.New("不能覆盖来源任务分支")
	}
	return nil
}

func (w *workspace) checkDelivery(t task, id string, g git) error {
	if e := w.checkBinding(t, id, g); e != nil {
		return e
	}
	for _, dep := range t.Depends {
		p, e := w.task(dep)
		if e != nil {
			return e
		}
		for _, link := range p.Repos {
			if link.Merged == "" {
				return fmt.Errorf("依赖 %s 尚未核实交付", dep)
			}
		}
	}
	return w.deliveryReady(t, id, g)
}
func gitPush(w *workspace, in pushArgs) (any, error) {
	t, g, e := w.writer(in.ID, in.Repo, "")
	if e != nil {
		return nil, e
	}
	if e = w.checkBinding(t, in.Repo, g); e != nil {
		return nil, e
	}
	if in.Account == "" || safeText(in.Account) != nil {
		return nil, errors.New("请先核对远端账号")
	}
	tr := t.Repos[in.Repo]
	d := tr.Delivery
	head, e := g.rev("HEAD")
	if e != nil || head == "" || head == tr.Start {
		return nil, errors.New("没有新提交")
	}
	heads, e := g.remoteBranches(d.PushRemote)
	if e != nil {
		return nil, e
	}
	before := heads[d.Source]
	result := Object{"task": t.ID, "repo": in.Repo, "head": head, "account": in.Account, "remote_before": before, "binding": tr.Remotes, "delivery": d}
	var lease *leasePlan
	if before != "" && before != head {
		ok, e := g.ancestor(before, head)
		if e != nil || before != tr.Pushed && (tr.Rewrite == nil || before != tr.Rewrite.Scope.Expected) {
			return result, errors.New("远端源分支出现未登记更新，停止推送")
		}
		if !ok {
			lease, e = w.planLease(g, t, in.Repo, before, head)
			if e != nil {
				return result, e
			}
			result["lease"] = lease
		}
	}
	if (tr.Pushed != "" || tr.Rewrite != nil) && before == "" {
		return result, errors.New("登记的远端分支已被删除，停止重建")
	}
	if in.ForceWithLease != "" && lease == nil {
		return result, errors.New("无需或不允许强推，请重新核实普通推送计划")
	}
	if e = w.checkSourceRange(in.Repo, tr, g, head); e != nil {
		return result, e
	}
	if e = inheritedPush(g, tr, heads, head, result); e != nil {
		return result, e
	}
	upstream := tr.Synced
	args := []string{"log", "--format=%H%x00%s", "--no-show-signature", head}
	if upstream != "" {
		args = append(args, "^"+upstream)
	}
	if o := tr.Origin; o != nil && o.Main != "" && o.Resolution == "" {
		if included, e := g.ancestor(o.Main, head); e != nil || !included {
			return nil, errors.New("已同步主干不在当前分支，请核对实际范围")
		}
		args = append(args, "^"+o.Main)
	}
	// A published B can retain a copy of A even after a squash or merge on
	// the formal line. Never report that old prefix as B's own commits.
	if o := tr.Origin; o != nil && o.Landed != "" && o.Resolution == "" {
		if known, err := g.rev(o.boundary()); err != nil {
			return nil, err
		} else if known != "" {
			args = append(args, "^"+known)
		}
	}
	changes, e := g.run(args...)
	if e != nil {
		return nil, e
	}
	if changes == "" || strings.Contains(changes, "\x00dev-mgmt: local preview only") || safeText(changes) != nil {
		return nil, errors.New("包含临时预览版本、无独立提交或说明需脱敏")
	}
	result["commits"] = strings.ReplaceAll(changes, "\x00", " ")
	plan := fingerprint(result)
	result["plan"] = plan
	if !in.Confirm {
		return result, nil
	}
	if plan != in.Plan {
		return result, errors.New("PLAN_CHANGED 请核对远端及交付范围")
	}
	if result["inherited_commits"] != nil && !in.IncludeInherited {
		return result, errors.New("INHERITED_COMMITS 首次发布的来源提交须另行确认 include_inherited")
	}
	if before != head {
		push := []string{"push", "--no-follow-tags", "--recurse-submodules=no", "--porcelain"}
		ref := "refs/heads/" + d.Source
		if lease != nil {
			if e = lease.authorize(in); e != nil {
				return result, e
			}
			push = append(push, "--force-with-lease="+ref+":"+before)
		}
		if _, e = g.run(append(push, d.PushRemote, head+":"+ref)...); e != nil {
			return result, e
		}
	}
	updated, e := g.remoteBranches(d.PushRemote)
	if e != nil || updated[d.Source] != head {
		return result, errors.New("未能核实推送回执，先查询远端，不要盲目重试")
	}
	if tr.Pushed != head {
		tr.Merged = ""
	}
	if tr.Rewrite != nil {
		result["rewrite"] = tr.Rewrite
		if e = w.refreshSource(g, in.Repo, tr, head); e != nil {
			return result, e
		}
		tr.Rewrite = nil
	}
	tr.Pushed, tr.PushedAt = head, now()
	if e = t.save(w); e != nil {
		return result, e
	}
	result["verified"] = head
	return result, w.save("tasks/"+t.ID+"/push/"+in.Repo+"/"+head+".yaml", result)
}

type reviewArgs struct {
	ID       string `json:"id"`
	Repo     string `json:"repo"`
	Platform string `json:"platform"`
	Source   string `json:"source_branch"`
	Target   string `json:"target_branch"`
	URL      string `json:"url"`
	Head     string `json:"head"`
	State    string `json:"state"`
	Merged   string `json:"merge_commit"`
	Evidence string `json:"evidence"`
}

// A paused or retired task no longer has a checkout. Its matching remote
// receipt can still be verified by the primary, without reopening the task.
func (w *workspace) reviewRepo(t task, id string) (git, bool, error) {
	if tr := t.Repos[id]; tr != nil && (tr.Retired || tr.Parked != "") {
		if e := w.require("primary"); e != nil {
			return git{}, true, e
		}
		_, g, e := w.repo(id)
		return g, true, e
	}
	g, e := w.checkout(t, id, false)
	return g, false, e
}

func reviewTargetOK(tr *taskRepo, target string) bool {
	return target == tr.Delivery.Target || tr.Origin != nil && target != "" && target == tr.Origin.Source
}

// Network publishing belongs to the authorized GitHub or GitLab client.
// This command only records a matching, already observed platform receipt.
func recordReview(w *workspace, in reviewArgs) (any, error) {
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	g, offline, e := w.reviewRepo(t, in.Repo)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[in.Repo]
	d := tr.Delivery
	if in.Source != d.Source || !reviewTargetOK(tr, in.Target) || !publicLink(in.URL) || in.Head == "" || in.Head != tr.Pushed || in.Evidence == "" || safeObject(in) != nil {
		return nil, errors.New("回执与已核实推送、目标或平台链接不符")
	}
	if !slices.Contains([]string{"github", "gitlab"}, in.Platform) || d.Platform != "" && in.Platform != d.Platform {
		return nil, errors.New("平台不匹配")
	}
	if !slices.Contains([]string{"open", "closed", "merged", "draft"}, in.State) {
		return nil, errors.New("未知评审状态")
	}
	if tr.Review != "" && tr.Review != in.URL {
		return nil, errors.New("已有关联请求，先核对原链接")
	}
	if in.State == "merged" {
		if !objectID(in.Merged) || in.Target != d.Target {
			return nil, errors.New("需要平台的完整合入提交 ID")
		}
		tr.Merged = in.Merged
	}
	if !offline {
		if head, e := g.rev("HEAD"); e != nil || head != tr.Pushed {
			return nil, errors.New("当前分支还有尚未交付的提交")
		}
	}
	if tr.Merged != "" && in.State != "merged" {
		return nil, errors.New("已有合入凭证，不能降级评审状态")
	}
	tr.ReviewTarget, tr.ReviewState, tr.ReviewHead = in.Target, in.State, in.Head
	tr.Review = in.URL
	if e = w.save("tasks/"+t.ID+"/reviews/"+in.Repo+"/"+token()+".yaml", in); e != nil {
		return nil, e
	}
	if e = t.save(w); e != nil {
		return t, e
	}
	return t, nil
}
func objectID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

type bindRemoteArgs struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo"`
	Revision int      `json:"revision"`
	Delivery delivery `json:"delivery"`
	Confirm  bool     `json:"confirm"`
}

func bindRemote(w *workspace, in bindRemoteArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = stale(in.Revision, t.Rev); e != nil {
		return nil, e
	}
	g, e := w.checkout(t, in.Repo, false)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[in.Repo]
	d := in.Delivery
	if tr.Pushed != "" || tr.Review != "" || tr.Rewrite != nil {
		return nil, errors.New("分支已有交付记录，不能改写归属")
	}
	remote, e := g.remoteHash(d.PushRemote, true)
	if e != nil {
		return nil, e
	}
	target, e := g.remoteHash(d.TargetRemote, false)
	if e != nil {
		return nil, e
	}
	tr.Remotes = map[string]string{"push": remote, "target": target}
	tr.Delivery = d
	if e = w.checkBinding(t, in.Repo, g); e != nil {
		return nil, e
	}
	if e = t.save(w); e != nil {
		return t, e
	}
	return t, nil
}
