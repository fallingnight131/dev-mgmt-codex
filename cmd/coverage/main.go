// Command coverage checks Go statement coverage of the core and each risk
// group independently. Run it at the repository root on a fresh test profile.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const core = "github.com/fallingnight131/dev-mgmt-codex/internal/dm/"

// A bare file includes all its functions, including future additions.
// For mixed files name the operations explicitly, never individual blocks.
type group struct{ name, scope string }

var risks = []group{
	{"缓存登记、复用和回收", "cache_*"},
	{"编译方案与构建记录", "build_*"},
	{"项目迁移、仓库检查与主分支切换", "init init_review init_choices init_root init_relocate init_references init_layout init_classify init_organize init_links init_runtime rename_* conventions repo"},
	{"未提交改动保护与恢复", "boundary preserve"},
	{"Git 提交、同步和推送", "commit commit_* sync sync_* delivery dependency derive_sync reconcile"},
	{"任务接管、按需追加、工作树创建和交接", "tasks task_add task_plan derive derive_link parking.reserveTask,prerequisite handover.experimentCreate"},
	{"会话交接、消息回执和历史归档", "sessions init_sessions handover.transfer,historySession"},
	{"会话轮换、写入权切换与运维分派", "rotation_* ops_route"},
	{"工作树和分支回收", "close finish finish_* task_remove parking.parkTree,resumeTree,manageTree,checkTreeUse handover.experimentClose"},
	{"凭据读写与访问权限", "secrets privacy_*"},
	{"项目命令执行、中断与日志保护", "run run_*"},
	{"部署与回退", "ops_apply ops_inputs ops_entry ops_intent ops_build ops_config ops_plan ops_runner ops_reuse ops_runtime ops_discover ops_docker ops_migrate runtime workspace_env"},
	{"按需预览、并行实例、资源占用与恢复", "instance_* watch"},
	{"预览组合、切换与快照", "snapshot preview"},
	{"验收占用、结果登记和释放", "acceptance acceptance_*"},
	{"共享记忆与历史修订", "memory memory_recovery"},
	{"项目图册、版本与清理保护", "figure_*"},
	{"预览和验收成果清理", "prune retention"},
	{"成果保存、对比、交付和基准样本", "artifacts compare"},
	{"需求冲突裁决与交付检查", "conflicts"},
	{"任务成果、调研、进度和本地问题记录", "records research_* task_result issue_route"},
	{"平台工单与合并请求", "forge forge_issue forge_review review_history"},
	{"Git 身份与命令执行", "git identity"},
	{"文件路径、原子写入和锁", "resource_lock store.openWorkspace,valid,portable,within,atomic,replaceFile,seed,read,write,save,acquire,acquireMode,readerLease,lock"},
}

type counts struct{ hit, total int64 }

func (c counts) passes(percent int64) bool { return c.total > 0 && 100*c.hit >= percent*c.total }
func (c *counts) add(n int64, hit bool) {
	c.total += n
	if hit {
		c.hit += n
	}
}
func (c counts) print(out io.Writer, name string, threshold int64) bool {
	ok := c.passes(threshold)
	status := "PASS"
	if !ok {
		status = "FAIL"
	}
	fmt.Fprintf(out, "%s %d/%d  %.3f%%  (>= %d%%)  %s\n", status, c.hit, c.total, 100*float64(c.hit)/float64(max(c.total, 1)), threshold, name)
	return ok
}

type function struct {
	name        string
	first, last int
}

func functions(dir string) (map[string][]function, error) {
	pkg, e := build.Default.ImportDir(dir, 0)
	if e != nil {
		return nil, e
	}
	files := map[string][]function{}
	for _, file := range pkg.GoFiles {
		fs := token.NewFileSet()
		f, e := parser.ParseFile(fs, filepath.Join(dir, file), nil, parser.SkipObjectResolution)
		if e != nil {
			return nil, e
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
				files[file] = append(files[file], function{fn.Name.Name, fs.Position(fn.Pos()).Line, fs.Position(fn.End()).Line})
			}
		}
	}
	return files, nil
}
func classify(files map[string][]function, groups []group) (map[string]int, error) {
	owners := map[string]int{}
	for i, g := range groups {
		for _, selector := range strings.Fields(g.scope) {
			stem, methods, _ := strings.Cut(selector, ".")
			for _, name := range strings.Split(methods, ",") {
				found := false
				for file, decls := range files {
					match, e := filepath.Match(stem+".go", file)
					if e != nil {
						return nil, e
					}
					if !match {
						continue
					}
					for _, decl := range decls {
						if name != "" && decl.name != name {
							continue
						}
						key := file + ":" + decl.name
						if other, ok := owners[key]; ok && other != i {
							return nil, fmt.Errorf("duplicate risk classification: %s", key)
						}
						owners[key] = i
						found = true
					}
				}
				if !found {
					return nil, fmt.Errorf("unmatched risk selector: %s %s", stem, name)
				}
			}
		}
	}
	return owners, nil
}

var block = regexp.MustCompile("^([^/]+[.]go):([0-9]+)[.]([0-9]+),([0-9]+)[.]([0-9]+) ([0-9]+) ([0-9]+)$")

func measure(in io.Reader, files map[string][]function, groups []group) (counts, []counts, error) {
	totals := make([]counts, len(groups))
	var all counts
	owners, e := classify(files, groups)
	if e != nil {
		return all, nil, e
	}
	// Methods on different receivers can share the same name. Validate
	// every declaration even when they belong to the same risk group.
	type declaration struct {
		file  string
		index int
	}
	seen := map[declaration]bool{}
	blocks := map[string]bool{}
	scan := bufio.NewScanner(in)
	if !scan.Scan() || !slices.Contains([]string{"mode: set", "mode: count", "mode: atomic"}, scan.Text()) {
		return all, nil, errors.New("invalid profile header")
	}
	for scan.Scan() {
		row, ok := strings.CutPrefix(scan.Text(), core)
		if !ok {
			continue
		}
		m := block.FindStringSubmatch(row)
		if m == nil {
			return all, nil, fmt.Errorf("invalid block %q", row)
		}
		key, _, _ := strings.Cut(row, " ")
		if blocks[key] {
			return all, nil, fmt.Errorf("duplicate profile block %s", key)
		}
		blocks[key] = true
		line, e := strconv.Atoi(m[2])
		if e != nil {
			return all, nil, e
		}
		last, e := strconv.Atoi(m[4])
		if e != nil || last < line {
			return all, nil, fmt.Errorf("invalid block span %s", key)
		}
		n, e := strconv.ParseInt(m[6], 10, 32)
		if e != nil {
			return all, nil, e
		}
		runs, e := strconv.ParseUint(m[7], 10, 64)
		if e != nil {
			return all, nil, e
		}
		file := m[1]
		index := slices.IndexFunc(files[file], func(f function) bool { return f.first <= line && last <= f.last })
		if index < 0 {
			return all, nil, fmt.Errorf("source or platform mismatch at %s", key)
		}
		fn := file + ":" + files[file][index].name
		seen[declaration{file, index}] = true
		all.add(n, runs > 0)
		if i, ok := owners[fn]; ok {
			totals[i].add(n, runs > 0)
		}
	}
	if e := scan.Err(); e != nil {
		return all, nil, e
	}
	for file, decls := range files {
		for i, fn := range decls {
			if !seen[declaration{file, i}] {
				return all, nil, fmt.Errorf("profile missing %s:%s", file, fn.name)
			}
		}
	}
	return all, totals, nil
}
func check(path, dir string, out io.Writer) error {
	src, e := functions(dir)
	if e != nil {
		return e
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	all, totals, e := measure(f, src, risks)
	if e != nil {
		return e
	}
	return report(out, all, totals, risks)
}

func report(out io.Writer, all counts, totals []counts, groups []group) error {
	passed := all.print(out, "internal/dm", 85)
	var risk counts
	for i, c := range totals {
		if !c.print(out, groups[i].name, 95) {
			passed = false
		}
		risk.hit += c.hit
		risk.total += c.total
	}
	risk.print(out, "全部高风险操作", 95)
	if !passed {
		return errors.New("coverage threshold missed")
	}
	return nil
}
func main() {
	path := flag.String("profile", "coverage.out", "go test -coverprofile output")
	dir := flag.String("dir", "internal/dm", "matching package source")
	flag.Parse()
	if e := check(*path, *dir, os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
}
