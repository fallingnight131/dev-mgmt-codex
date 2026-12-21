package dm

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const auditBaseline = "local/root-baseline.yaml"

type auditArgs struct {
	Task     string `json:"task"`
	Deep     bool   `json:"deep"`
	Baseline bool   `json:"baseline"`
	Confirm  bool   `json:"confirm"`
}
type auditEntry struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	State     string `json:"state"`
	Suggested string `json:"suggested,omitempty"`
}
type auditReport struct {
	Baseline  bool         `json:"has_baseline"`
	Items     []auditEntry `json:"items"`
	Skipped   int          `json:"skipped"`
	Truncated bool         `json:"truncated"`
	Warning   string       `json:"warning,omitempty"`
}

func (w *workspace) rememberRoot(replace bool) error {
	path, e := w.db(auditBaseline)
	if e != nil {
		return e
	}
	if !replace && exists(path) {
		return nil
	}
	entries, e := os.ReadDir(w.Root)
	if e != nil {
		return e
	}
	// No absolute names, file contents, timestamps or sizes in a baseline.
	ids := []string{}
	for _, item := range entries {
		if !standardEntry(item.Name()) {
			ids = append(ids, digest([]byte(item.Name())))
		}
	}
	return w.save(auditBaseline, ids)
}

func classifyOutput(name string) (string, string) {
	switch strings.ToLower(name) {
	case ".pnpm-store", ".pnmp-store", ".npm", ".cache", "node_modules", ".ruff_cache", "__pycache__":
		return "cache", ".dev-mgmt/cache/"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".log", ".out", ".err":
		return "log", ".dev-mgmt/local/logs/"
	case ".db", ".sqlite", ".sqlite3", ".db-wal", ".db-shm", ".sqlite-wal", ".sqlite-shm":
		return "data", ".dev-mgmt/local/data/"
	case ".tmp", ".temp", ".part":
		return "temporary", ".dev-mgmt/cache/tmp/"
	}
	return "review", ""
}

func (w *workspace) audit(taskID string, deep bool) (*auditReport, error) {
	report := &auditReport{Items: []auditEntry{}}
	var names []string
	if e := optional(w.read(auditBaseline, &names)); e != nil {
		return nil, e
	}
	report.Baseline = names != nil
	old := map[string]bool{}
	for _, id := range names {
		old[id] = true
	}
	roots := []string{"."}
	if taskID != "" {
		t, e := w.task(taskID)
		if e != nil {
			return nil, e
		}
		for _, id := range keys(t.Repos) {
			tr := t.Repos[id]
			if tr == nil || tr.Retired || tr.Parked != "" {
				continue
			}
			if tr.Worktree != "worktrees/tasks/"+taskID+"/"+id {
				return nil, errors.New("请核对巡检工作树")
			}
			roots = append(roots, tr.Worktree)
		}
	}
	// Only a requested deep inspection descends below first-level entries.
	// Never follow links, read contents, scan stores or suggest deletion.
	visited := 0
	for _, base := range roots {
		root := w.Root
		if base != "." {
			p, e := w.path(base)
			if e != nil {
				return nil, e
			}
			if !exists(p) {
				continue
			}
			root = p
		}
		e := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == root {
				return nil
			}
			visited++
			if visited > 10000 || len(report.Items) >= 200 {
				report.Truncated = true
				return fs.SkipAll
			}
			rel := w.rel(p)
			name := d.Name()
			top := filepath.Dir(p) == root
			skip := func() error {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if top && base == "." && standardEntry(name) {
				return skip()
			}
			kind, suggest := classifyOutput(name)
			if !portable(name) || safeText(name) != nil || privateFolder(name) || strings.HasPrefix(strings.ToLower(name), ".env.") || d.Type()&(fs.ModeSymlink|fs.ModeIrregular) != 0 ||
				protected(name) && kind != "log" && kind != "cache" {
				report.Skipped++
				return skip()
			}
			state := "unverified"
			if top && base == "." && report.Baseline {
				state = "new"
				if old[digest([]byte(name))] {
					state = "existing"
				}
			}
			if kind != "review" || top && base == "." && state == "new" {
				report.Items = append(report.Items, auditEntry{rel, kind, state, suggest})
			}
			if !deep || kind != "review" || slices.Contains([]string{"repos", "references", "artifacts", "worktrees", meta}, strings.ToLower(name)) {
				return skip()
			}
			return nil
		})
		if e != nil {
			return nil, e
		}
		if report.Truncated {
			break
		}
	}
	return report, nil
}

func (w *workspace) auditSummary(taskID string) *auditReport {
	report, e := w.audit(taskID, false)
	if e != nil {
		return &auditReport{Warning: "未能检查根目录，请单独运行 workspace audit"}
	}
	return report
}

func workspaceAudit(w *workspace, in auditArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if in.Baseline {
		if in.Task != "" || in.Deep || w.require("primary") != nil || !in.Confirm {
			return nil, errors.New("更新根目录基准需主会话核实并确认")
		}
		if e := w.rememberRoot(true); e != nil {
			return nil, e
		}
	}
	return w.audit(in.Task, in.Deep)
}
