package dm

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Reusing a versioned filename is safe only if it still has the requested
// contents. In particular, an alternate draft may itself have been edited.
func saveTextVersion(path string, data []byte) error {
	if err := seed(path, data); err != nil {
		return err
	}
	actual, err := sumFile(path)
	if err != nil {
		return err
	}
	if actual != digest(data) {
		return fmt.Errorf("文件已有其他内容，已保留，请核对 %s", filepath.Base(path))
	}
	return nil
}

type researchArgs struct {
	Topic    string `json:"topic"`
	Type     string `json:"type"`
	Content  string `json:"content"`
	Expected string `json:"expected_sha256"`
}

func research(w *workspace, in researchArgs) (any, error) {
	if e := w.require("primary", "research"); e != nil {
		return nil, e
	}
	if !portable(in.Topic) || safeText(in.Topic, in.Content) != nil {
		return nil, errors.New("请检查主题及正文")
	}
	filename := "调研.md"
	switch in.Type {
	case "", "research":
	case "verification":
		filename = "技术验证.md"
	default:
		return nil, errors.New("类型应为 research 或 verification")
	}
	p, e := w.path("docs", "research", in.Topic, filename)
	if e != nil {
		return nil, e
	}
	if exists(p) {
		original, e := sumFile(p)
		if e != nil {
			return nil, e
		}
		if original != in.Expected {
			return Object{"path": w.rel(p), "sha256": original}, errors.New("DOC_CHANGED 请先读取并合并现有调研文档")
		}
		if e = inspectContent(p); e != nil {
			return nil, e
		}
		old, e := os.ReadFile(p)
		if e != nil {
			return nil, e
		}
		if digest(old) != original {
			return nil, errors.New("DOC_CHANGED 原文已变化，请重新读取")
		}
		backup, e := w.db("history/research/" + original + ".md")
		if e != nil {
			return nil, e
		}
		if e = saveTextVersion(backup, old); e != nil {
			return nil, e
		}
	} else if in.Expected != "" {
		return nil, errors.New("原文件已不存在")
	}
	if in.Content == "" {
		if exists(p) {
			return nil, errors.New("不允许以空内容覆盖文档")
		}
		in.Content = "# " + in.Topic + "\n\n"
		for _, section := range []string{"背景与目标", "已确认需求", "项目现状与约束", "方案对比", "决定与依据", "可行性验证", "风险与待讨论问题", "参考资料"} {
			in.Content += "## " + section + "\n\n"
		}
	}
	assets, e := w.path("docs", "research", in.Topic, "assets")
	if e != nil {
		return nil, e
	}
	if st, err := os.Stat(assets); err == nil && !st.IsDir() {
		return nil, errors.New("调研附件路径已被文件占用")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Writing the backup can take time. Recheck the original before replacing it.
	if in.Expected != "" {
		if current, err := sumFile(p); err != nil || current != in.Expected {
			return nil, errors.New("DOC_CHANGED 原文已变化，请重新读取")
		}
	} else if exists(p) {
		return nil, errors.New("DOC_CHANGED 已有新文档，请重新读取")
	}
	return Object{"path": w.rel(p), "sha256": digest([]byte(in.Content))}, atomic(p, []byte(in.Content))
}

type progressArgs struct {
	ID         string `json:"id"`
	Revision   int    `json:"revision"`
	State      string `json:"state"`
	Summary    string `json:"summary"`
	Next       string `json:"next"`
	Blocked    string `json:"blocked"`
	Tests      string `json:"tests"`
	Acceptance string `json:"acceptance"`
}

func progress(w *workspace, in progressArgs) (any, error) {
	t, e := w.task(in.ID)
	if e != nil {
		return nil, e
	}
	if e = w.taskRole(t, "primary"); e != nil {
		return nil, e
	}
	if e = stale(in.Revision, t.Rev); e != nil {
		return nil, e
	}
	if e = safeObject(in); e != nil {
		return nil, e
	}
	if in.Summary == "" || slices.Contains([]string{"creating", "closed", "closing", "pending"}, t.State) {
		return nil, errors.New("请检查摘要或任务状态")
	}
	if t.Summary == in.Summary && (in.State == "" || t.State == in.State) {
		previous, e := w.latestProgress(t)
		if e != nil {
			return nil, e
		}
		if previous != nil {
			previous.Revision = in.Revision
			if *previous == in {
				return t, nil
			}
		}
	}
	if in.State != "" {
		if in.State == "paused" {
			for repo := range t.Repos {
				if err := w.nativeIdle(t.ID, repo); err != nil {
					return nil, err
				}
			}
		} else {
			for _, r := range t.Repos {
				if r.Parked != "" {
					return nil, errors.New("请先恢复已释放的任务工作树")
				}
			}
		}
		if !slices.Contains([]string{"developing", "paused", "blocked", "ready", "delivered"}, in.State) {
			return nil, errors.New("任务状态无效")
		}
		t.State = in.State
	}
	t.Summary = in.Summary
	file := fmt.Sprintf("tasks/%s/progress/%06d-%s.yaml", t.ID, t.Rev+1, w.Actor)
	if e = w.save(file, Object{"progress": in, "session": w.Actor, "at": now()}); e != nil {
		return nil, e
	}
	return t, t.save(w)
}

type ticket struct {
	Platform string `json:"platform"`
	Project  string `json:"project"`
	Number   string `json:"number"`
	URL      string `json:"url"`
	Status   string `json:"status"`
}
type issue struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Revision    int      `json:"revision"`
	Status      string   `json:"status"`
	Severity    string   `json:"severity"`
	Impact      string   `json:"impact"`
	Environment string   `json:"environment"`
	Found       string   `json:"found_version" yaml:"found_version"`
	Steps       string   `json:"steps"`
	Actual      string   `json:"actual"`
	Expected    string   `json:"expected"`
	Evidence    string   `json:"evidence"`
	Cause       string   `json:"verified_cause" yaml:"verified_cause"`
	Hypothesis  string   `json:"hypothesis"`
	Acceptance  string   `json:"acceptance"`
	Tasks       []string `json:"tasks"`
	Artifacts   []string `json:"artifacts"`
	Ticket      *ticket  `json:"ticket,omitempty" yaml:"ticket,omitempty"`
}

func (w *workspace) issue(id string) (issue, error) {
	var i issue
	if e := valid(id); e != nil {
		return i, e
	}
	if e := w.read("issues/"+id+"/issue.yaml", &i); e != nil {
		return i, e
	}
	if i.ID != id {
		return i, errors.New("问题 ID 与路径不符")
	}
	return i, nil
}
func (i *issue) save(w *workspace) error {
	i.Revision++
	name := "issues/" + i.ID + "/"
	if e := w.save(fmt.Sprintf("%shistory/%06d.yaml", name, i.Revision), i); e != nil {
		return e
	}
	return w.save(name+"issue.yaml", i)
}
func publicLink(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") && u.User == nil && u.RawQuery == "" && u.Fragment == "" && safeText(raw) == nil
}
func (w *workspace) issues() ([]issue, error) {
	p, e := w.db("issues")
	if e != nil {
		return nil, e
	}
	dirs, e := os.ReadDir(p)
	if e != nil {
		return nil, e
	}
	var all []issue
	for _, dir := range dirs {
		if !dir.IsDir() || !exists(filepath.Join(p, dir.Name(), "issue.yaml")) {
			continue
		}
		i, e := w.issue(dir.Name())
		if e != nil {
			return nil, e
		}
		all = append(all, i)
	}
	return all, nil
}
func putIssue(w *workspace, i issue) (any, error) {
	return w.storeIssue(i, "")
}

// New assignments go through issue link or a confirmed task creation.
// Updating the issue itself retains all previously approved associations.
func (w *workspace) storeIssue(i issue, selected string) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if e := valid(i.ID); e != nil {
		return nil, e
	}
	if strings.TrimSpace(i.Title) == "" || (strings.TrimSpace(i.Actual) == "" && strings.TrimSpace(i.Expected) == "") || safeObject(i) != nil {
		return nil, errors.New("请填写脱敏标题和实际现象或需求目标")
	}
	if i.Status == "" {
		i.Status = "open"
	}
	all, e := w.issues()
	if e != nil {
		return nil, e
	}
	rev := 0
	var previous []string
	for _, item := range all {
		if item.ID == i.ID {
			rev = item.Revision
			previous = item.Tasks
			if i.Ticket == nil {
				i.Ticket = item.Ticket
			} else if item.Ticket != nil && !sameTicket(item.Ticket, i.Ticket) {
				return nil, errors.New("工单来源与已有记录不符，请核实平台、项目及编号")
			}
			for _, id := range item.Tasks {
				if !slices.Contains(i.Tasks, id) {
					i.Tasks = append(i.Tasks, id)
				}
			}
			continue
		}
		if sameTicket(item.Ticket, i.Ticket) {
			return nil, fmt.Errorf("此工单已关联 %s", item.ID)
		}
	}
	if e = stale(i.Revision, rev); e != nil {
		return nil, e
	}
	if x := i.Ticket; x != nil && (x.Project == "" || x.Platform == "" || !publicLink(x.URL) || x.Number == "") {
		return nil, errors.New("请提供实测工单信息及无凭据的链接")
	}
	for _, id := range i.Artifacts {
		if _, e = w.asset(id); e != nil {
			return nil, e
		}
	}
	var pending []task
	for pos, id := range i.Tasks {
		if slices.Contains(i.Tasks[:pos], id) {
			return nil, errors.New("任务列表中有重复 ID")
		}
		if id != selected && !slices.Contains(previous, id) {
			return nil, errors.New("REQUIRES_CONFIRMATION 新增任务归属请先经用户确认，再用 issue link")
		}
		t, e := w.task(id)
		if e != nil {
			return nil, e
		}
		// An interrupted write can leave only the issue-side link. A new
		// assignment must not alter any other task, especially a closed one.
		if (selected == "" || selected == id) && canRoute(t) && !slices.Contains(t.Issues, i.ID) {
			pending = append(pending, t)
		}
	}
	if e = i.save(w); e != nil {
		return nil, e
	}
	for _, t := range pending {
		t.Issues = append(t.Issues, i.ID)
		if e = t.save(w); e != nil {
			return i, e
		}
	}
	return i, nil
}
func listIssues(w *workspace, _ empty) (any, error) {
	all, e := w.issues()
	return Object{"issues": all}, e
}
func showIssue(w *workspace, a byID) (any, error) { return w.issue(a.ID) }

type draftArgs struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Content string `json:"content"`
}

func issueDraft(w *workspace, in draftArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	i, e := w.issue(in.ID)
	if e != nil {
		return nil, e
	}
	if in.Type == "" {
		in.Type = "issue"
	}
	if !slices.Contains([]string{"issue", "workitem"}, in.Type) {
		return nil, errors.New("草稿类型支持 issue、workitem")
	}
	if in.Content == "" {
		var d strings.Builder
		fmt.Fprintf(&d, "# %s\n", i.Title)
		for _, section := range [][2]string{{"影响范围", i.Impact}, {"严重程度", i.Severity}, {"环境", i.Environment}, {"发现版本", i.Found}, {"前置条件与复现步骤", i.Steps}, {"实际结果", i.Actual}, {"预期结果", i.Expected}, {"脱敏证据", i.Evidence}, {"已验证原因", i.Cause}, {"待验证推测", i.Hypothesis}, {"修复验收标准", i.Acceptance}} {
			value := section[1]
			if value == "" {
				value = "待补充"
			}
			fmt.Fprintf(&d, "\n## %s\n\n%s\n", section[0], value)
		}
		in.Content = d.String()
	}
	if e = safeText(in.Content); e != nil {
		return nil, e
	}
	p, e := w.db("issues", i.ID, "draft.md")
	if e != nil {
		return nil, e
	}
	original := p
	if exists(p) {
		sha, e := sumFile(p)
		if e != nil {
			return nil, e
		}
		if sha != digest([]byte(in.Content)) {
			p, e = w.db("issues", i.ID, "draft-"+digest([]byte(in.Content))[:12]+".md")
			if e != nil {
				return nil, e
			}
		}
	}
	return Object{"path": w.rel(p), "preserved": original != p, "type": in.Type, "published": false}, saveTextVersion(p, []byte(in.Content))
}
func (w *workspace) linkIssues(t task) error {
	for _, id := range t.Issues {
		i, e := w.issue(id)
		if e != nil {
			return e
		}
		if !slices.Contains(i.Tasks, t.ID) {
			i.Tasks = append(i.Tasks, t.ID)
			if e = i.save(w); e != nil {
				return e
			}
		}
	}
	return nil
}
