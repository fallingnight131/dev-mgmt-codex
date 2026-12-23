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
	ID               string       `json:"id"`
	Repo             string       `json:"repo"`
	Identity         string       `json:"identity"`
	Language         string       `json:"language,omitempty"`
	Files            []string     `json:"files"`
	Staged           bool         `json:"staged"`
	Executor         string       `json:"executor,omitempty"`
	NativeAuthorized bool         `json:"native_authorized,omitempty"`
	Title            string       `json:"title"`
	Body             string       `json:"body"`
	Verification     string       `json:"verification"`
	Review           commitReview `json:"review"`
	Plan             string       `json:"plan"`
	Confirm          bool         `json:"confirm"`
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
	if e = w.nativeIdle(id, repo); e != nil {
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
func (g git) intendedFiles(head string, scan *commitScan) ([]string, string, error) {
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
		if e = scan.inspect(g, name, blob); e != nil {
			return nil, "", e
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
	if in.Executor == "" {
		in.Executor = "plugin"
	}
	if !slices.Contains([]string{"plugin", "native"}, in.Executor) || (in.Executor == "native") != in.NativeAuthorized {
		return nil, errors.New("NATIVE_AUTHORIZATION_REQUIRED 默认由插件提交，用户明确授权本次原生 Git 提交后才可同时指定 executor=native 和 native_authorized=true")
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
	slices.Sort(requested)
	scan := newCommitScan(head, in, requested)
	pendingReview := Object{"scope": v.Scope}
	originalIndex, e := g.run("write-tree")
	if e != nil {
		return nil, e
	}
	temp := g
	var list []byte
	if !in.Staged {
		unique := map[string]bool{}
		for _, name := range requested {
			if protected(name) || unique[name] || strings.Contains(name, "\\") {
				return nil, errors.New("检查文件路径、重复项与敏感文件")
			}
			p, e := within(g.dir, name)
			if e != nil {
				return nil, e
			}
			if exists(p) {
				if e = scan.inspectFile(g, name, p); e != nil {
					return nil, e
				}
			}
			unique[name] = true
		}
		if e = scan.check(in.Review.Secrets, false); e != nil {
			pendingReview["findings"] = scan.findings
			return pendingReview, e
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
	files, tree, e := temp.intendedFiles(head, scan)
	if e != nil {
		return nil, e
	}
	if in.Staged && tree != originalIndex {
		return nil, errors.New("REVIEW_CHANGED 暂存区在检查期间变化，请重新核对")
	}
	slices.Sort(files)
	if !slices.Equal(files, requested) {
		return nil, errors.New("提交路径已变化，请重新运行 git precommit")
	}
	if e = scan.check(in.Review.Secrets, true); e != nil {
		pendingReview["findings"] = scan.findings
		return pendingReview, e
	}
	p := commitPlan{
		Request: in, Owner: w.Actor, Branch: branch, Base: head, Index: originalIndex,
		Tree: tree, Identity: *g.who, Language: lang, Files: files, Policy: policy, Findings: scan.findings,
	}
	result := p.report()
	if !in.Confirm {
		return result, nil
	}
	if result["plan"] != in.Plan {
		return result, errors.New("PLAN_CHANGED 请重新审查提交范围和身份")
	}
	if in.Executor == "native" {
		return p.handoff(w, g, result)
	}
	if _, _, e = temp.exec([]byte(p.message()+"\n"), "commit", "--quiet", "-F", "-"); e != nil {
		return result, e
	}
	sha, e := g.rev("HEAD")
	if e != nil {
		return result, e
	}
	return p.record(w, t, g, sha, result)
}

// The same reviewed plan is used for both executors. A native handoff
// stores it before Git runs, so verification can resume after interruption.
type commitPlan struct {
	Request                                    commitArgs
	Owner, Branch, Base, Index, Tree, Language string
	Identity                                   identity
	Files                                      []string
	Policy                                     commitPolicy
	Findings                                   []secretFinding
}

func (p commitPlan) report() Object {
	in := p.Request
	result := Object{
		"task": in.ID, "repo": in.Repo, "branch": p.Branch, "base": p.Base, "index": p.Index, "tree": p.Tree,
		"identity": p.Identity, "language": p.Language, "title": in.Title, "body": in.Body, "files": p.Files, "staged": in.Staged,
		"verification": in.Verification, "review": in.Review, "policy": p.Policy,
		"executor": in.Executor, "owner": p.Owner, "native_authorized": in.NativeAuthorized,
	}
	if len(p.Findings) > 0 {
		result["findings"] = p.Findings
	}
	result["plan"] = fingerprint(result)
	return result
}

func (p commitPlan) message() string {
	return strings.TrimSpace(strings.TrimSpace(p.Request.Title) + "\n\n" + strings.TrimSpace(p.Request.Body))
}

func (p commitPlan) record(w *workspace, t task, g git, sha string, result Object) (any, error) {
	in := p.Request
	result["commit"] = sha
	actual, e := g.run("show", "-s", "--no-show-signature", "--format=%T%x00%P%x00%an%x00%ae%x00%cn%x00%ce", sha)
	expected := strings.Join([]string{p.Tree, p.Base, p.Identity.Name, p.Identity.Email, p.Identity.Name, p.Identity.Email}, "\x00")
	if e != nil || actual != expected || sha == p.Base {
		return result, errors.New("已生成提交，但实际身份、父提交或内容不符，请核查，禁止继续推送")
	}
	if in.Executor == "native" {
		msg, err := g.run("show", "-s", "--no-show-signature", "--format=%B", sha)
		if err != nil || msg != p.message() {
			return result, errors.New("原生 Git 提交说明与计划不符，请核查，禁止继续推送")
		}
	}
	if !in.Staged {
		current, e := g.run("write-tree")
		if e != nil {
			return result, fmt.Errorf("提交后无法核对原暂存区: %w", e)
		}
		if current == p.Index {
			list := []byte(strings.Join(p.Files, "\x00") + "\x00")
			if _, _, e = g.exec(list, "restore", "--staged", "--source="+sha, "--pathspec-from-file=-", "--pathspec-file-nul"); e != nil {
				return result, e
			}
		} else {
			// A previous native receipt attempt may already have aligned
			// these paths. Never overwrite subsequent edits in the index.
			diff, err := g.run(append([]string{"diff", "--cached", "--no-ext-diff", "--name-only", "-z", sha, "--"}, p.Files...)...)
			if in.Executor != "native" || err != nil || diff != "" {
				return result, errors.New("提交后原暂存区已被外部修改，请核对")
			}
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
