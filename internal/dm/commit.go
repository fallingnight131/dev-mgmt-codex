package dm

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

type commitArgs struct {
	ID           string       `json:"id"`
	Repo         string       `json:"repo"`
	Identity     string       `json:"identity"`
	Language     string       `json:"language,omitempty"`
	Files        []string     `json:"files"`
	Staged       bool         `json:"staged"`
	Title        string       `json:"title"`
	Body         string       `json:"body"`
	Verification string       `json:"verification"`
	Review       commitReview `json:"review"`
	Plan         string       `json:"plan"`
	Confirm      bool         `json:"confirm"`
}

var conventional = regexp.MustCompile(`^[a-z][a-z0-9-]*\([a-zA-Z0-9_./-]*[a-zA-Z][a-zA-Z0-9_./-]*\)!?: \S[^\r\n]*$`)
var chinese = regexp.MustCompile(`\p{Han}`)

func (w *workspace) writer(id, repo, once string) (task, git, error) {
	t, e := w.task(id)
	if e != nil {
		return t, git{}, e
	}
	g, e := w.checkout(t, repo, true)
	if e != nil {
		return t, g, e
	}
	if e = g.idle(); e != nil {
		return t, g, e
	}
	who, e := w.person(repo, once)
	if e != nil {
		return t, g, e
	}
	if e = who.verify(g); e != nil {
		return t, g, e
	}
	var r recovery
	if e = optional(w.read(recoveryName(id, repo), &r)); e != nil {
		return t, g, e
	}
	if r.Phase != "" && r.Phase != "verified" {
		return t, g, errors.New("先核对并恢复保护记录")
	}
	return t, g.as(who), nil
}
func (g git) intendedFiles(head string) ([]string, string, error) {
	changed, e := g.run("diff", "--cached", "--name-only", "-z", "--no-renames", "--no-ext-diff")
	if e != nil {
		return nil, "", e
	}
	names := paths(changed)
	if len(names) == 0 {
		return nil, "", errors.New("没有可提交改动")
	}
	for _, name := range names {
		if protected(name) {
			return nil, "", fmt.Errorf("请排除本机或敏感文件 %s", name)
		}
		if _, e := within(g.dir, name); e != nil {
			return nil, "", e
		}
		info, e := g.run("ls-files", "--stage", "-z", "--", name)
		if e != nil {
			return nil, "", e
		}
		if info == "" {
			continue
		}
		if !strings.HasPrefix(info, "100644 ") && !strings.HasPrefix(info, "100755 ") {
			return nil, "", errors.New("特殊 Git 文件需要单独检查")
		}
		blob, _, e := g.exec(nil, "cat-file", "blob", ":"+name)
		if e != nil {
			return nil, "", e
		}
		if secret.Match(blob) {
			return nil, "", fmt.Errorf("暂存内容含疑似秘密 %s，请脱敏核对来源与基线，保留有效断言，不得改写夹具规避检查", name)
		}
	}
	current, e := g.rev("HEAD")
	if e != nil || current != head {
		return nil, "", errors.New("分支已变化")
	}
	tree, e := g.run("write-tree")
	return names, tree, e
}
func gitCommit(w *workspace, in commitArgs) (any, error) {
	t, g, e := w.writer(in.ID, in.Repo, in.Identity)
	if e != nil {
		return nil, e
	}
	if in.Staged == (len(in.Files) > 0) {
		return nil, errors.New("请在 staged=true 与明确 files 之间选择一项")
	}
	r, _, e := w.repo(in.Repo)
	if e != nil {
		return nil, e
	}
	lang, body, format := w.Config.Commit.Language, w.Config.Commit.Body, w.Config.Commit.Format
	if v, ok := r.Overrides["commit"]["language"].(string); ok {
		lang = v
	}
	if in.Language != "" {
		lang = in.Language
	}
	if v, ok := r.Overrides["commit"]["require_body"].(bool); ok {
		body = v
	}
	if v, ok := r.Overrides["commit"]["format"].(string); ok {
		format = v
	}
	if strings.TrimSpace(in.Title) == "" || strings.ContainsAny(in.Title, "\r\n") || format == "conventional" && !conventional.MatchString(in.Title) || body && strings.TrimSpace(in.Body) == "" {
		return nil, errors.New("请核对提交格式、标题与正文")
	}
	if strings.HasPrefix(strings.ToLower(lang), "zh") && (!chinese.MatchString(in.Title) || strings.TrimSpace(in.Body) != "" && !chinese.MatchString(in.Body)) {
		return nil, errors.New("当前提交语言为中文")
	}
	policy, e := w.commitChecks(r)
	if e != nil {
		return nil, e
	}
	if in.Review.Scope == "" {
		return nil, errors.New("PRECOMMIT_REQUIRED 请先运行 git precommit，检查无用改动、逐项审查测试并按意图规划提交，传入 review")
	}
	if safeObject(in) != nil || policy.Verify && !reviewDetail(in.Verification) {
		return nil, errors.New("请提供脱敏的提交信息与具体验证项目、结果或未验证原因")
	}
	head, e := g.rev("HEAD")
	if e != nil {
		return nil, e
	}
	// Require the semantic review before preparing an index or inspecting
	// candidate blobs. A secret warning must not replace the test review.
	branch := t.Repos[in.Repo].Branch
	v, e := g.commitInventory(precommitArgs{in.ID, in.Repo}, head, branch, policy)
	if e != nil {
		return nil, e
	}
	requested := slices.Clone(in.Files)
	if in.Staged {
		for name, f := range v.Changes {
			if f.Index != "" {
				requested = append(requested, name)
			}
		}
	}
	if e = v.validate(in.Review, requested, in.Staged); e != nil {
		return nil, e
	}
	originalIndex, e := g.run("write-tree")
	if e != nil {
		return nil, e
	}
	temp := g
	var list []byte
	if !in.Staged {
		unique := map[string]bool{}
		for _, name := range in.Files {
			if protected(name) || unique[name] || strings.Contains(name, "\\") {
				return nil, errors.New("检查文件路径、重复项与敏感文件")
			}
			p, e := within(g.dir, name)
			if e != nil {
				return nil, e
			}
			if exists(p) {
				if e = inspectContent(p); e != nil {
					return nil, e
				}
			}
			unique[name] = true
		}
		idx, e := w.db("cache", token()+".index")
		if e != nil {
			return nil, e
		}
		defer os.Remove(idx)
		temp = g.withIndex(idx)
		if head != "" {
			if _, e = temp.run("read-tree", head); e != nil {
				return nil, e
			}
		}
		list = []byte(strings.Join(in.Files, "\x00") + "\x00")
		if _, _, e = temp.exec(list, "add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"); e != nil {
			return nil, e
		}
		// A selected file with a partially staged change is ambiguous. Do
		// not discard the staged-only content when committing whole files.
		for _, name := range in.Files {
			staged, e := g.run("ls-files", "--stage", "-z", "--", name)
			if e != nil {
				return nil, e
			}
			target, e := temp.run("ls-files", "--stage", "-z", "--", name)
			if e != nil {
				return nil, e
			}
			if staged != target {
				diff, e := g.run("diff", "--cached", "--no-renames", "--name-only", "-z", "--", name)
				if e != nil {
					return nil, e
				}
				if diff != "" {
					return nil, fmt.Errorf("%s 存在部分暂存，请先采用 staged 范围或单独核对", name)
				}
			}
		}
	}
	files, tree, e := temp.intendedFiles(head)
	if e != nil {
		return nil, e
	}
	slices.Sort(requested)
	slices.Sort(files)
	if !slices.Equal(files, requested) {
		return nil, errors.New("提交路径已变化，请重新运行 git precommit")
	}
	result := Object{
		"task": t.ID, "repo": in.Repo, "branch": branch, "base": head, "index": originalIndex, "tree": tree,
		"identity": g.who, "language": lang, "title": in.Title, "body": in.Body, "files": files, "staged": in.Staged,
		"verification": in.Verification, "review": in.Review, "policy": policy,
	}
	plan := fingerprint(result)
	result["plan"] = plan
	if !in.Confirm {
		return result, nil
	}
	if plan != in.Plan {
		return result, errors.New("PLAN_CHANGED 请重新审查提交范围和身份")
	}
	msg := strings.TrimSpace(in.Title) + "\n\n" + strings.TrimSpace(in.Body) + "\n"
	if _, _, e = temp.exec([]byte(msg), "commit", "--quiet", "-F", "-"); e != nil {
		return result, e
	}
	sha, e := g.rev("HEAD")
	if e != nil {
		return result, e
	}
	result["commit"] = sha
	actual, e := g.run("show", "-s", "--format=%T%x00%P%x00%an%x00%ae%x00%cn%x00%ce", sha)
	expected := strings.Join([]string{tree, head, g.who.Name, g.who.Email, g.who.Name, g.who.Email}, "\x00")
	if e != nil || actual != expected || sha == head {
		return result, errors.New("已生成提交，但实际身份、父提交或内容不符，请核查，禁止继续推送")
	}
	if !in.Staged {
		current, e := g.run("write-tree")
		if e != nil || current != originalIndex {
			return result, errors.New("提交后原暂存区已被外部修改，请核对")
		}
		if _, _, e = g.exec(list, "restore", "--staged", "--source="+sha, "--pathspec-from-file=-", "--pathspec-file-nul"); e != nil {
			return result, e
		}
	}
	if e = w.save("tasks/"+t.ID+"/commits/"+in.Repo+"/"+sha+".yaml", result); e != nil {
		return result, e
	}
	if snap, e := w.snapshotTask(t); e == nil {
		result["snapshot"] = snap
	} else {
		result["snapshot_error"] = scrub([]byte(e.Error()))
	}
	return result, nil
}
