package dm

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const journalFile = "state/initialization.yaml"
const docIndexPath = "docs/README.md"

//go:embed docs.md
var docIndex []byte

func doctor(w *workspace, _ empty) (any, error) {
	return diagnose(w, false)
}

func doctorHooks(w *workspace, _ empty) (any, error) {
	return diagnose(w, true)
}

func diagnose(w *workspace, checkHooks bool) (any, error) {
	ver, err := w.git(w.Root).run("--version")
	if err != nil {
		return nil, err
	}
	if w.initialized() {
		if err = w.readConfig(); err != nil {
			return nil, err
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	manifest := filepath.Join(filepath.Dir(filepath.Dir(exe)), "plugin.json")
	if exists(manifest) {
		var m struct{ Name, Version string }
		if err = readYAML(manifest, &m); err != nil {
			return nil, err
		}
		if m.Name != "dev-mgmt" || m.Version != Version {
			return nil, errors.New("插件与程序版本不一致")
		}
	}
	_, cliErr := exec.LookPath("codex")
	hooks := hookReport{State: "unchecked", Message: "安装、重装或升级后运行 dev-mgmt doctor hooks，检查哪些钩子需要用户审核并信任。"}
	if checkHooks {
		hooks = installedHooks(w.Root, manifest)
	}
	return Object{"root": w.Root, "initialized": w.initialized(), "os": runtime.GOOS, "arch": runtime.GOARCH, "codex_cli": cliErr == nil, "git": ver, "hooks": hooks}, nil
}

func initInventory(w *workspace) (Object, error) {
	dirs := map[string]Object{}
	var loose []string
	err := filepath.WalkDir(w.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := w.rel(p)
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if p != w.Root && (privateFolder(rel) || dataClass(d.Name()) != "" && !exists(filepath.Join(p, ".git")) || slices.Contains([]string{"archives", ".worktrees", ".workspace"}, strings.ToLower(rel))) {
				return fs.SkipDir
			}
			if strings.Count(rel, "/") >= 6 || p != w.Root && slices.Contains([]string{".git", meta, ".codex", "worktrees", "references", "node_modules", "target", "dist", ".venv", "build"}, d.Name()) {
				return fs.SkipDir
			}
			if exists(filepath.Join(p, ".git")) {
				info, e := w.git(p).inspect("")
				if e != nil {
					info = Object{"error": e.Error()}
				}
				dirs[rel] = info
				if p != w.Root {
					return fs.SkipDir
				}
			}
		}
		if filepath.Dir(p) == w.Root && !protected(d.Name()) {
			loose = append(loose, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return Object{"root": w.Root, "initialized": w.initialized(), "repositories": dirs, "top_level": loose,
		"depth_limit": 6}, nil
}

type move struct {
	From string `json:"from"`
	To   string `json:"to"`
}
type journal struct {
	PendingLayout *layoutBatch                `json:"pending_layout,omitempty" yaml:"pending_layout,omitempty"`
	Transfer      *runtimeTransfer            `json:"runtime_transfer,omitempty" yaml:"runtime_transfer,omitempty"`
	Reviewed      map[string]retentionReceipt `json:"retain_confirmations,omitempty" yaml:"retain_confirmations,omitempty"`
	Reorganized   bool                        `json:"reorganized,omitempty" yaml:"reorganized,omitempty"`
	Relocation    string                      `json:"root_in_progress,omitempty" yaml:"root_in_progress,omitempty"`
	Retained      map[string]string           `json:"retained,omitempty" yaml:"retained,omitempty"`
	Empty         []string                    `json:"removed_empty,omitempty" yaml:"removed_empty,omitempty"`
	Mode          string                      `json:"mode"`
	Handoffs      map[string]string           `json:"handoffs,omitempty" yaml:"handoffs,omitempty"`
	State         string                      `json:"state"`
	Updates       map[string]string           `json:"path_updates,omitempty" yaml:"path_updates,omitempty"`
	Moves         map[string]string           `json:"moves"`
	Dirty         []string                    `json:"dirty_originals" yaml:"dirty_originals"`
	Updated       string                      `json:"updated"`
}
type initArgs struct {
	Reorganize  bool              `json:"reorganize,omitempty"`
	Runtime     *runtimeHandoff   `json:"runtime,omitempty"`
	KeepLinks   []linkException   `json:"keep_links,omitempty"`
	Containers  bool              `json:"containers,omitempty"`
	Retain      map[string]string `json:"retain,omitempty"`
	RemoveEmpty []string          `json:"remove_empty,omitempty"`
	Mode        string            `json:"mode"`
	Desktop     *desktopPlan      `json:"desktop"`
	PathUpdates []pathUpdate      `json:"path_updates"`
	RootKeep    []string          `json:"root_keep"`
	Plan        string            `json:"plan"`
	Answers     map[string]string `json:"answers"`
	Rules       []string          `json:"rules"`
	Conflicts   []initQuestion    `json:"conflicts"`
	Confirm     bool              `json:"confirm"`
	Catalog     catalog           `json:"catalog"`
	Moves       []move            `json:"moves"`
	Identity    string            `json:"default_identity"`
	Alias       string            `json:"alias"`
	Ops         string            `json:"operations_session"`
}

func (w *workspace) moveOne(m move, j *journal) error {
	src, err := w.path(m.From)
	if err != nil {
		return err
	}
	dst, err := w.path(m.To)
	if err != nil {
		return err
	}
	first := strings.Split(filepath.ToSlash(m.From), "/")[0]
	if !moveTarget(m.To) || privateFolder(m.From) ||
		slices.Contains([]string{meta, "worktrees", "references"}, strings.ToLower(first)) ||
		strings.HasPrefix(dst+string(os.PathSeparator), src+string(os.PathSeparator)) {
		return errors.New("迁移路径必须由工作区内可移动项指向指定归类目录")
	}
	k := m.From + " -> " + m.To
	if !exists(src) && exists(dst) && j.Moves[k] != "" {
		j.Moves[k] = "verified"
		return w.save(journalFile, j)
	}
	if !exists(src) || exists(dst) || j.Moves[k] == "verified" {
		return fmt.Errorf("源缺失、已迁移或目标存在 %s", k)
	}
	// A failed Git command must not be mistaken for proof that a tracked
	// source is an ordinary loose file.
	parent := filepath.Dir(src)
	top, probeErr := w.git(parent).run("rev-parse", "--show-toplevel")
	if probeErr != nil {
		for dir := parent; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if exists(filepath.Join(dir, ".git")) {
				return probeErr
			}
		}
	} else {
		rel, e := filepath.Rel(top, src)
		if e != nil {
			return e
		}
		tracked, e := w.git(top).run("ls-files", "-z", "--", rel)
		if e != nil {
			return e
		}
		if tracked != "" {
			return errors.New("保留已有仓库内受版本管理的资料")
		}
	}
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if privateFolder(d.Name()) || d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return errors.New("目录含秘密存储或链接，先拆分迁移清单")
		}
		if d.Name() == ".git" {
			if filepath.Dir(p) != src || !d.IsDir() || exists(filepath.Join(p, "worktrees")) || exists(filepath.Join(src, ".gitmodules")) {
				return errors.New("嵌套仓库、子模块或存在关联检出，需要先核对迁移关系")
			}
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	j.Moves[k] = "moving"
	if err = w.save(journalFile, j); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	if err = renameNew(src, dst); err != nil {
		return fmt.Errorf("无法迁移 %s，请核对文件占用、权限和同卷防覆盖改名支持（%w）", k, err)
	}
	if !exists(dst) || exists(src) {
		return errors.New("迁移核验失败")
	}
	j.Moves[k] = "verified"
	return w.save(journalFile, j)
}

const instructions = `
<!-- dev-mgmt:workspace -->
## 开发管理

本项目使用 dev-mgmt 插件。按任务范围读取 .dev-mgmt/workspace.yaml、.dev-mgmt/repositories.yaml 和 .dev-mgmt/conventions.yaml，核对适用的仓库规范、已确认的选择和相关任务记忆。文档导航见 docs/README.md，按需建分类，保留仓库正式文档。业务代码在已登记的任务工作树中修改，原仓库保持主分支，预览仅使用用户选定的工作树或固定实例。

需要核对当前任务时用 dev-mgmt status brief。查看已有页面先核对 ops entry 和工作树，优先复用开发服务器的热更新。启停默认用 ops route 分派运维，按服务核实运行方式、版本与占用。用户明确授权时可代办本地操作。安装依赖、局部构建和测试可用 dev-mgmt run --service 服务名 -- 程序 参数，特殊工具可用 workspace env。临时文件与依赖放在 .dev-mgmt/cache/，本地数据库和日志放在 .dev-mgmt/local/ 下。保留 Docker 自管存储及用户指定的外部输出。

收到 Issue 或 Work Item 时核对归属并弹框确认。` + taskChoiceHint + `分支用英文名。新建时用 task plan，追加时用 task add，弹框可选推荐基线、授权获取最新、自行输入或暂缓。仅继承代码时用 task sources 核对来源及 from_task。单仓释放用 task park，恢复用 task resume，明确解除关联用 task remove，默认保留分支。

用 task result 保存值得复用的阶段成果，用 task results 按任务、关键词和版本查找进行中及已完结的成果。核实原件和适用性后按需引用，独立选择代码基线。

结束任务先用 task close 列范围，弹框选全部、仅本任务或归档保留分支。先提取并回读记忆，核实实际归档后用 task archived 回收。沿用项目已确认的提交规范。缺省用英文 type(scope) 前缀，说明和正文默认跟随用户的语言。按用户指令同步、提交、推送、发布、合并和完结。禁止将本机秘密写入记忆、快照、命令行及交付件。按风险选择验证范围、执行器和证据，核实原生工具的实际结果。只有用户明确提出才轮换会话。
<!-- /dev-mgmt:workspace -->
`

// Only exact, unedited workspace templates stay at the project root when
// relocating a repository. Existing projects may still have the v0.12–0.15 text.
func (w *workspace) hasSeedInstructions() bool {
	return w.instructionSeed(true) != ""
}

func (w *workspace) instructionSeed(includeCurrent bool) string {
	const old = "eddf3926fd19b93eafab6cfb5c0a5107606f34e173cab8458ea1cec4a8a14dd2"
	const typed = "067cd7d711f9da46afbcf9e30a93660d4586f275371c97c1bcef19089858d1eb"
	path, err := w.path("AGENTS.md")
	if err != nil {
		return ""
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || (st.Size() != 2030 && st.Size() != 2280 && (!includeCurrent || st.Size() != int64(len(instructions)))) {
		return ""
	}
	data, err := os.ReadFile(path)
	hash := digest(data)
	if err == nil && (hash == old || hash == typed || includeCurrent && string(data) == instructions) {
		return hash
	}
	return ""
}

type upgradeArgs struct {
	Plan    string `json:"plan"`
	Confirm bool   `json:"confirm"`
}

// No bulk conversion. Older task records are read in place. Only the exact
// obsolete plugin template may be replaced after reviewing its new text.
func upgradeWorkspace(w *workspace, in upgradeArgs) (any, error) {
	if err := w.require("primary"); err != nil {
		return nil, err
	}
	before := w.instructionSeed(false)
	if before == "" {
		if in.Confirm {
			return nil, errors.New("未匹配旧版原始模板，已保留 AGENTS.md")
		}
		return Object{"eligible": false}, nil
	}
	plan := fingerprint([]string{w.Root, before, instructions})
	if !in.Confirm {
		return Object{"eligible": true, "path": "AGENTS.md", "plan": plan, "instructions": instructions}, nil
	}
	if in.Plan != plan {
		return nil, errors.New("PLAN_CHANGED 请重新核对工作区规则")
	}
	path, err := w.path("AGENTS.md")
	if err != nil {
		return nil, err
	}
	err = replaceFile(path, []byte(instructions), func(string) error {
		if w.instructionSeed(false) != before {
			return errors.New("AGENTS.md 已变化，保留原件")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return Object{"updated": "AGENTS.md", "previous": before, "current": digest([]byte(instructions))}, nil
}

func appendBlock(p, marker, block string) error {
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.Contains(string(b), marker) {
		return nil
	}
	return atomic(p, append(b, block...))
}

func (g git) excludePath() (string, error) {
	common, err := g.common()
	if err != nil {
		return "", err
	}
	return within(common, "info/exclude")
}

// Seed after migrations and branch switches so existing project documentation wins.
func (w *workspace) seedDocIndex() error {
	p, err := w.path(docIndexPath)
	if err != nil {
		return err
	}
	if exists(filepath.Join(filepath.Dir(p), ".git")) {
		return nil // The docs directory is itself a repository.
	}
	if !exists(p) && exists(filepath.Join(w.Root, ".git")) {
		g := w.git(w.Root)
		// Respect tracked paths outside a sparse checkout and pending deletions.
		tracked, err := g.run("ls-files", "--", docIndexPath)
		if err != nil || tracked != "" {
			return err
		}
		changes, err := g.run("status", "--porcelain=v1", "--", docIndexPath)
		if err != nil || changes != "" {
			return err
		}
		info, err := g.excludePath()
		if err != nil {
			return err
		}
		if err = appendBlock(info, "# dev-mgmt local document index", "\n# dev-mgmt local document index\n/"+docIndexPath+"\n"); err != nil {
			return err
		}
	}
	return seed(p, docIndex)
}

func (w *workspace) setup(mode string) error {
	hadResearch := exists(filepath.Join(w.Root, "docs", "research"))
	hadWorktrees := exists(filepath.Join(w.Root, "worktrees"))
	hadArtifacts := exists(filepath.Join(w.Root, "artifacts"))
	dirs := []string{"repos", "references/repos", "references/docs", "worktrees/tasks", "worktrees/experiments", "artifacts/acceptance", "artifacts/builds", "artifacts/deliverables", "artifacts/reports", "artifacts/screenshots"}
	if mode == inPlaceMode {
		dirs = []string{"worktrees/tasks", "worktrees/experiments"}
	}
	for _, d := range []string{"memory/current", "memory/pending", "memory/history", "tasks", "local", "operations/scripts", "operations/profiles", "operations/runbooks", "state/operations", "state/conflicts", "cache", "acceptance", "issues", "artifacts"} {
		dirs = append(dirs, meta+"/"+d)
	}
	for _, d := range dirs {
		p, err := w.path(d)
		if err != nil {
			return err
		}
		if err = os.MkdirAll(p, 0700); err != nil {
			return err
		}
	}
	seeds := map[string]string{
		"workspace.yaml": string(defaults), "repositories.yaml": "repositories: {}\nreferences: {}\n",
		"services.yaml": "services: {}\n", "environments.yaml": "environments:\n  local:\n    kind: local\n",
		"operations/profiles/local.yaml": "name: 本地\nservices: {}\n",
		"local/connections.yaml":         "servers: {}\ndatabases: {}\n", "local/paths.yaml": "{}\n",
		".gitignore": "local/\nstate/\ncache/\n",
	}
	for name, data := range seeds {
		p, err := w.db(name)
		if err != nil {
			return err
		}
		if err = seed(p, []byte(data)); err != nil {
			return err
		}
	}
	if exists(filepath.Join(w.Root, ".git")) {
		g := w.git(w.Root)
		info, err := g.excludePath()
		if err != nil {
			return err
		}
		extra := ""
		if !hadWorktrees {
			extra += "/worktrees/\n"
		}
		if mode != inPlaceMode && !hadArtifacts {
			extra += "/artifacts/\n"
		}
		if mode != inPlaceMode && !hadResearch {
			extra += "/docs/research/\n"
		}
		return appendBlock(info, "# dev-mgmt workspace", "\n# dev-mgmt workspace\n/.dev-mgmt/\n"+extra)
	}
	return nil
}

// Delay optional entry points until the actual primary checkout is known.
func (w *workspace) seedInstructions() error {
	if exists(filepath.Join(w.Root, ".git")) {
		g := w.git(w.Root)
		tracked, err := g.run("ls-files", "--", "AGENTS.md", "AGENTS.override.md")
		if err != nil {
			return err
		}
		if tracked != "" || exists(filepath.Join(w.Root, "AGENTS.md")) || exists(filepath.Join(w.Root, "AGENTS.override.md")) {
			return nil
		}
		info, err := g.excludePath()
		if err != nil {
			return err
		}
		if err = appendBlock(info, "# dev-mgmt local instructions", "\n# dev-mgmt local instructions\n/AGENTS.md\n"); err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(w.Root)
	if err != nil {
		return err
	}
	for _, f := range entries {
		if strings.EqualFold(f.Name(), "AGENTS.override.md") {
			return nil
		}
		if strings.EqualFold(f.Name(), "AGENTS.md") {
			if !f.Type().IsRegular() {
				return errors.New("已有规范不是普通文件，请先核对")
			}
			return nil
		}
	}
	path, err := w.path("AGENTS.md")
	if err != nil {
		return err
	}
	return seed(path, []byte(instructions))
}

func applyInit(w *workspace, a initArgs) (any, error) {
	review, err := w.confirmInit(a)
	if err != nil {
		return nil, err
	}
	return w.applyReviewedInit(a, review)
}

func (w *workspace) applyReviewedInit(a initArgs, review initReview) (any, error) {
	sfile, err := w.db(sessionsFile)
	if err != nil {
		return nil, err
	}
	if exists(sfile) {
		if err = w.require("primary"); err != nil {
			return nil, err
		}
	}
	var j journal
	if err = optional(w.read(journalFile, &j)); err != nil {
		return nil, err
	}
	if j.Moves == nil {
		j.Moves = map[string]string{}
	}
	if j.Updates == nil {
		j.Updates = map[string]string{}
	}
	if a.Reorganize {
		return w.reorganize(a, review, &j)
	}
	j.Mode = review.Index.Mode
	j.Handoffs = map[string]string{}
	j.State = "in_progress"
	if layout := review.Root; layout != nil && a.Answers["root:"+layout.Repo] == "relocate" {
		r := review.Catalog.Repos[layout.Repo]
		_, probe := a.Catalog.Repos[layout.Repo]
		if err = w.validateRepo(&r, probe); err != nil {
			return nil, err
		}
		j.Relocation = fingerprint(layout)
		review.Catalog.Repos[layout.Repo] = r
	}
	if review.Resumed != nil {
		j.Moves[". -> "+review.Resumed.Target] = "verified"
	}
	j.Updated = now()
	j.Dirty = nil
	if err = w.save(journalFile, j); err != nil {
		return nil, err
	}
	moved := a.Moves
	if layout := review.Root; layout != nil && a.Answers["root:"+layout.Repo] == "relocate" {
		r := review.Catalog.Repos[layout.Repo]
		if err = w.relocateRoot(*layout); err != nil {
			if ch, e := w.rootChange(); e == nil && ch.State != "moving" {
				j.State = "root_not_moved"
				j.Relocation = ""
				err = errors.Join(err, w.save(journalFile, j))
			}
			return j, err
		}
		r.Path = layout.Target
		review.Catalog.Repos[layout.Repo] = r
		j.Moves[". -> "+layout.Target] = "verified"
		moved = layout.moves()
		if err = w.save(journalFile, j); err != nil {
			return j, err
		}
	}
	for _, m := range a.Moves {
		if err = w.moveOne(m, &j); err != nil {
			return j, err
		}
	}
	if err = w.applyUpdates(a.PathUpdates, review, &j); err != nil {
		return j, err
	}
	if err = w.cleanupEmpty(a.RemoveEmpty, &j); err != nil {
		return j, err
	}
	if err = w.recordLayout(a, review, &j); err != nil {
		return j, err
	}
	if err = w.setup(j.Mode); err != nil {
		return j, err
	}
	if err = w.readConfig(); err != nil {
		return j, err
	}
	if !exists(sfile) {
		if err = w.save(sessionsFile, sessions{Primary: session{ID: w.Actor, Role: "primary", Title: "主工作会话"}}); err != nil {
			return j, err
		}
	}
	c := review.Catalog
	for id, r := range c.Repos {
		_, probe := a.Catalog.Repos[id]
		if review.Root != nil && review.Root.Repo == id && r.Path == review.Root.Target {
			continue
		}
		if err = w.validateRepo(&r, probe); err != nil {
			return j, fmt.Errorf("%s: %w", id, err)
		}
		c.Repos[id] = r
	}
	if err = w.save("repositories.yaml", c); err != nil {
		return j, err
	}
	if a.Identity != "" {
		if _, err = useIdentity(w, usePerson{ID: a.Identity, Alias: a.Alias, Confirm: true}); err != nil {
			return j, err
		}
	}
	if a.Ops != "" {
		if _, err = bindSession(w, bindArgs{Session: session{ID: a.Ops, Role: "operations", Title: "运维管理"}, Confirm: true}); err != nil {
			return j, err
		}
	}
	rootPending := false
	for id, r := range c.Repos {
		g, e := w.original(r, false)
		if e != nil {
			return j, e
		}
		clean, e := g.clean(false)
		if e != nil {
			return j, e
		}
		branch, e := g.branch()
		if e != nil {
			return j, e
		}
		choice := a.Answers["branch:"+id]
		if !clean || branch != r.Primary && choice != "switch_primary" {
			if !clean {
				j.Dirty = append(j.Dirty, id)
			}
			if choice == "" || choice == "switch_primary" {
				choice = "defer"
			}
			j.Handoffs[id] = choice
			if r.Path == "." {
				rootPending = true
			}
			continue
		}
		if branch != r.Primary {
			latest, e := reviewBranch(g)
			if e != nil {
				return j, e
			}
			if latest != review.Branches[id] {
				return j, errors.New("STALE_PLAN 交接前分支状态发生变化")
			}
		}
		if e = switchPrimary(g, r); e != nil {
			return j, e
		}
		if _, e = w.original(r, true); e != nil {
			return j, e
		}
	}
	// A local index could block switching to a primary branch that tracks it.
	if !rootPending && j.Mode != inPlaceMode {
		if err = w.seedInstructions(); err != nil {
			return j, err
		}
		if err = w.seedDocIndex(); err != nil {
			return j, err
		}
	}
	if err = w.saveConventions(review.Index, moved); err != nil {
		return j, err
	}
	slices.Sort(j.Dirty)
	j.Relocation = ""
	j.State = "configured"
	if len(j.Handoffs) > 0 {
		j.State = "pending_takeover"
	}
	check := desktopInput{}
	if a.Desktop != nil {
		check = desktopInput{Plan: a.Desktop, Primary: w.Actor, Confirm: true}
	}
	desktop, err := initSessions(w, check)
	if err != nil {
		return j, err
	}
	layout, err := w.layoutReview(j)
	if err != nil {
		return j, err
	}
	if err = w.rememberRoot(false); err != nil {
		return j, err
	}
	return struct {
		journal
		Layout     []layoutItem `json:"layout_review"`
		Completion string       `json:"completion"`
		Desktop    any          `json:"desktop"`
		Next       string       `json:"next"`
	}{j, layout, completion(j, desktop.(Object), layout), desktop, "用 ops discover 核对启动方式，遇到差异逐服务弹框，ops choose 保存选择。目录状态与桌面交接分别核实。按授权同步主工作会话标题，处理运维和旧会话，再用 init sessions 复核，未完成项必须报告。"}, w.save(journalFile, j)
}

// A status report is advisory. Keep a consistent snapshot of the registry,
// but never hold workspace.lock across a survey of unrelated Git repositories.
func status(w *workspace, _ empty) (any, error) {
	unlock, err := w.lock("workspace")
	if err != nil {
		return nil, err
	}
	result, c, err := w.statusSnapshot()
	unlock()
	if err != nil {
		return nil, err
	}

	repos := Object{}
	for id, r := range c.Repos {
		g, e := w.original(r, true)
		if e != nil {
			repos[id] = Object{"path": r.Path, "error": e.Error()}
			continue
		}
		head, e := g.rev("HEAD")
		if e != nil {
			return nil, e
		}
		clean, e := g.clean(false)
		if e != nil {
			return nil, e
		}
		state := Object{"path": r.Path, "head": head, "primary": r.Primary, "base": r.Base, "dirty": !clean}
		sha, e := w.baseID(id, r, g, r.Base)
		var last fetched
		if err := optional(w.read(fetchFile(id, r.Base), &last)); err != nil {
			return nil, err
		}
		if last.SHA != "" {
			state["last_fetch"] = last
		}
		if e != nil {
			state["warning"] = e.Error()
		} else {
			state["base_id"] = sha
		}
		repos[id] = state
	}
	result["repositories"] = repos
	return result, nil
}

func (w *workspace) statusSnapshot() (Object, catalog, error) {
	var c catalog
	if err := w.readConfig(); err != nil {
		return nil, c, err
	}
	result := Object{"root": w.Root, "session": w.Actor}
	if member(w) == nil {
		if e := w.replayHooks(0); e != nil {
			result["event_error"] = e.Error()
		}
	}
	for field, file := range map[string]string{"sessions": sessionsFile, "acceptance": "state/acceptance.yaml", "initialization": journalFile, "endpoints": endpointsFile, "instances": instancesFile} {
		var obj Object
		if err := optional(w.read(file, &obj)); err != nil {
			return nil, c, err
		}
		result[field] = obj
	}
	if entries, err := w.pendingInstances(); err != nil {
		result["recovery_error"] = err.Error()
	} else {
		result["pending_operations"] = keys(entries)
	}
	if a, err := w.acceptance(); err == nil && len(a.Queue) > 0 {
		if next, err := w.nextAcceptance(a); err == nil {
			result["acceptance_queue"] = next
		}
	}
	c, err := w.catalog()
	if err != nil {
		return nil, c, err
	}
	result["conventions"], err = w.conventionStatus()
	if err != nil {
		return nil, c, err
	}
	tasks, err := w.tasks()
	if err != nil {
		return nil, c, err
	}
	result["tasks"] = tasks
	if err := w.rotationStatus(result); err != nil {
		return nil, c, err
	}
	result["desktop"], err = initSessions(w, desktopInput{})
	if err != nil {
		return nil, c, err
	}
	var j journal
	if err = optional(w.read(journalFile, &j)); err != nil {
		return nil, c, err
	}
	layout, err := w.layoutReview(j)
	if err != nil {
		return nil, c, err
	}
	result["layout_review"] = layout
	if j.Transfer != nil {
		result["runtime_transfer"] = j.Transfer
	}
	if j.PendingLayout != nil {
		result["pending_layout"] = j.PendingLayout
	}
	w.figureStatus(result)
	result["completion"] = completion(j, result["desktop"].(Object), layout)
	return result, c, nil
}
