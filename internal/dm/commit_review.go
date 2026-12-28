package dm

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
)

const commitHint = "仅明确要求提交时，按范围审查无用实现、临时脚本、重复测试和弱断言，清理并验证，按意图拆分。可用 git precommit 盘点，按授权选原生 Git 或插件，核验身份、暂存和敏感增量。旧交接用 git commit-record 核实，不自动推送。"

// A hint can route a request but cannot authorize a commit. The hook does
// not run Git, retain the prompt, stage files or change any working copy.
var commitRequestWords = regexp.MustCompile(`(?i)提交|\bcommit\b`)
var otherCommitUses = regexp.MustCompile(
	`(?i)(未|已经?|不(要|用|需要|必|允许|能)?|别|禁止|避免|暂缓|取消|怎么|如何|是否|为什么|查[看询]|上次|历史|最近的?|模拟)(再|直接|帮我)?(创建|执行)?[ ]*(git[ ]*)?(提交|\bcommit\b)` +
		`|提交(表单|申请|订单|工单|报告|反馈|请求|审批|材料|记录|日志|历史|信息|消息|标题|格式|规范|说明|命令|指令|状态|数[据量]|代码前|前|后的改动|过)` +
		`|\b(do not|don't|never|no|last|previous|how to|explain|show|undo|revert) (git )?commit\b|\bcommit (message|history|log|hash|format|id|hook|policy)\b` +
		`|“[^”\n]*”|「[^」\n]*」|"[^"\n]*"`)

func mentionsCommitRequest(prompt string) bool {
	if !commitRequestWords.MatchString(prompt) {
		return false
	}
	return commitRequestWords.MatchString(otherCommitUses.ReplaceAllString(prompt, ""))
}

type commitPolicy struct {
	Cleanup bool   `yaml:"cleanup_before_commit" json:"cleanup_before_commit"`
	Verify  bool   `yaml:"verify_before_commit" json:"verify_before_commit"`
	Split   string `yaml:"split_strategy" json:"split_strategy"`
}

func (w *workspace) commitChecks(r repository) (commitPolicy, error) {
	p := w.Config.Commit.commitPolicy
	for k, v := range r.Overrides["commit"] {
		switch k {
		case "cleanup_before_commit", "verify_before_commit", "split_strategy":
			value, e := settingValue("commit."+k, fmt.Sprint(v))
			if e != nil {
				return p, e
			}
			switch k {
			case "cleanup_before_commit":
				p.Cleanup = value.(bool)
			case "verify_before_commit":
				p.Verify = value.(bool)
			case "split_strategy":
				p.Split = value.(string)
			}
		}
	}
	_, err := settingValue("commit.split_strategy", p.Split)
	return p, err
}

type precommitArgs struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
}

type commitChange struct {
	Index      string   `json:"index,omitempty"`
	Worktree   string   `json:"worktree,omitempty"`
	Protected  bool     `json:"protected,omitempty"`
	Tests      bool     `json:"tests,omitempty"`
	IndexTests bool     `json:"index_tests,omitempty"`
	Hints      []string `json:"hints,omitempty"`
}

type commitInventory struct {
	Scope   string                   `json:"scope"`
	Head    string                   `json:"head"`
	Branch  string                   `json:"branch"`
	Policy  commitPolicy             `json:"policy"`
	Changes map[string]*commitChange `json:"changes"`
}

// File names and changed-line patterns are leads for semantic review, never
// authorization to delete a test, change production code or skip a secret check.
var testPath = regexp.MustCompile(`(?i)(^|/)(__tests__|tests?|specs?|testdata|fixtures?|e2e|__mocks__|integrationtests?)/|(^|/)(test[_.-]|[^/]*[._-](test|tests|spec|e2e)[._-])|[a-z](test|tests|spec)\.(java|kt|cs|swift|php|scala)$`)

var temporaryPath = regexp.MustCompile(`(?i)(^|/)(tmp|temp|scratch|debug|one[-_]?off)([./_-]|$)|[.](tmp|bak|orig|rej|swp)$|~$`)

var reviewSignals = []struct {
	name    string
	pattern *regexp.Regexp
}{
	{"test", regexp.MustCompile(`#\[(.*::)?test\]|#\[cfg\(test\)\]|@Test|(^|[[:space:]])(def test_|func Test|it\(|test\(|describe\(|assert[!_(]|expect\()`)},
	{"debug", regexp.MustCompile(`(console\.(log|debug)|dbg!|breakpoint|pdb\.set_trace|println!|printStackTrace)\(|(^|[[:space:]])debugger([;[:space:]]|$)`)},
	{"test_quality", regexp.MustCompile(`\.(only|skip|todo|failing)\(|#\[ignore|@(Disabled|Ignore)|pytest\.mark\.(skip|xfail)|include_str!\(|inspect\.getsource\(|(source|source_code)\.(contains|includes)\(|assert[!_( ]*[[:space:]]*(true|True)[[:space:]]*([);]|$)|expect\((true|false)\)\.toBe\((true|false)\)`)},
}

func (f *commitChange) mark(name string, cached bool) {
	if name == "test" || name == "test_quality" {
		f.Tests = true
		f.IndexTests = f.IndexTests || cached
	}
	if name != "test" && !slices.Contains(f.Hints, name) {
		f.Hints = append(f.Hints, name)
	}
}

func precommit(w *workspace, a precommitArgs) (any, error) {
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	g, e := w.checkout(t, a.Repo, true)
	if e != nil {
		return nil, e
	}
	if e = g.idle(); e != nil {
		return nil, e
	}
	head, e := g.rev("HEAD")
	if e != nil {
		return nil, e
	}
	r, _, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	p, e := w.commitChecks(r)
	if e != nil {
		return nil, e
	}
	v, e := g.commitInventory(a, head, t.Repos[a.Repo].Branch, p)
	if e != nil {
		return nil, e
	}
	return v, nil
}

// Compare index and worktree separately. A staged edit followed by an
// opposite edit in the worktree would otherwise disappear from a HEAD diff.
// No diff, source fragment, tool output or credential is returned or saved.
func (g git) commitInventory(a precommitArgs, head, branch string, p commitPolicy) (commitInventory, error) {
	v := commitInventory{Head: head, Branch: branch, Policy: p, Changes: map[string]*commitChange{}}
	fingerprints := map[string]string{}
	parts := []string{}
	for _, cached := range []bool{true, false} {
		args := []string{"diff", "--no-renames", "--no-ext-diff", "--no-textconv", "-z"}
		if cached {
			args = append(args, "--cached")
		}
		raw, e := g.run(append(args, "--raw", "--no-abbrev")...)
		if e != nil {
			return v, e
		}
		parts = append(parts, raw)
		if raw == "" {
			continue
		}
		fields := paths(raw)
		for len(fields) > 0 {
			if len(fields) < 2 || len(fields[0]) < 2 || !strings.HasPrefix(fields[0], ":") {
				return v, errors.New("无法识别 Git 变更范围")
			}
			meta, name := fields[0], fields[1]
			fields = fields[2:]
			f := v.entry(name)
			status := meta[len(meta)-1:]
			if cached {
				f.Index = status
				f.IndexTests = f.Tests
			} else {
				f.Worktree = status
			}
		}
		for _, sig := range reviewSignals {
			names, e := g.run(append(args, "--name-only", "-G"+sig.pattern.String())...)
			if e != nil {
				return v, e
			}
			for _, name := range paths(names) {
				if f := v.Changes[name]; f != nil && !f.Protected {
					f.mark(sig.name, cached)
				}
			}
		}
	}
	extra, e := g.run("ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return v, e
	}
	for _, name := range paths(extra) {
		v.entry(name).Worktree = "?"
	}
	for name, f := range v.Changes {
		if f.Protected || f.Worktree == "" || f.Worktree == "D" {
			continue
		}
		path, e := within(g.dir, name)
		if e != nil {
			f.Protected = true
			continue
		}
		info, e := os.Lstat(path)
		if e != nil {
			return v, e
		}
		if !info.Mode().IsRegular() {
			f.Protected = true
			continue
		}
		hash, e := f.inspectWorktree(path)
		if e != nil {
			return v, e
		}
		fingerprints[name] = hash
	}
	if safeObject(v.Changes) != nil {
		return v, errors.New("变更路径含疑似秘密，请先在本机核对")
	}
	v.Scope = fingerprint([]any{a, head, branch, p, parts, v.Changes, fingerprints})
	return v, nil
}

func (v commitInventory) entry(name string) *commitChange {
	if v.Changes[name] == nil {
		f := &commitChange{Protected: protected(name), Tests: testPath.MatchString(name)}
		if !f.Protected && temporaryPath.MatchString(name) {
			f.Hints = append(f.Hints, "temporary")
		}
		v.Changes[name] = f
	}
	return v.Changes[name]
}

func (f *commitChange) inspectWorktree(path string) (string, error) {
	if f.Worktree != "?" {
		return sumFile(path)
	}
	file, e := os.Open(path)
	if e != nil {
		return "", e
	}
	defer file.Close()
	h := sha256.New()
	// Untracked files have no Git diff. Limit heuristic matching, not the
	// content digest, and leave large or binary inputs for explicit review.
	data, e := io.ReadAll(io.LimitReader(io.TeeReader(file, h), 512<<10))
	if e != nil {
		return "", e
	}
	if len(data) == 512<<10 || slices.Contains(data, byte(0)) {
		f.mark("large_or_binary", false)
	} else {
		for _, sig := range reviewSignals {
			if sig.pattern.Match(data) {
				f.mark(sig.name, false)
			}
		}
	}
	if _, e = io.Copy(h, file); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Keep evidence with the existing commit receipt. A green test run alone
// says nothing about whether the assertions exercise the intended behavior.
type commitReview struct {
	Scope     string           `json:"scope"`
	Secrets   []secretDecision `json:"secrets,omitempty"`
	Cleanup   string           `json:"cleanup"`
	Tests     []testReview     `json:"tests,omitempty"`
	Split     string           `json:"split"`
	Remaining []reviewGroup    `json:"remaining,omitempty"`
}
type testReview struct {
	File     string `json:"file"`
	Cases    string `json:"cases"`
	Evidence string `json:"evidence"`
}
type reviewGroup struct {
	Action string   `json:"action"`
	Files  []string `json:"files"`
	Reason string   `json:"reason"`
}

func reviewDetail(s string) bool {
	switch strings.ToLower(strings.Trim(strings.TrimSpace(s), "。.!！")) {
	case "", "-", "无", "已检查", "已审查", "已清理", "测试通过", "已通过", "通过", "不拆分", "单次提交", "ok", "done", "pass", "passed", "none", "n/a", "checked", "auto", "single":
		return false
	}
	return true
}

func (v commitInventory) validate(r commitReview, files []string, staged bool) error {
	if r.Scope != v.Scope {
		return errors.New("REVIEW_CHANGED 分支、变更或策略已变化，请重新运行 git precommit 并复核分组")
	}
	selected := map[string]bool{}
	for _, name := range files {
		f := v.Changes[name]
		if f == nil || f.Protected || staged && f.Index == "" {
			return errors.New("所选路径没有可提交改动或超出可审查范围，请排除受保护文件并重新运行 git precommit")
		}
		selected[name] = true
	}
	reviewed := map[string]bool{}
	for _, item := range r.Tests {
		if !selected[item.File] || reviewed[item.File] {
			return errors.New("review.tests 只能引用本组文件且每项至多一次")
		}
		reviewed[item.File] = true
	}
	// An index-only commit can leave a second change at the same path.
	left := map[string]bool{}
	for name, f := range v.Changes {
		if !f.Protected && (!selected[name] || staged && f.Worktree != "") {
			left[name] = true
		}
	}
	for _, group := range r.Remaining {
		if group.Action != "keep" && !(group.Action == "next" && v.Policy.Split == "auto") || len(group.Files) == 0 {
			return errors.New("review.remaining 需按意图区分后续提交 next 或原样保留 keep，single 策略仅允许 keep")
		}
		for _, name := range group.Files {
			if !left[name] {
				return errors.New("review.remaining 含重复、受保护或不属于剩余改动的文件")
			}
			delete(left, name)
		}
	}
	return nil
}

// The detailed inventory is optional. This cheap path reports what will
// remain without rereading unrelated worktree contents for every group.
func (g git) pendingChanges() (commitInventory, error) {
	v := commitInventory{Changes: map[string]*commitChange{}}
	raw, e := g.run("status", "--porcelain=v1", "--untracked-files=all", "--no-renames", "-z")
	if e != nil {
		return v, e
	}
	for _, line := range paths(raw) {
		if len(line) < 4 || line[2] != ' ' {
			return v, errors.New("无法识别 Git 变更范围")
		}
		c := v.entry(line[3:])
		if line[0] != ' ' && line[0] != '?' {
			c.Index = line[:1]
		}
		if line[1] != ' ' {
			c.Worktree = line[1:2]
		}
	}
	return v, safeObject(v.Changes)
}

func (v commitInventory) remaining(files []string, staged bool) []string {
	selected := map[string]bool{}
	for _, name := range files {
		selected[name] = true
	}
	left := []string{}
	for _, name := range keys(v.Changes) {
		if f := v.Changes[name]; !f.Protected && (!selected[name] || staged && f.Worktree != "") {
			left = append(left, name)
		}
	}
	return left
}
