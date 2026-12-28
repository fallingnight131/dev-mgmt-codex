package dm

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type reviewRef struct {
	Ref  string
	SHA  string
	Repo struct {
		FullName string `json:"full_name"`
	}
}
type pipelineInfo struct {
	ID     int64
	SHA    string
	Status string
	Web    string `json:"web_url"`
}
type apiRecord struct {
	HeadPipeline *pipelineInfo `json:"head_pipeline"`
	Number       int
	IID          int
	HTML         string `json:"html_url"`
	Web          string `json:"web_url"`
	State        string
	Updated      string `json:"updated_at"`
	Head         reviewRef
	Base         reviewRef
	Merged       bool
	Draft        bool
	MergeSHA     string `json:"merge_commit_sha"`
	SquashSHA    string `json:"squash_commit_sha"`
	SHA          string
	Source       string `json:"source_branch"`
	Target       string `json:"target_branch"`
	SourceID     int64  `json:"source_project_id"`
	TargetID     int64  `json:"target_project_id"`
	IsPR         any    `json:"pull_request"`
}

func (r apiRecord) link() (int, string) {
	if r.IID != 0 {
		return r.IID, r.Web
	}
	return r.Number, r.HTML
}
func (f forge) normalize(r apiRecord, tr *taskRepo) (reviewArgs, error) {
	a := f.request
	number, link := r.link()
	if !f.urlMatches(link, "review", number) || a.Number != 0 && a.Number != number {
		return reviewArgs{}, errors.New("评审编号、项目或 URL 不匹配")
	}
	state := r.State
	sha := r.MergeSHA
	if a.Platform == "github" {
		if r.Head.Repo.FullName != a.Project || r.Base.Repo.FullName != a.Project {
			return reviewArgs{}, errors.New("PR 来自其他仓库")
		}
		r.Source = r.Head.Ref
		r.Target = r.Base.Ref
		r.SHA = r.Head.SHA
		if r.Merged {
			state = "merged"
		}
	} else {
		if r.SourceID == 0 || r.SourceID != r.TargetID {
			return reviewArgs{}, errors.New("MR 项目不一致")
		}
		if state == "opened" {
			state = "open"
		}
		if sha == "" {
			sha = r.SquashSHA
		}
	}
	if state == "open" && r.Draft {
		state = "draft"
	}
	if state != "merged" {
		sha = ""
	} else if sha == "" && a.Platform == "gitlab" {
		sha = r.SHA
	}
	if r.Source != tr.Delivery.Source || !reviewTargetOK(tr, r.Target) || r.SHA != tr.Pushed || !objectID(r.SHA) {
		return reviewArgs{}, errors.New("实际评审分支、目标或源提交已变化")
	}
	var pipeline *pipelineRecord
	if p := r.HeadPipeline; a.Platform == "gitlab" && p != nil && p.ID > 0 && p.SHA == r.SHA && p.Status != "" && safeText(p.Status) == nil {
		pipeline = &pipelineRecord{ID: strconv.FormatInt(p.ID, 10), Head: p.SHA, Status: p.Status}
		if u, err := url.Parse(p.Web); err == nil && strings.EqualFold(u.Host, a.Host) && publicLink(p.Web) {
			pipeline.URL = p.Web
		}
	}
	return reviewArgs{Pipeline: pipeline, ID: a.ID, Repo: a.Repo, Platform: a.Platform, Source: r.Source, Target: r.Target, URL: link, Head: r.SHA, State: state, Merged: sha, Evidence: "API GET " + link}, nil
}
func (f forge) reviewRead(path string, num int, tr *taskRepo) (reviewArgs, apiRecord, error) {
	var r apiRecord
	if e := f.api.call("GET", path+"/"+strconv.Itoa(num), nil, &r); e != nil {
		return reviewArgs{}, r, e
	}
	if actual, _ := r.link(); actual != num {
		return reviewArgs{}, r, errors.New("评审回执编号与查询不符")
	}
	v, e := f.normalize(r, tr)
	return v, r, e
}
func (f forge) findOpen(path string, tr *taskRepo) (int, error) {
	q := url.Values{"per_page": []string{"100"}}
	if f.request.Platform == "github" {
		owner, _, _ := strings.Cut(f.request.Project, "/")
		q.Set("state", "open")
		q.Set("head", owner+":"+tr.Delivery.Source)
	} else {
		q.Set("state", "opened")
		q.Set("source_branch", tr.Delivery.Source)
	}
	var open []apiRecord
	if e := f.api.call("GET", path+"?"+q.Encode(), nil, &open); e != nil {
		return 0, e
	}
	if len(open) > 1 {
		var matches []apiRecord
		for _, candidate := range open {
			if v, e := f.normalize(candidate, tr); e == nil && (f.request.ReviewTarget == "" || v.Target == f.request.ReviewTarget) {
				matches = append(matches, candidate)
			}
		}
		if len(matches) != 1 || len(open) >= 100 {
			return 0, errors.New("源分支对应多个请求，请核对后明确指定编号")
		}
		open = matches
	}
	if len(open) == 0 {
		return 0, nil
	}
	if _, e := f.normalize(open[0], tr); e != nil {
		return 0, e
	}
	num, _ := open[0].link()
	return num, nil
}
func forgeReview(w *workspace, a forgeArgs) (any, error) {
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	g, offline, e := w.reviewRepo(t, a.Repo)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[a.Repo]
	d := tr.Delivery
	if tr.Pushed == "" {
		return nil, errors.New("缺少已核实的推送记录")
	}
	if a.Action != "read" {
		if offline {
			return nil, errors.New("已回收任务只能核实评审回执")
		}
		if e = w.checkBinding(t, a.Repo, g); e != nil {
			return nil, e
		}
		if head, e := g.rev("HEAD"); e != nil || head != tr.Pushed {
			return nil, errors.New("当前分支仍有未推送提交")
		}
	}
	f, e := w.forge(a, g, d, true)
	if e != nil {
		return nil, e
	}
	return f.review(w, t)
}
func (f forge) review(w *workspace, t task) (any, error) {
	a := f.request
	tr := t.Repos[a.Repo]
	d := tr.Delivery
	path := f.root + "/pulls"
	gitlab := a.Platform == "gitlab"
	if gitlab {
		path = f.root + "/merge_requests"
	}
	if !slices.Contains([]string{"create", "update", "merge", "read"}, a.Action) {
		return nil, errors.New("未知评审动作")
	}
	num := a.Number
	if num == 0 && tr.Review != "" && (a.Action == "read" || tr.ReviewState != "merged" && tr.ReviewState != "closed") {
		parts := strings.Split(strings.TrimSuffix(tr.Review, "/"), "/")
		num, _ = strconv.Atoi(parts[len(parts)-1])
		if num < 1 || !f.urlMatches(tr.Review, "review", num) {
			return nil, errors.New("请核实已登记链接")
		}
	}
	if num == 0 {
		var e error
		num, e = f.findOpen(path, tr)
		if e != nil {
			return nil, e
		}
	}
	var current apiRecord
	var observed reviewArgs
	var e error
	if num != 0 {
		observed, current, e = f.reviewRead(path, num, tr)
		if e != nil {
			return nil, e
		}
		if a.Action == "read" || a.Action == "create" {
			if a.Action == "create" && !slices.Contains([]string{"open", "draft"}, observed.State) {
				return nil, errors.New("原请求已关闭，请核实交付状态")
			}
			return f.saveReview(w, observed)
		}
		if observed.State != "open" && !(observed.State == "draft" && a.Action == "update") {
			return nil, errors.New("当前评审状态不支持该操作")
		}
	} else if a.Action != "create" {
		return nil, errors.New("未找到匹配的开放请求，请核对编号")
	}
	if a.ReviewTarget != "" {
		if !reviewTargetOK(tr, a.ReviewTarget) || (a.Action != "create" && a.Action != "update") {
			return nil, errors.New("仅可指定来源分支或最终交付目标")
		}
		d.Target = a.ReviewTarget
	} else if num != 0 && observed.Target != "" {
		d.Target = observed.Target
	}
	if a.Action == "merge" && (d.Target != tr.Delivery.Target || a.Draft) {
		return nil, errors.New("不能把派生任务合入父分支，请先调整评审目标")
	}
	if d.Target != tr.Delivery.Target && !a.Draft {
		return nil, errors.New("指向父分支的请求只能作为草稿")
	}
	if a.Draft && num != 0 && observed.State != "draft" {
		return nil, errors.New("请先在平台确认现有请求处于草稿状态")
	}
	if !a.Draft && (tr.Origin != nil || len(t.Depends) > 0) {
		g, err := w.checkout(t, a.Repo, false)
		if err != nil {
			return nil, err
		}
		if err = w.checkDelivery(t, a.Repo, g); err != nil {
			return nil, err
		}
	}
	if a.Verification == "" {
		return nil, errors.New("请先核对测试、交付差异、依赖和审批状态并提供验证依据")
	}
	method := "POST"
	endpoint := path
	body := Object{}
	if a.Action == "merge" {
		if a.Number < 1 {
			return nil, errors.New("合并前需明确指定评审编号")
		}
		method = "PUT"
		endpoint += "/" + strconv.Itoa(num) + "/merge"
		body["sha"] = tr.Pushed
		if gitlab {
			body["should_remove_source_branch"] = false
		}
	} else {
		if a.Title == "" || a.Body == "" {
			return nil, errors.New("请给出核对过的标题和正文")
		}
		body["title"] = a.Title
		if a.Draft && gitlab && !strings.HasPrefix(strings.ToLower(a.Title), "draft:") {
			body["title"] = "Draft: " + a.Title
		}
		if a.Draft && !gitlab && num == 0 {
			body["draft"] = true
		}
		if gitlab {
			body["description"] = a.Body
		} else {
			body["body"] = a.Body
		}
		if a.Action == "update" {
			if a.ReviewTarget != "" {
				if gitlab {
					body["target_branch"] = d.Target
				} else {
					body["base"] = d.Target
				}
			}
			method = "PATCH"
			if gitlab {
				method = "PUT"
			}
			endpoint += "/" + strconv.Itoa(num)
		} else if gitlab {
			body["source_branch"] = d.Source
			body["target_branch"] = d.Target
			body["remove_source_branch"] = false
		} else {
			body["head"] = d.Source
			body["base"] = d.Target
		}
	}
	actualBase := current.Base.SHA
	if num == 0 || gitlab || observed.Target != d.Target {
		var branch struct {
			Commit struct {
				SHA string
				ID  string
			}
		}
		prefix := f.root + "/branches/"
		if gitlab {
			prefix = f.root + "/repository/branches/"
		}
		if e = f.api.call("GET", prefix+url.PathEscape(d.Target), nil, &branch); e != nil {
			return nil, e
		}
		actualBase = branch.Commit.SHA
		if gitlab {
			actualBase = branch.Commit.ID
		}
		if num == 0 {
			// An incomplete source response cannot inherit the target SHA.
			branch.Commit.SHA, branch.Commit.ID = "", ""
			if e = f.api.call("GET", prefix+url.PathEscape(d.Source), nil, &branch); e != nil {
				return nil, e
			}
			head := branch.Commit.SHA
			if gitlab {
				head = branch.Commit.ID
			}
			if head != tr.Pushed {
				return nil, errors.New("平台实际源提交已变化")
			}
		}
	}
	if !objectID(actualBase) {
		return nil, errors.New("未核实当前目标版本")
	}
	if o := tr.Origin; o != nil && d.Target != tr.Delivery.Target {
		if actualBase != o.Tip {
			return nil, errors.New("来源远端版本已变，请先核实增量")
		}
		if o.Main != "" {
			g, err := w.checkout(t, a.Repo, false)
			if err != nil {
				return nil, err
			}
			included, err := g.ancestor(o.Main, actualBase)
			if err != nil || !included || o.Applied != "" {
				return nil, errors.New("已单独同步主干，请先核实本地增量或向正式目标发起完整草稿")
			}
		}
	}
	if tr.Origin != nil && !a.Draft {
		g, err := w.checkout(t, a.Repo, false)
		if err != nil {
			return nil, err
		}
		if base, err := w.formalBase(a.Repo, tr, g); err != nil || base != actualBase {
			return nil, errors.New("正式目标版本变化，请重新获取并核对实际差异")
		}
	}
	scope := Object{"delivery": d, "draft": a.Draft, "task_revision": t.Rev, "head": tr.Pushed, "target_sha": actualBase, "updated": current.Updated, "number": num, "title": a.Title, "body_sha256": digest([]byte(a.Body))}
	plan, _, e := f.authorize(w, "review", scope)
	if e != nil || !a.Confirm {
		return plan, e
	}
	var resp apiRecord
	if e = f.api.call(method, endpoint, body, &resp); e != nil {
		return plan, e
	}
	if num == 0 {
		num, _ = resp.link()
	}
	if num < 1 {
		return plan, errors.New("未返回评审编号，先查询结果")
	}
	observed, _, e = f.reviewRead(path, num, tr)
	if e != nil {
		return plan, e
	}
	if observed.Target != d.Target || a.Draft && observed.State != "draft" {
		return observed, errors.New("评审目标或草稿状态未生效，请核对平台结果")
	}
	if a.Action == "merge" && observed.State != "merged" {
		return observed, errors.New("平台尚未确认合入，请复查状态")
	}
	return f.saveReview(w, observed)
}
func (f forge) saveReview(w *workspace, r reviewArgs) (any, error) {
	r.Select = f.request.Number > 0
	if _, e := recordReview(w, r); e != nil {
		return r, e
	}
	return r, f.receipt(w, "review", r.URL)
}
