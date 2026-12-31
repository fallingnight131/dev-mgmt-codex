package dm

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

var errRunTimeout = errors.New("RUN_TIMEOUT 命令超时")
var errRunInterrupted = errors.New("RUN_INTERRUPTED 命令已中断")

const runUsage = "dev-mgmt [--root PATH] [--session ID] run --service NAME [--profile NAME] [--instance ID] [--task ID] [--repo ID] [--isolated] [--cache ID --cache-key KEY] [--check NAME --toolchain ID --test-env ID [--sample FILE]... [--reuse]] [--cwd SUBDIR] [--timeout 30m] (-- PROGRAM [ARG...] | --recipe NAME [--build-env KEY=VALUE] [-- EXTRA...])"

// Options after the separator belong entirely to the child, even --version.
func runIndex(args []string) int {
	for i := 0; i < len(args); i += 2 {
		switch args[i] {
		case "--root", "--session":
		case "run":
			return i
		default:
			return -1
		}
	}
	return -1
}

type runOptions struct {
	isolated, reuse       bool
	check, chain, testEnv string
	samples               []string
	envArgs
	root, actor, task, repo, cwd string
	timeout                      time.Duration
	argv                         []string
	overrides                    map[string]string
}

func parseRun(args []string) (runOptions, error) {
	var r runOptions
	f := flag.NewFlagSet("run", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&r.reuse, "reuse", false, "")
	f.StringVar(&r.check, "check", "", "")
	f.StringVar(&r.chain, "toolchain", "", "")
	f.StringVar(&r.testEnv, "test-env", "", "")
	f.Func("sample", "", func(path string) error { r.samples = append(r.samples, path); return nil })
	f.BoolVar(&r.isolated, "isolated", false, "")
	f.StringVar(&r.root, "root", "", "")
	f.StringVar(&r.actor, "session", os.Getenv("CODEX_THREAD_ID"), "")
	f.StringVar(&r.task, "task", "", "")
	f.StringVar(&r.repo, "repo", "", "")
	f.StringVar(&r.cwd, "cwd", "", "")
	f.StringVar(&r.Profile, "profile", "", "")
	f.StringVar(&r.Instance, "instance", "", "")
	f.StringVar(&r.Service, "service", "", "")
	f.StringVar(&r.Cache, "cache", "", "")
	f.StringVar(&r.CacheKey, "cache-key", "", "")
	f.StringVar(&r.Recipe, "recipe", "", "")
	f.Func("build-env", "", func(value string) error {
		key, v, ok := strings.Cut(value, "=")
		if !ok {
			return errors.New("需要 KEY=VALUE")
		}
		if r.overrides == nil {
			r.overrides = map[string]string{}
		}
		r.overrides[key] = v
		return checkBuildEnv(r.overrides)
	})
	f.DurationVar(&r.timeout, "timeout", 30*time.Minute, "")
	i := slices.Index(args, "--")
	if i < 0 {
		i = len(args)
	} else if i+1 < len(args) {
		r.argv = args[i+1:]
	}
	if f.Parse(args[:i]) != nil || f.NArg() != 0 || r.timeout <= 0 || valid(r.Service) != nil ||
		r.Recipe == "" && (len(r.argv) == 0 || r.argv[0] == "" || len(r.overrides) > 0) {
		return r, errors.New(runUsage)
	}
	if (r.reuse || r.check != "" || r.chain != "" || r.testEnv != "" || len(r.samples) > 0) && valid(r.repo, r.check, r.chain, r.testEnv) != nil {
		return r, errors.New(runUsage)
	}
	return r, nil
}

func runCommand(args []string) (any, int, error) {
	if len(args) > 0 && slices.Contains([]string{"--help", "-h"}, args[len(args)-1]) && !slices.Contains(args, "--") {
		return Object{"usage": runUsage}, 0, nil
	}
	r, e := parseRun(args)
	if e != nil {
		return nil, 1, e
	}
	w, e := locateWorkspace(r.root, r.actor)
	if e != nil {
		return nil, 1, e
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return w.run(ctx, r)
}

func runLease(actor string) string { return "run-" + digest([]byte(actor)) }

// Only the owner holds this lease for the lifetime of the child. Callers
// testing for an active writer already own the short workspace lock.
func (w *workspace) runIdle(actor string) error {
	p, e := w.db("state", runLease(actor)+".lock")
	if e != nil {
		return e
	}
	if exists(p) {
		unlock, e := acquire(p)
		if e != nil {
			return errors.New("RUN_ACTIVE 请等待该会话命令结束并核对日志")
		}
		unlock()
	}
	return nil
}

type runScope struct {
	recipe               *buildRecipe
	recipeSource, taskID string
	checkFile, root      string
	dir                  string
	env                  map[string]string
	release              func()
}

// Each invocation loads its own configuration, even when concurrent
// callers in one process share the same workspace handle.
func (w workspace) reserveRun(r runOptions) (runScope, error) {
	var scope runScope
	if !w.initialized() {
		return scope, errors.New("NOT_INITIALIZED 请先运行 init plan")
	}
	unlock, e := w.lock("workspace")
	if e != nil {
		return scope, e
	}
	defer unlock()
	if e = w.guardRotation("run"); e != nil {
		return scope, e
	}
	if move, e := w.rootChange(); e != nil || move.State == "moving" {
		return scope, errors.New("ROOT_RECOVERY_REQUIRED 请先核对根仓库迁移记录")
	}
	if e = w.readConfig(); e != nil {
		return scope, e
	}
	var s sessions
	if e = w.read(sessionsFile, &s); e != nil {
		return scope, e
	}
	self := s.find(w.Actor)
	if self.ID == "" {
		return scope, errors.New("run 需要已绑定的会话")
	}
	if r.isolated {
		if self.Role != "development" || r.repo == "" || r.Instance != "" || valid(r.repo) != nil {
			return scope, errors.New("并行命令需明确负责的独立仓库，不得共用实例目录")
		}
		w.isolatedCheckout = true
		r.Instance = "check-" + fingerprint([]string{w.Actor, self.Task, r.repo})[:18]
	}
	if r.check != "" {
		if self.Role != "development" || valid(self.Task, r.repo, r.check, r.chain, r.testEnv) != nil {
			return scope, errors.New("验证记录需要明确的开发任务、仓库、检查名、工具链和测试环境")
		}
		scope.checkFile = "local/checks/" + self.Task + "/" + r.repo + "/" + r.check + ".yaml"
		scope.root, e = w.path("worktrees/tasks", self.Task, r.repo)
		if e != nil {
			return scope, e
		}
		for _, sample := range r.samples {
			if _, e = w.path(sample); e != nil {
				return scope, e
			}
		}
	}
	if r.Recipe != "" {
		recipe, err := w.recipe(r.Recipe)
		if err != nil {
			return scope, err
		}
		if r.cwd != "" && r.cwd != recipe.Cwd || r.repo != "" && recipe.Repo != "" && r.repo != recipe.Repo {
			return scope, errors.New("编译方案和仓库或工作目录不一致")
		}
		scope.recipeSource = fingerprint(recipe)
		r.cwd = recipe.Cwd
		if recipe.Repo != "" {
			r.repo = recipe.Repo
		} else {
			recipe.Repo = r.repo
		}
		if self.Role == "development" {
			scope.taskID = self.Task
		}
		recipe, err = recipe.resolve(scope.taskID, &r.envArgs, r.overrides)
		if err != nil {
			return scope, err
		}
		scope.recipe = &recipe
	}
	scope.dir, e = w.runDir(self, r)
	if e != nil {
		return scope, e
	}
	if self.Role == "development" && r.Instance == "" {
		r.Instance = "task-" + self.Task
	}
	scope.env, e = w.scopedEnv(r.Profile, r.Service, r.Instance)
	if e != nil {
		return scope, e
	}
	if e = w.bindCache(r.envArgs, r.task, scope.env); e != nil {
		return scope, e
	}
	if scope.recipe != nil {
		scope.recipe.overlay(r.Recipe, scope.env)
	}
	if r.isolated {
		release, e := w.readerLease(runLease(w.Actor))
		if e != nil {
			return scope, e
		}
		repoLock, e := w.lock("check-" + fingerprint([]string{self.Task, r.repo}))
		if e != nil {
			release()
			return scope, e
		}
		scope.release = func() { repoLock(); release() }
	} else {
		scope.release, e = w.lock(runLease(w.Actor))
	}
	if e == nil && w.Config.Acceptance.Max > 1 {
		scope.release, e = w.claimRun(r, scope.release)
	}
	if e == nil && r.Cache != "" {
		var free func()
		free, e = w.lock("cache-" + fingerprint(r.Cache))
		owner := scope.release
		if e != nil {
			owner()
			return runScope{}, e
		}
		scope.release = func() { free(); owner() }
	}
	return scope, e
}

func (w *workspace) runDir(self session, r runOptions) (string, error) {
	dir := w.Root
	if self.Role == "development" {
		if r.task != "" && r.task != self.Task {
			return "", errors.New("仅允许当前会话的任务")
		}
		t, e := w.task(self.Task)
		if e != nil {
			return "", e
		}
		// Analysis can precede the first checkout or continue after the
		// last one is removed. Apply ordinary project-directory guards.
		if len(t.Repos) == 0 && r.repo == "" && openTask(t) && t.State != "paused" {
			r.task = ""
			return w.projectRunDir(r)
		}
		if r.repo == "" {
			for id, x := range t.Repos {
				if x != nil && x.Owner == self.ID && !x.Retired && x.Parked == "" {
					if r.repo != "" {
						return "", errors.New("多个工作树请指定 --repo")
					}
					r.repo = id
				}
			}
		}
		g, e := w.checkout(t, r.repo, true)
		if e != nil {
			return "", e
		}
		dir = g.dir
	} else {
		return w.projectRunDir(r)
	}
	return runPath(dir, r.cwd)
}

func (w *workspace) projectRunDir(r runOptions) (string, error) {
	if r.task != "" || r.repo != "" {
		return "", errors.New("工作树命令需交给负责开发的会话")
	}
	first, _, _ := strings.Cut(filepath.ToSlash(r.cwd), "/")
	if slices.Contains([]string{meta, "repos", "references", "worktrees"}, strings.ToLower(first)) {
		return "", errors.New("请使用项目目录或开发会话所属的工作树")
	}
	c, e := w.catalog()
	if e != nil {
		return "", e
	}
	for _, repo := range c.Repos {
		if underRunPath(r.cwd, repo.Path) {
			return "", errors.New("请在任务工作树中执行，保留原仓库")
		}
	}
	for _, ref := range c.References {
		if underRunPath(r.cwd, ref.Path) {
			return "", errors.New("参考库只读")
		}
	}
	return runPath(w.Root, r.cwd)
}

func runPath(dir, cwd string) (string, error) {
	if cwd == "" || cwd == "." {
		return dir, nil
	}
	p, e := within(dir, cwd)
	if e != nil {
		return "", e
	}
	if st, e := os.Stat(p); e != nil || !st.IsDir() {
		return "", errors.New("--cwd 需要已存在的子目录")
	}
	return p, nil
}

func underRunPath(dir, registered string) bool {
	dir = strings.ToLower(filepath.ToSlash(filepath.Clean(dir)))
	registered = strings.ToLower(filepath.ToSlash(filepath.Clean(registered)))
	return registered == "." || dir == registered || strings.HasPrefix(dir, registered+"/")
}

func (w *workspace) run(ctx context.Context, r runOptions) (any, int, error) {
	s, e := w.reserveRun(r)
	if e != nil {
		return nil, 1, e
	}
	defer s.release()
	extra := len(r.argv) > 0 || len(r.overrides) > 0
	if s.recipe != nil {
		r.argv = append(slices.Clone(s.recipe.Command), r.argv...)
	}
	cmd, e := childCommand(r.argv, s.dir)
	if e != nil {
		return nil, 1, e
	}
	cmd.Dir = s.dir
	var attempt *buildAttempt
	if s.recipe != nil {
		attempt = &buildAttempt{recipe: *s.recipe, id: r.Recipe, task: s.taskID, dir: s.dir, extra: extra, source: s.recipeSource}
		if e = attempt.start(w); e != nil {
			return nil, 1, e
		}
		if attempt.recipe.ReportGroup != "" {
			if e = attempt.prepareReport(w, s.env); e != nil {
				return nil, 1, e
			}
		}
	}
	cmd.Env = childEnv(s.env, s.dir)
	data, code, err := w.runPrepared(ctx, cmd, r, s)
	if attempt != nil {
		data, code, err = attempt.finish(w, data, code, err)
		if report, e := w.space(0); e == nil && (report.Limit != nil || report.Reserve != nil) {
			data.(Object)["budget"] = report
		}
	}
	return data, code, err
}

func (w *workspace) runPrepared(ctx context.Context, cmd *exec.Cmd, r runOptions, s runScope) (any, int, error) {
	if r.check != "" {
		return w.runCheck(ctx, cmd, r, s)
	}
	logs, e := openRunLogs(s.env["DEV_MGMT_LOG_DIR"])
	if e != nil {
		return nil, 1, e
	}
	return w.executeChild(ctx, cmd, r.timeout, logs)
}

func (w *workspace) executeChild(ctx context.Context, cmd *exec.Cmd, timeout time.Duration, logs [2]*runLog) (any, int, error) {
	cmd.Stdout, cmd.Stderr = logs[0], logs[1]
	cmd.WaitDelay = 2 * time.Second
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	e := runProcess(ctx, cmd)
	code := 0
	switch {
	case errors.Is(e, context.DeadlineExceeded):
		code = 124
		e = errRunTimeout
	case errors.Is(e, context.Canceled):
		code = 130
		e = errRunInterrupted
	case e != nil:
		code = 1
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() > 0 {
			code = cmd.ProcessState.ExitCode()
		}
		e = fmt.Errorf("RUN_FAILED 命令执行失败，退出码 %d，请核对日志", code)
	}
	data := Object{"cwd": w.rel(cmd.Dir), "elapsed_ms": time.Since(start).Milliseconds(), "timed_out": errors.Is(e, errRunTimeout), "interrupted": errors.Is(e, errRunInterrupted)}
	for i, l := range logs {
		if err := l.finish(); err != nil {
			e = errors.Join(e, errors.New("日志未能完整写入"))
			if code == 0 {
				code = 1
			}
		}
		name := []string{"stdout", "stderr"}[i]
		data[name+"_logs"] = l.paths(w)
		data[name+"_rotations"] = l.rotations
	}
	data["exit_code"] = code
	return data, code, e
}

// Like an ordinary foreground process, inherit the caller's environment,
// replacing project paths (including case variants) instead of persisting it.
func childEnv(overlay map[string]string, dir string) []string {
	overlay["PWD"] = dir
	overlay["GIT_TERMINAL_PROMPT"] = "0"
	replaced := map[string]bool{}
	for k := range overlay {
		replaced[strings.ToUpper(k)] = true
	}
	env := []string{}
	for _, v := range os.Environ() {
		name, _, _ := strings.Cut(v, "=")
		n := strings.ToUpper(name)
		if !replaced[n] && !strings.HasPrefix(n, "DEV_MGMT_") && !slices.Contains([]string{"GIT_DIR", "GIT_INDEX_FILE", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY", "GIT_NAMESPACE", "GIT_ALTERNATE_OBJECT_DIRECTORIES"}, n) {
			env = append(env, v)
		}
	}
	for k, v := range overlay {
		env = append(env, k+"="+v)
	}
	return env
}

func childCommand(argv []string, dir string) (*exec.Cmd, error) {
	program := argv[0]
	if !filepath.IsAbs(program) && strings.ContainsAny(program, "/\\") {
		p, e := within(dir, strings.TrimPrefix(filepath.ToSlash(program), "./"))
		if e != nil {
			return nil, e
		}
		program = p
	}
	path, e := exec.LookPath(program)
	if e != nil {
		return nil, errors.New("找不到可执行程序，请检查 PATH 和工作目录")
	}
	return platformCommand(path, argv[1:])
}

func waitProcess(ctx context.Context, cmd *exec.Cmd, stop func()) error {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		stop()
		<-done
		return ctx.Err()
	}
}
