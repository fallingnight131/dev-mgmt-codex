package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type cacheCleanArgs struct {
	Task    string   `json:"task"`
	Repo    string   `json:"repo"`
	Module  string   `json:"module"`
	Goal    int64    `json:"goal_bytes"`
	IDs     []string `json:"ids"`
	Mode    string   `json:"mode"`
	Plan    string   `json:"plan"`
	Idle    bool     `json:"idle"`
	Confirm bool     `json:"confirm"`
}

type cacheGrant struct {
	IDs    []string   `json:"ids"`
	Paths  []string   `json:"paths"`
	Plan   string     `json:"plan"`
	Impact string     `json:"impact"`
	Usage  cacheUsage `json:"usage"`
}
type cacheChoice struct {
	Status        string     `json:"status,omitempty"`
	Evidence      string     `json:"evidence,omitempty"`
	Cost          int64      `json:"elapsed_ms,omitempty"`
	Entry         cacheEntry `json:"entry"`
	State         string     `json:"state,omitempty"`
	Tier          string     `json:"tier,omitempty"`
	Retain        string     `json:"retain,omitempty"`
	Usage         cacheUsage `json:"usage"`
	stamp, rootID string
}
type cacheReport struct {
	Suggested *cacheSuggestion      `json:"suggested,omitempty"`
	Items     []cacheChoice         `json:"items"`
	Tiers     map[string]cacheGrant `json:"tiers"`
}

// Even v1 projects without resource-level concurrency hold a run lease.
// The caller holds the workspace lock so no new run can start in between.
func (w *workspace) cacheIdle() error {
	if e := w.cacheReady(); e != nil {
		return e
	}
	return w.cacheWriters()
}
func (w *workspace) cacheReady() error {
	var log cacheJournal
	if e := optional(w.read(cacheJournalPath, &log)); e != nil {
		return e
	}
	if log.pending() {
		return errors.New("CACHE_PENDING 先用 cache recover 核对上次回收")
	}
	return nil
}
func (w *workspace) cacheWriters() error {
	items, e := w.rotationEntries("state")
	if e != nil {
		return e
	}
	for _, d := range items {
		if name := d.Name(); strings.HasPrefix(name, "run-") && strings.HasSuffix(name, ".lock") {
			path, err := w.db("state", name)
			if err != nil {
				return err
			}
			release, err := acquire(path)
			if err != nil {
				return errors.New("RUN_ACTIVE 有命令正在运行，请在结束后再核对缓存")
			}
			release()
		}
	}
	return w.checkInterrupted()
}

func (w *workspace) cacheInUse(c cacheEntry) error {
	if c.Task != "" {
		if e := w.checkInstanceTask(c.Task, ""); e != nil {
			return e
		}
		a, e := w.acceptance()
		if e != nil {
			return e
		}
		for _, batch := range a.batches() {
			if _, ok := batch.Version.Input.find(c.Task); ok {
				return errors.New("任务正在验收")
			}
		}
		for _, q := range a.Queue {
			if q.Request.Task == c.Task {
				return errors.New("任务正在排队验收")
			}
		}
	}
	live, e := w.instances()
	if e != nil {
		return e
	}
	clashes := func(name string) bool {
		rel := filepath.ToSlash(filepath.Clean(name))
		return cacheOverlap(c.Path, rel) || cacheOverlap(strings.TrimPrefix(c.Path, meta+"/"), rel) || cacheOverlap(filepath.ToSlash(filepath.Join(w.Root, c.Path)), rel)
	}
	inUse := func(r *instanceRun) bool {
		if r == nil {
			return true
		}
		for _, claim := range r.Claims {
			if claim.Kind == "path" && clashes(claim.Key) {
				return true
			}
		}
		return false
	}
	for _, s := range live {
		if (s.Version != "" || len(s.Services) != 0) && inUse(s.Run) {
			return errRuntimeInUse
		}
	}
	pending, e := w.instanceOperations(true)
	if e != nil {
		return e
	}
	for _, d := range pending {
		for _, unit := range d.Scope.Units {
			if inUse(unit.Run) {
				return errRuntimeInUse
			}
			for _, job := range unit.Jobs {
				if job.Output != nil && clashes(job.Output.Path) {
					return errRuntimeInUse
				}
			}
		}
	}
	return nil
}

var cacheModes = []string{"regular", "deep", "full"}
var cacheImpact = []string{"回收临时与已结束、已核实废弃的缓存，重用旧版本需重建", "另含闲置增量缓存与暂停任务构建，下次检查或编译可能变慢", "另含专属构建与可重新下载的依赖，可能需联网和完整重建"}

func (c cacheEntry) tier(state string, explicit bool) int {
	switch {
	case c.Kind == "dependency":
		return 2
	case state == "closed" || c.Scope == "orphan" || explicit && c.Kind == "temporary":
		return 0
	case c.Kind == "incremental" || state == "paused":
		return 1
	default:
		return 2
	}
}

func (w *workspace) cacheChoice(c cacheEntry, explicit bool, finishing []string, b buildUsage) (cacheChoice, cacheScan) {
	row := cacheChoice{Entry: c}
	keep := func(reason string) (cacheChoice, cacheScan) {
		row.Retain, row.Usage.Reclaim = reason, 0
		return row, cacheScan{}
	}
	if c.Scope == "shared" {
		return keep("项目共享")
	}
	if c.Kind == "group" {
		return keep("仅按子项复核，禁止整目录回收")
	}
	if c.Kind == "location" {
		return keep("仅复用入口，保留启动程序与混合目录")
	}
	if w.cacheOwner(c) != nil {
		return keep("不在当前会话职责内")
	}
	if c.Task != "" {
		t, e := w.task(c.Task)
		if e != nil || !openTask(t) && t.State != "closed" {
			return keep("归属或任务状态待核实")
		}
		row.State = t.State
	}
	if finishing != nil && (!slices.Contains(finishing, c.Task) || c.Kind == "dependency") {
		return keep("不属于本次结束的任务专属构建或临时缓存")
	}
	if err := w.cacheInUse(c); err != nil {
		return keep(err.Error())
	}
	note, classified := b.Notes[c.ID]
	row.Status, row.Evidence, row.Cost = note.State, note.Evidence, note.Cost
	if classified && (note.State == "held" || note.State != "retired" && note.State != "idle") {
		return keep("已固定或需复核")
	}
	if b.claims(c, row.State != "closed" && finishing == nil) {
		row.Status = "current"
		return keep("仍有构建引用或未完成的构建")
	}
	path, e := w.path(c.Path)
	if e != nil {
		return keep("路径需要复核")
	}
	if c.Kind == "unit" && !classified {
		if row.State != "closed" && finishing == nil || !b.finishCandidate(c, path) {
			row.Status = "unknown"
			return keep("尚未证明可独立回收")
		}
		row.Status = "verified"
	}
	st, e := os.Lstat(path)
	if e != nil || !st.IsDir() {
		return keep("目录缺失或不可用")
	}
	scan, e := scanCache(path, false)
	row.Usage = scan.cacheUsage
	if e != nil || scan.unsafe(c.Path) {
		return keep("存在保护项、链接或无法核实的文件")
	}
	if classified && !note.matches(path, c, scan) {
		row.Status = "unknown"
		return keep("分类后目录或内容有变化，请重新复核")
	}
	row.stamp, row.rootID = scan.stamp, scan.rootID
	row.Tier = cacheModes[c.tier(row.State, explicit)]
	if classified && c.Kind != "dependency" {
		row.Tier = "deep"
		if note.State == "retired" {
			row.Tier = "regular"
		}
	}
	if finishing != nil {
		row.Tier = "finish"
	}
	return row, scan
}

// Derive all three choices in one scan. A file shared across two selected
// directories contributes space only once and only if all links are selected.
func (w *workspace) cachePlans(ids, finishing []string) (cacheReport, error) {
	return w.selectCaches(cacheCleanArgs{IDs: ids}, finishing)
}
func (w *workspace) selectCaches(a cacheCleanArgs, finishing []string) (cacheReport, error) {
	ids, taskID, goal := a.IDs, a.Task, a.Goal
	out := cacheReport{Items: []cacheChoice{}, Tiers: map[string]cacheGrant{}}
	if e := member(w); e != nil {
		return out, e
	}
	if e := w.cacheIdle(); e != nil {
		return out, e
	}
	book, e := w.cacheBook()
	if e != nil {
		return out, e
	}
	if taskID != "" {
		if e = w.buildOwner(taskID); e != nil {
			return out, e
		}
	}
	if e = w.expandGroups(book, taskID); e != nil {
		return out, e
	}
	usage := map[string]buildUsage{}
	sizes := map[string]cacheMeasure{}
	explicit := ids != nil
	if !explicit {
		ids = keys(book)
	} else {
		ids = slices.Clone(ids)
		slices.Sort(ids)
		if len(ids) == 0 || len(slices.Compact(ids)) != len(ids) {
			return out, errors.New("缓存 ID 列表为空或重复")
		}
	}
	modes, impact := cacheModes, cacheImpact
	if finishing != nil {
		modes = []string{"finish"}
		impact = []string{"确认交接与归档后回收选中的专属缓存，再次构建会变慢"}
	}
	measures := make([]cacheMeasure, len(modes))
	proofs := make([][]string, len(modes))
	for _, id := range ids {
		c, ok := book[id]
		if !ok {
			return out, fmt.Errorf("缓存 %q 未登记", id)
		}
		if !c.matches(taskID, a.Repo, a.Module) {
			if explicit {
				return out, errors.New("缓存任务、仓库或模块范围不匹配")
			}
			continue
		}
		if _, loaded := usage[c.Task]; !loaded && c.Task != "" && w.cacheOwner(c) == nil {
			if usage[c.Task], e = w.buildBook(c.Task); e != nil {
				return out, e
			}
		}
		row, scan := w.cacheChoice(c, explicit, finishing, usage[c.Task])
		out.Items = append(out.Items, row)
		if row.Retain != "" {
			continue
		}
		if goal > 0 {
			sizes[id] = scan.cacheMeasure
		}
		for i := slices.Index(modes, row.Tier); i < len(modes); i++ {
			k := modes[i]
			grant := out.Tiers[k]
			grant.IDs = append(grant.IDs, id)
			grant.Paths = append(grant.Paths, c.Path)
			out.Tiers[k] = grant
			state := row.State
			if finishing != nil {
				state = "finish"
			}
			proof := []any{c, state, scan.stamp}
			if row.Status != "" {
				proof = append(proof, usage[c.Task].Notes[id])
			}
			proofs[i] = append(proofs[i], fingerprint(proof))
			measures[i].merge(scan.cacheMeasure)
		}
	}
	for i, mode := range modes {
		g := out.Tiers[mode]
		g.Impact = impact[i]
		g.Usage = measures[i].cacheUsage
		if len(g.IDs) > 0 {
			g.Plan = fingerprint([]any{"cache-clean-v1", w.Root, w.Actor, mode, proofs[i]})
		}
		out.Tiers[mode] = g
	}
	if goal > 0 {
		s := suggestCaches(uint64(goal), out.Items, sizes)
		out.Suggested = &s
	}
	return out, nil
}

func cleanCache(w *workspace, a cacheCleanArgs) (any, error) {
	if a.Goal < 0 || a.Goal > 0 && a.Confirm {
		return nil, errors.New("空间目标只用于推荐，请用选定的 IDs 重新预检再确认")
	}
	if a.Mode != "" && !slices.Contains(cacheModes, a.Mode) {
		return nil, errors.New("选择 regular、deep 或 full")
	}
	report, e := w.selectCaches(a, nil)
	if e != nil || !a.Confirm {
		return report, e
	}
	g := report.Tiers[a.Mode]
	if !a.Idle || a.Plan == "" || g.Plan != a.Plan {
		return report, errors.New("PLAN_CHANGED 请核实本次可释放量、影响、占用和授权范围")
	}
	return w.purgeCaches(g, report.Items)
}

func (w *workspace) finishCaches(ids, tasks []string) (cacheGrant, []cacheChoice, error) {
	report, e := w.cachePlans(ids, tasks)
	g := report.Tiers["finish"]
	if e == nil && (len(ids) == 0 || len(g.IDs) != len(ids)) {
		e = errors.New("缓存不在本次完结范围、仍被占用或需要复核，可取消缓存选项后继续")
	}
	return g, report.Items, e
}

// The task receipt is durable before cleanup starts. Replaying task archived
// must never remove directories recreated after the original decision.
func (w *workspace) retireCaches(scope finishPlan, idle bool) string {
	if !idle {
		return "retained"
	}
	g, items, e := w.finishCaches(scope.Cache.IDs, scope.policy().scope)
	if e != nil || fingerprint(g) != fingerprint(*scope.Cache) {
		return "review"
	}
	if _, e = w.purgeCaches(g, items); e != nil {
		return "check_recovery"
	}
	return "done"
}
