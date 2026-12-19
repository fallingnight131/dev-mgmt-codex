package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Files and figure metadata share one atomic commit in the artifact store.
// figures.yaml and both gallery pages are projections, never independent owners.
const figureDir = "artifacts/figures"

type figurePolicy struct {
	Capture   bool `json:"capture_inline" yaml:"capture_inline"`
	DraftDays int  `json:"archive_drafts_after_days" yaml:"archive_drafts_after_days"`
	IdleDays  int  `json:"archive_unused_after_days" yaml:"archive_unused_after_days"`
	Recent    int  `json:"keep_last" yaml:"keep_last"`
}

type figure struct {
	ID       string     `json:"id" yaml:"id"`
	Title    string     `json:"title" yaml:"title"`
	Category string     `json:"category" yaml:"category"`
	Task     string     `json:"task,omitempty" yaml:"task,omitempty"`
	Aliases  []string   `json:"aliases,omitempty" yaml:"aliases,omitempty"`
	Tags     []string   `json:"tags,omitempty" yaml:"tags,omitempty"`
	Current  int        `json:"current_version" yaml:"current_version"`
	Revision int        `json:"revision" yaml:"revision"`
	Versions []*edition `json:"versions" yaml:"versions"`
}
type edition struct {
	Number      int               `json:"version" yaml:"version"`
	State       string            `json:"state" yaml:"state"`
	Origin      string            `json:"origin" yaml:"origin"`
	Asset       string            `json:"artifact,omitempty" yaml:"artifact,omitempty"`
	Links       []storedFile      `json:"links,omitempty" yaml:"links,omitempty"`
	At          string            `json:"created_at" yaml:"created_at"`
	Session     string            `json:"session" yaml:"session"`
	Turn        string            `json:"turn,omitempty" yaml:"turn,omitempty"`
	Repo        string            `json:"repo,omitempty" yaml:"repo,omitempty"`
	Branch      string            `json:"branch,omitempty" yaml:"branch,omitempty"`
	Commit      string            `json:"commit,omitempty" yaml:"commit,omitempty"`
	Snapshot    string            `json:"snapshot,omitempty" yaml:"snapshot,omitempty"`
	Source      string            `json:"source" yaml:"source"`
	Format      string            `json:"source_type" yaml:"source_type"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	BasedOn     int               `json:"based_on,omitempty" yaml:"based_on,omitempty"`
	Evidence    map[string]string `json:"evidence,omitempty" yaml:"evidence,omitempty"`
	Memory      map[string]int    `json:"memory,omitempty" yaml:"memory,omitempty"`
	References  []string          `json:"references,omitempty" yaml:"references,omitempty"`
	Keep        bool              `json:"keep,omitempty" yaml:"keep,omitempty"`
	Requested   bool              `json:"user_requested,omitempty" yaml:"user_requested,omitempty"`
	Exploratory bool              `json:"exploratory,omitempty" yaml:"exploratory,omitempty"`
	LastSeen    string            `json:"last_seen,omitempty" yaml:"last_seen,omitempty"`
	Shown       map[string]string `json:"shown,omitempty" yaml:"shown,omitempty"`
	Reason      string            `json:"reason,omitempty" yaml:"reason,omitempty"`
	Capture     string            `json:"capture,omitempty" yaml:"capture,omitempty"`
}

func (f *figure) version(n int) *edition {
	if f == nil || n < 1 || n > len(f.Versions) {
		return nil
	}
	return f.Versions[n-1]
}
func (f *figure) dir(n int) string {
	return fmt.Sprintf("%s/%s-%s/v%03d", figureDir, folderName(f.Title), f.ID, n)
}
func (f *figure) ref(n int) string    { return fmt.Sprintf("%s@v%03d", f.ID, n) }
func (f *figure) fileID(n int) string { return fmt.Sprintf("%s-v%03d", f.ID, n) }

func figureImage(path string) bool {
	return slices.Contains([]string{".png", ".svg", ".jpg", ".jpeg", ".gif", ".webp", ".avif"}, strings.ToLower(filepath.Ext(path)))
}
func figureSource(path string) bool {
	return slices.Contains([]string{".mmd", ".mermaid", ".html", ".htm", ".drawio", ".puml", ".dot", ".excalidraw"}, strings.ToLower(filepath.Ext(path)))
}
func figureFormat(files []storedFile) string {
	// Prefer the editable input to a rendered export, regardless of file order.
	for _, ext := range []string{".mmd", ".mermaid", ".drawio", ".puml", ".dot", ".excalidraw", ".py", ".r", ".html", ".htm", ".svg"} {
		for _, f := range files {
			if strings.EqualFold(filepath.Ext(f.Path), ext) {
				if ext == ".mmd" {
					return "mermaid"
				}
				return ext[1:]
			}
		}
	}
	for _, f := range files {
		if figureImage(f.Path) {
			return strings.ToLower(filepath.Ext(f.Path)[1:])
		}
	}
	return "unknown"
}
func protectedPicture(name string) bool {
	if protected(name) {
		return true
	}
	for _, p := range strings.Split(strings.ToLower(filepath.ToSlash(name)), "/") {
		if p == "secrets" || p == ".secrets" || p == "secret" {
			return true
		}
	}
	return false
}
func validFigureTitle(s string) bool {
	return portable(s) && len(s) <= 150 && strings.TrimSpace(s) == s
}

func (a *assets) validateFigures() error {
	if a.Figures == nil {
		a.Figures = map[string]*figure{}
	}
	seen := map[string]bool{}
	for id, f := range a.Figures {
		if f == nil || id != f.ID || valid(id) != nil || len(id) > 80 || seen[strings.ToLower(id)] || !validFigureTitle(f.Title) || f.Revision < 1 || len(f.Versions) == 0 || f.Current < 0 || f.Current > len(f.Versions) || safeObject(f) != nil {
			return errors.New("图册记录无效，请核对成果索引")
		}
		seen[strings.ToLower(id)] = true
		for i, v := range f.Versions {
			if v == nil || v.Number != i+1 || !slices.Contains([]string{"current", "draft", "pending", "stale", "archived"}, v.State) || (v.State == "current") != (f.Current == v.Number) || valid(v.Session) != nil || (v.Asset != "" && (valid(v.Asset) != nil || len(v.Links) > 0)) {
				return errors.New("图册版本或当前指向无效")
			}
		}
	}
	return nil
}

func (w *workspace) figures() (assets, error) {
	a, e := w.assets()
	if e != nil {
		return a, e
	}
	return a, a.validateFigures()
}

func (w *workspace) figureOwner(taskID string) error {
	if taskID == "" {
		return member(w)
	}
	t, e := w.task(taskID)
	if e != nil {
		return e
	}
	return w.taskRole(t, "primary", "operations", "research", "review", "troubleshooting")
}

func (w *workspace) verifiedLinks(files []storedFile) error {
	for _, file := range files {
		p, e := w.path(file.Path)
		if e != nil || protectedPicture(file.Path) {
			return errors.New("不安全的图片引用")
		}
		info, e := os.Stat(p)
		if e != nil || !info.Mode().IsRegular() || info.Size() != file.Size {
			return errors.New("链接文件缺失或已变化")
		}
		hash, e := sumFile(p)
		if e != nil || hash != file.SHA {
			return errors.New("链接校验失败")
		}
	}
	return nil
}

type figureRow struct {
	ID           string       `json:"id" yaml:"id"`
	Title        string       `json:"title" yaml:"title"`
	Category     string       `json:"category" yaml:"category"`
	Task         string       `json:"task,omitempty" yaml:"task,omitempty"`
	Aliases      []string     `json:"aliases,omitempty" yaml:"aliases,omitempty"`
	Tags         []string     `json:"tags,omitempty" yaml:"tags,omitempty"`
	Revision     int          `json:"revision" yaml:"revision"`
	Current      int          `json:"current_version" yaml:"current_version"`
	Version      *edition     `json:"entry" yaml:"entry"`
	Files        []storedFile `json:"files,omitempty" yaml:"files,omitempty"`
	Availability string       `json:"availability" yaml:"availability"`
	Warning      string       `json:"warning,omitempty" yaml:"warning,omitempty"`
	Pinned       bool         `json:"protected" yaml:"protected"`
}

func (w *workspace) figureRow(a assets, f *figure, v *edition) figureRow {
	row := figureRow{ID: f.ID, Title: f.Title, Category: f.Category, Task: f.Task, Aliases: f.Aliases, Tags: f.Tags, Revision: f.Revision, Current: f.Current, Version: v, Pinned: v.Keep || v.Requested, Availability: "available"}
	if v.Asset != "" {
		x, e := a.find(v.Asset)
		switch {
		case e != nil:
			row.Warning = "成果索引缺失"
		case x.Removed != "":
			row.Availability = "removed"
			return row
		case w.verifyAsset(x) != nil:
			row.Warning = "成果文件缺失或被修改"
		default:
			row.Files = x.Files
			row.Pinned = row.Pinned || x.Keep
		}
	} else if len(v.Links) == 0 {
		row.Warning = "未找回原件"
	} else if e := w.verifiedLinks(v.Links); e != nil {
		row.Warning = e.Error()
	} else {
		row.Files = v.Links
	}
	if row.Warning != "" {
		row.Availability = "missing"
	}
	return row
}

func (w *workspace) figureBasis(paths, ids []string) (map[string]string, map[string]int, error) {
	files := map[string]string{}
	mem := map[string]int{}
	for _, name := range paths {
		h, e := w.fileEvidence(name)
		if e != nil {
			return nil, nil, e
		}
		files[name] = h
	}
	if len(ids) > 0 {
		idx, e := w.memoryIndex()
		if e != nil {
			return nil, nil, e
		}
		// Validate the transitive facts without rewriting shared memory on a lookup.
		queue := slices.Clone(ids)
		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			if _, ok := mem[id]; ok {
				continue
			}
			x := idx.Records[id]
			if x.State != "active" {
				return nil, nil, errors.New("请使用有效记忆作为依据")
			}
			for name, hash := range x.Checksums {
				if h, e := w.fileEvidence(name); e != nil || h != hash {
					return nil, nil, errors.New("记忆依据已变化")
				}
			}
			for dep, rev := range x.BasedOn {
				if idx.Records[dep].Revision != rev {
					return nil, nil, errors.New("依赖记忆已修订")
				}
				queue = append(queue, dep)
			}
			mem[id] = x.Revision
		}
		// Save direct dependencies only, so an updated fact can drop an old input.
		direct := map[string]int{}
		for _, id := range ids {
			direct[id] = mem[id]
		}
		mem = direct
	}
	return files, mem, nil
}

func (w *workspace) figureDrift(v *edition) string {
	files, mem, e := w.figureBasis(keys(v.Evidence), keys(v.Memory))
	if e != nil || len(files) != len(v.Evidence) || len(mem) != len(v.Memory) {
		return "依据缺失或待重新核实"
	}
	for name, h := range files {
		if v.Evidence[name] != h {
			return "依据文件已变化"
		}
	}
	for id, n := range mem {
		if v.Memory[id] != n {
			return "记忆已修订"
		}
	}
	return ""
}

func (w *workspace) checkFigures(a assets, maintain bool) int {
	changed := 0
	cfg := w.Config.Figures
	for _, f := range a.Figures {
		for _, v := range f.Versions {
			if v.State != "current" && v.State != "draft" {
				continue
			}
			row := w.figureRow(a, f, v)
			reason := row.Warning
			if reason == "" {
				reason = w.figureDrift(v)
			}
			if row.Availability == "removed" {
				continue
			}
			if reason != "" {
				v.State, v.Reason = "pending", reason
				if f.Current == v.Number {
					f.Current = 0
				}
			} else if maintain && v.State == "draft" && !row.Pinned && len(v.References) == 0 {
				days := cfg.IdleDays
				if v.Exploratory {
					days = cfg.DraftDays
				}
				last := v.At
				if v.LastSeen != "" {
					last = v.LastSeen
				}
				t, e := time.Parse(time.RFC3339Nano, last)
				if e != nil || days <= 0 || time.Now().Before(t.AddDate(0, 0, days)) {
					continue
				}
				v.State, v.Reason = "archived", "长期未使用，已归档"
			} else {
				continue
			}
			if maintain {
				f.Revision++
			}
			changed++
		}
	}
	return changed
}

// A post-commit check must never turn a successful Git or memory operation
// into a reported failure. On interruption the next lookup rechecks live data.
func (w *workspace) refreshFigures() {
	a, e := w.figures()
	if e != nil || len(a.Figures) == 0 {
		return
	}
	if w.checkFigures(a, true) > 0 && w.save(artifactFile, a) == nil {
		_ = w.publishGallery(a)
	}
}
