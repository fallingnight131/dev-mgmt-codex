package dm

import (
	"errors"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

type pipelineRecord struct {
	ID     string `json:"id"`
	Head   string `json:"head"`
	Status string `json:"status"`
	URL    string `json:"url,omitempty" yaml:"url,omitempty"`
}
type reviewRecord struct {
	TargetHash string `json:"target_binding,omitempty" yaml:"target_binding,omitempty"`
	reviewArgs `yaml:",inline"`
	Key        string `json:"key" yaml:"key"`
	Observed   string `json:"observed,omitempty" yaml:"observed,omitempty"`
	Legacy     bool   `json:"legacy,omitempty" yaml:"legacy,omitempty"`
}
type taskRepoQuery struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
}

func reviewID(platform, link string) (string, forgeArgs, error) {
	a := forgeArgs{Platform: platform}
	u, err := url.Parse(link)
	if err != nil || !publicLink(link) || u.RawPath != "" {
		return "", a, errors.New("评审链接无效")
	}
	a.Host = strings.ToLower(u.Host)
	seg := "/pull/"
	if platform == "gitlab" {
		seg = "/-/merge_requests/"
	}
	project, id, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), "/"), seg)
	a.Number, _ = strconv.Atoi(id)
	a.Project = project
	if project == "" || !hostPattern.MatchString(a.Host) || !(forge{request: a}).urlMatches(link, "review", a.Number) {
		return "", a, errors.New("评审项目或编号无效")
	}
	for _, piece := range strings.Split(project, "/") {
		if !projectPiece.MatchString(piece) {
			return "", a, errors.New("评审项目路径无效")
		}
	}
	return platform + "/" + a.Host + "/" + project + "/" + id, a, nil
}
func (in *reviewArgs) reviewKey(g git, tr *taskRepo) (string, error) {
	key, a, e := reviewID(in.Platform, in.URL)
	if e != nil {
		return "", e
	}
	if p := in.Pipeline; p != nil && (p.Head != in.Head || p.ID == "" || p.Status == "" || (p.URL != "" && !publicLink(p.URL))) {
		return "", errors.New("流水线必须绑定本次源提交、编号和状态")
	}
	if in.SourceProject == "" {
		in.SourceProject = a.Project
	}
	for _, role := range []string{"target", "push"} {
		remote := tr.Delivery.TargetRemote
		args := []string{"remote", "get-url"}
		if role == "push" {
			remote = tr.Delivery.PushRemote
			args = append(args, "--push")
			a.Project = in.SourceProject
		}
		sig, e := g.remoteHash(remote, role == "push")
		if e != nil || sig != tr.Remotes[role] {
			return "", errors.New("评审远端已变化，请先核实绑定")
		}
		raw, e := g.run(append(args, remote)...)
		if e != nil || ((strings.Contains(raw, "://") && !strings.HasPrefix(raw, "file://") || strings.Contains(raw, "@")) && !remoteMatches(raw, a)) {
			return "", errors.New("评审回执与源或目标仓库不符")
		}
	}
	return key, nil
}
func reviewFolder(id, repo string) string { return "tasks/" + id + "/reviews/" + repo + "/" }

// Append once per observed result. The task pointer may lag after a crash.
func (w *workspace) observeReview(in reviewArgs, key string, tr *taskRepo) error {
	dir := reviewFolder(in.ID, in.Repo)
	in.Select = false
	if tr.Review != in.URL {
		if err := w.archivePointer(in.ID, in.Repo, tr); err != nil {
			return err
		}
	}
	file := dir + fingerprint(in) + ".yaml"
	path, e := w.db(file)
	if e != nil {
		return e
	}
	if exists(path) {
		return nil
	}
	return w.save(file, reviewRecord{reviewArgs: in, TargetHash: tr.Remotes["target"], Key: key, Observed: now()})
}

// Preserve a v1 workspace where only the current pointer survived.
func (w *workspace) archivePointer(id, repo string, tr *taskRepo) error {
	old, ok := legacyReview(id, repo, tr)
	if !ok {
		return nil
	}
	list, e := w.reviewEvents(id, repo)
	if e != nil {
		return e
	}
	if containsReceipt(list, old) {
		return nil
	}
	return w.save(reviewFolder(id, repo)+"legacy-"+fingerprint(old)+".yaml", old)
}
func legacyReview(id, repo string, tr *taskRepo) (reviewRecord, bool) {
	if tr.Review == "" {
		return reviewRecord{}, false
	}
	platform := tr.Delivery.Platform
	if platform == "" {
		platform = "github"
		if strings.Contains(tr.Review, "/-/merge_requests/") {
			platform = "gitlab"
		}
	}
	key, _, _ := reviewID(platform, tr.Review)
	return reviewRecord{TargetHash: tr.Remotes["target"], reviewArgs: reviewArgs{ID: id, Repo: repo, Platform: platform, URL: tr.Review, Head: tr.ReviewHead, Target: tr.ReviewTarget, State: tr.ReviewState, Source: tr.Delivery.Source, Merged: tr.Merged}, Key: key, Legacy: true}, true
}
func containsReceipt(list []reviewRecord, p reviewRecord) bool {
	return slices.ContainsFunc(list, func(r reviewRecord) bool {
		return r.URL == p.URL && r.Head == p.Head && r.Target == p.Target && r.State == p.State && r.Merged == p.Merged
	})
}
func (w *workspace) reviewEvents(id, repo string) ([]reviewRecord, error) {
	dir := reviewFolder(id, repo)
	path, e := w.db(strings.TrimSuffix(dir, "/"))
	if e != nil {
		return nil, e
	}
	files, e := os.ReadDir(path)
	if optional(e) != nil {
		return nil, e
	}
	var events []reviewRecord
	for _, file := range files {
		if !strings.HasSuffix(file.Name(), ".yaml") {
			continue
		}
		var r reviewRecord
		if err := w.read(dir+file.Name(), &r); err != nil {
			return nil, err
		}
		if r.ID != id || r.Repo != repo || !publicLink(r.URL) || safeObject(r) != nil {
			return nil, errors.New("请核查历史评审回执")
		}
		if r.TargetHash != "" {
			expected := fingerprint(r.reviewArgs) + ".yaml"
			if r.Legacy {
				expected = "legacy-" + fingerprint(r) + ".yaml"
			}
			key, _, err := reviewID(r.Platform, r.URL)
			if file.Name() != expected || !r.Legacy && (err != nil || key != r.Key) {
				return nil, errors.New("评审回执与原始记录不符")
			}
		}
		if r.Key == "" {
			r.Key, _, _ = reviewID(r.Platform, r.URL)
			r.Legacy = true
		}
		events = append(events, r)
	}
	slices.SortStableFunc(events, func(a, b reviewRecord) int { return strings.Compare(a.Observed, b.Observed) })
	return events, nil
}
func listReviews(w *workspace, in taskRepoQuery) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	tr := t.Repos[in.Repo]
	if tr == nil {
		return nil, errors.New("任务仓库未登记")
	}
	list, e := w.reviewEvents(t.ID, in.Repo)
	if e != nil {
		return nil, e
	}
	current, _ := legacyReview(t.ID, in.Repo, tr)
	if current.URL != "" && !containsReceipt(list, current) {
		list = append([]reviewRecord{current}, list...)
	}
	index := map[string][]reviewRecord{}
	for _, r := range list {
		key := r.Key
		if key == "" {
			key = "legacy/" + fingerprint(r.URL)
		}
		index[key] = append(index[key], r)
	}
	return Object{"current": current.Key, "url": tr.Review, "head": tr.ReviewHead, "pushed": tr.Pushed, "reviews": index}, nil
}
