package dm

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	localRuntime   = meta + "/local/runtime/"
	localBackups   = meta + "/local/backups/"
	localSnapshots = meta + "/local/snapshots/"
)

// These are the only local destinations for layout moves. The gate is not
// permission to read the contents of a backup or a service's .env.
func localTarget(path string) bool {
	for _, prefix := range []string{localRuntime, localBackups, localSnapshots} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			return rest != "" && !protected(rest) && !privateFolder(rest)
		}
	}
	return false
}

func dataClass(name string) string {
	n := strings.ToLower(name)
	switch {
	case n == "snapshot" || n == "snapshots" || strings.HasPrefix(n, "snapshot-") || n == "快照":
		return "snapshot"
	case n == "backup" || n == "backups" || n == "备份" || strings.HasPrefix(n, "backup-") || strings.Contains(n, "-backup-") || strings.HasSuffix(n, ".bak") || strings.HasSuffix(n, ".dump") || strings.HasSuffix(n, ".sql.gz") || strings.HasSuffix(n, ".sql"):
		return "backup"
	}
	return ""
}

func runtimeMarker(name string) bool {
	n := strings.ToLower(name)
	return (strings.HasPrefix(n, "compose.") || strings.HasPrefix(n, "docker-compose.")) &&
		(strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml"))
}

// Classification is advisory. Look one level inside potential collections,
// with a separate, bounded list of runtime roots for service discovery.
func (w *workspace) classify(item *layoutItem, split bool, roots *[]string) {
	path := item.Path
	name := filepath.Base(path)
	n := strings.ToLower(name)
	if privateFolder(path) || protected(path) {
		item.Kind = "protected"
		return
	}
	if strings.HasPrefix(path, "worktrees/") || n == ".worktrees" {
		item.Kind = "worktree"
		return
	}
	dir, err := w.path(path)
	if err != nil {
		item.Kind = "manual"
		return
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return
	}
	switch {
	case st.IsDir() && exists(filepath.Join(dir, ".git")):
		item.Kind, item.Suggested = "repository", "repos/"+name
		item.Note = "核对 Git 归属。外部参考选 references，已登记仓库单独交接"
		return
	case dataClass(n) == "snapshot":
		item.Kind, item.Suggested = "snapshot", localSnapshots+name
		item.Note = "核对校验、恢复脚本、读写者和权限，保持快照完整"
		return
	case dataClass(n) == "backup":
		item.Kind, item.Suggested = "backup", localBackups+name
		item.Note = "历史数据按原权限迁移，备份索引、归档和校验文件一起复核"
		return
	case !st.IsDir():
		switch strings.ToLower(filepath.Ext(n)) {
		case ".md", ".txt", ".rst":
			item.Kind, item.Suggested = "document", "docs/"+name
			if strings.Contains(n, "backup") {
				item.Suggested = localBackups + name
			}
		case ".sh", ".py", ".ps1", ".cmd", ".bat":
			item.Kind, item.Suggested = "script", meta+"/operations/scripts/"+name
		default:
			item.Kind, item.Suggested = classifyOutput(name)
			if item.Kind == "data" {
				item.Suggested = localRuntime + name
				item.Note = "本地数据库先暂停读写，连同关联文件整组交接并验证数据"
			} else if runtimeMarker(name) {
				item.Kind, item.Suggested = "runtime", localRuntime+name
			} else if item.Kind == "review" && (strings.HasPrefix(strings.ToLower(path), "exports/") ||
				slices.Contains([]string{".zip", ".grist", ".sha256", ".csv", ".xlsx", ".pdf"}, filepath.Ext(n))) {
				item.Kind, item.Suggested = "export", "artifacts/exports/"+name
				item.Note = "核实可交付范围和脱敏情况，含原始业务数据则改选本机备份"
			}
		}
		return
	case n == ".workspace" || n == "archives" || item.State == "empty":
		item.Kind = "manual"
		return
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		item.Kind = "manual"
		return
	}
	if slices.ContainsFunc(entries, func(d os.DirEntry) bool {
		return runtimeMarker(d.Name()) || strings.EqualFold(d.Name(), ".env") || nativeLauncher(d.Name())
	}) {
		item.Kind, item.Suggested = "runtime", localRuntime+name
		item.Note = "先核对服务、挂载、外部引用和停机方案，迁移后由运维回读验证"
		if len(*roots) < 64 {
			*roots = append(*roots, path)
		}
		return
	}
	item.Kind = "review"
	if !split {
		return
	}
	kinds := map[string]bool{}
	for _, d := range entries {
		if len(item.Parts) >= 64 {
			item.Truncated = true
			break
		}
		if privateFolder(d.Name()) || protected(d.Name()) || safeText(d.Name()) != nil {
			item.Truncated = true
			continue
		}
		child := layoutItem{Path: path + "/" + d.Name(), State: "review"}
		w.classify(&child, false, roots)
		kinds[child.Kind] = true
		item.Parts = append(item.Parts, child)
	}
	if len(kinds) > 1 || item.Truncated && len(kinds) > 0 {
		item.Kind = "mixed"
		if item.State == "review" {
			item.Note = "按子项拆分清单，运行环境和静态成果分别处理，再核对剩余项"
		}
	}
}

func nativeLauncher(name string) bool {
	n := strings.ToLower(name)
	return slices.Contains([]string{".sh", ".py", ".ps1", ".cmd", ".bat", ".js"}, filepath.Ext(n)) &&
		(strings.HasPrefix(n, "start.") || strings.HasPrefix(n, "start-") || strings.HasPrefix(n, "start_"))
}

// Re-evaluate actual source trees even when the advisory preview was capped.
// Never promote a folder containing runtime data into public deliverables.
func (w *workspace) inspectMove(m move, stamps map[string]string) (string, error) {
	p, err := w.path(m.From)
	if err != nil {
		return "", err
	}
	if !exists(p) {
		p, err = w.path(m.To)
		if err != nil {
			return "", err
		}
	}
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if st.IsDir() && exists(filepath.Join(p, ".git")) {
		if localTarget(m.To) {
			return "", errors.New("Git 仓库不能按本机数据迁移")
		}
		return "repository", nil
	}
	kind := ""
	for _, piece := range strings.Split(m.From, "/") {
		if c := dataClass(piece); c != "" {
			kind = c
			break
		}
	}
	hash := sha256.New()
	e := filepath.WalkDir(p, func(file string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() && !d.Type().IsRegular() || d.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 || privateFolder(d.Name()) || strings.EqualFold(d.Name(), ".git") {
			return errors.New("请拆分含私密目录、链接或嵌套仓库的迁移项")
		}
		if stamps != nil {
			info, e := d.Info()
			if e != nil {
				return e
			}
			fmt.Fprintf(hash, "%q %d %d %d\n", strings.TrimPrefix(file, p), info.Mode(), info.Size(), info.ModTime().UnixNano())
		}
		// A backup label alone does not prove that a nested service is offline.
		if runtimeMarker(d.Name()) || file != p && nativeLauncher(d.Name()) {
			kind = "runtime"
		}
		if kind == "runtime" || kind == "backup" || kind == "snapshot" {
			return nil
		}
		output, _ := classifyOutput(d.Name())
		if output == "data" || strings.EqualFold(d.Name(), ".env") || strings.HasPrefix(strings.ToLower(d.Name()), ".env.") && protected(d.Name()) {
			kind = "runtime"
		} else if protected(d.Name()) || dataClass(d.Name()) != "" {
			kind = "local"
		}
		return nil
	})
	if e != nil {
		return "", e
	}
	if kind == "runtime" && !strings.HasPrefix(m.To, localRuntime) {
		return "", fmt.Errorf("INIT_RUNTIME_REQUIRED %s 含运行配置，请拆分后交接到 %s", m.From, localRuntime)
	}
	if kind != "" && !localTarget(m.To) {
		return "", fmt.Errorf("%s 含本机数据，请拆分或使用本机受控目录", m.From)
	}
	if strings.HasPrefix(m.To, localRuntime) {
		kind = "runtime"
	}
	if stamps != nil {
		stamps[m.From] = fmt.Sprintf("%x", hash.Sum(nil))
	}
	return kind, nil
}
