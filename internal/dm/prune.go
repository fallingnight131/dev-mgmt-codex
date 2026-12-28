package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

type pruneArgs struct {
	Plan    string   `json:"plan"`
	Confirm bool     `json:"confirm"`
	Keep    []string `json:"keep"`
}
type prunePlan struct {
	Plan       string                       `json:"plan"`
	Protected  map[string]string            `json:"protected"`
	Candidates map[string]map[string]string `json:"candidates"`
	Removed    []string                     `json:"removed"`
}

func (w *workspace) retained(v version) (bool, error) {
	if v.ID != "preview-"+fingerprint(v.Input)[:24] || len(v.Heads) != len(v.Input.Bases) {
		return false, errors.New("预览清单与标识不匹配")
	}
	if v.Preparing != "" {
		return false, nil
	}
	missing := 0
	for id, sha := range v.Heads {
		if !objectID(sha) {
			return false, errors.New("预览版本记录异常")
		}
		if _, ok := v.Input.Bases[id]; !ok {
			return false, errors.New("预览基线缺失")
		}
		_, g, e := w.repo(id)
		if e != nil {
			return false, e
		}
		ref, e := g.rev("refs/dev-mgmt/previews/" + v.ID)
		if e != nil {
			return false, e
		}
		if ref == "" {
			missing++
			continue
		}
		if ref != sha {
			return false, errors.New("预览引用已被修改")
		}
	}
	if missing > 0 && missing < len(v.Heads) {
		return false, errors.New("预览引用部分缺失，请核对清理记录")
	}
	return missing == 0, nil
}

// Only a missing directory is optional. On Windows ReadDir can report
// "not found" when the expected directory is an ordinary file.
func optionalDir(path string) ([]os.DirEntry, error) {
	st, e := os.Lstat(path)
	if e != nil {
		return nil, optional(e)
	}
	if !st.IsDir() {
		return nil, errors.New("预览或部署状态目录被占用，停止清理")
	}
	return os.ReadDir(path)
}
func (w *workspace) pins() (map[string]string, error) {
	pins := map[string]string{}
	p, e := w.preview()
	if e != nil {
		return nil, e
	}
	if p.Current != nil {
		pins[p.Current.ID] = "当前"
	}
	if p.Previous != "" {
		pins[p.Previous] = "回退"
	}
	if p.Candidate != nil {
		pins[p.Candidate.ID] = "候选"
	}
	if p.Pending != nil {
		pins["preview-"+fingerprint(p.Pending)[:24]] = "等待更新"
	}
	var change struct{ Target, Status string }
	if e = optional(w.read("state/preview-transition.yaml", &change)); e != nil {
		return nil, e
	}
	if change.Status == "preparing" {
		pins[change.Target] = "切换未完成"
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	for _, q := range a.Queue {
		if q.Request.Version != "" {
			pins[q.Request.Version] = "指定版本排队中"
		}
	}
	for _, active := range a.batches() {
		pins[active.Version.ID] = "验收中"
	}
	for _, id := range a.Completed {
		var b batch
		if valid(id) != nil {
			return nil, errors.New("批次 ID 无效")
		}
		if e = w.read("acceptance/"+id+"/manifest.yaml", &b); e != nil {
			return nil, e
		}
		pins[b.Version.ID] = "验收依据"
	}
	var rt runtimeStatus
	if e = optional(w.read(endpointsFile, &rt)); e != nil {
		return nil, e
	}
	if rt.Version != "" {
		pins[rt.Version] = "运行服务"
	}
	live, e := w.instances()
	if e != nil {
		return nil, e
	}
	for id, inst := range live {
		if inst.Version != "" {
			pins[inst.Version] = "运行实例 " + id
		}
		if inst.Previous != "" {
			pins[inst.Previous] = "实例回退 " + id
		}
	}
	folder, e := w.db("state", "operations", "deployments")
	if e != nil {
		return nil, e
	}
	files, e := optionalDir(folder)
	if e != nil {
		return nil, e
	}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".yaml") {
			continue
		}
		var d deployment
		if e = w.read("state/operations/deployments/"+file.Name(), &d); e != nil {
			return nil, e
		}
		at, _ := time.Parse(time.RFC3339Nano, d.Expires)
		if slices.Contains([]string{"building", "switching", "checking", "failed"}, d.State) || d.State == "planned" && time.Now().Before(at) {
			for _, child := range d.Scope.Units {
				pins[child.Version] = "实例待部署"
				if child.Current != "" {
					pins[child.Current] = "实例部署前版本"
				}
			}
			if d.Scope.Version != "" {
				pins[d.Scope.Version] = "部署或恢复中"
			}
			if d.Scope.Current != "" {
				pins[d.Scope.Current] = "部署前版本"
			}
		}
	}
	return pins, nil
}
func prunePreviews(w *workspace, in pruneArgs) (any, error) {
	if e := w.require("primary", "operations"); e != nil {
		return nil, e
	}
	pinned, e := w.pins()
	if e != nil {
		return nil, e
	}
	for _, id := range in.Keep {
		if valid(id) != nil {
			return nil, errors.New("无效的保留版本")
		}
		pinned[id] = "用户指定"
	}
	folder, e := w.db("state", "previews")
	if e != nil {
		return nil, e
	}
	files, e := optionalDir(folder)
	if e != nil {
		return nil, e
	}
	issues, e := w.issues()
	if e != nil {
		return nil, e
	}
	assets, e := w.assets()
	if e != nil {
		return nil, e
	}
	disputes, e := w.disputes()
	if e != nil {
		return nil, e
	}
	plan := prunePlan{Protected: pinned, Candidates: map[string]map[string]string{}, Removed: []string{}}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".yaml") {
			continue
		}
		id := strings.TrimSuffix(f.Name(), ".yaml")
		if !strings.HasPrefix(id, "preview-") || valid(id) != nil {
			return nil, errors.New("无效的预览文件名")
		}
		if _, kept := pinned[id]; kept {
			continue
		}
		for _, i := range issues {
			if strings.Contains(i.Found, id) || strings.Contains(i.Evidence, id) {
				pinned[id] = "问题复现"
			}
		}
		for _, x := range assets.Items {
			if x.Removed == "" && strings.Contains(x.Source, id) {
				pinned[id] = "成果依据"
			}
		}
		for _, item := range disputes {
			if item.State != "verified" && strings.Contains(item.Report.Evidence, id) {
				pinned[id] = "冲突复核"
			}
		}
		if _, kept := pinned[id]; kept {
			continue
		}
		var v version
		if e = w.read("state/previews/"+f.Name(), &v); e != nil {
			return nil, e
		}
		if v.ID != id {
			return nil, errors.New("预览记录 ID 不匹配")
		}
		if v.Preparing != "" {
			pinned[id] = "预览生成中，按原输入重试"
			continue
		}
		present, e := w.retained(v)
		if e != nil {
			return nil, e
		}
		if present {
			plan.Candidates[id] = v.Heads
		}
	}
	plan.Plan = fingerprint(plan)
	if !in.Confirm {
		return plan, nil
	}
	if plan.Plan != in.Plan {
		return plan, errors.New("清理范围已变化，请重新确认")
	}
	// Keep the exact old values before touching any ref. On failure restore
	// only those we removed, without overwriting a concurrent replacement.
	receipt := "state/pruning/" + plan.Plan + ".yaml"
	if e = w.save(receipt, plan); e != nil {
		return plan, e
	}
	var undo []func() error
	rollback := func(cause error) (any, error) {
		for i := len(undo) - 1; i >= 0; i-- {
			cause = errors.Join(cause, undo[i]())
		}
		plan.Removed = nil
		return plan, cause
	}
	for _, id := range keys(plan.Candidates) {
		for _, repo := range keys(plan.Candidates[id]) {
			_, g, e := w.repo(repo)
			if e != nil {
				return rollback(e)
			}
			ref := "refs/dev-mgmt/previews/" + id
			sha := plan.Candidates[id][repo]
			if _, e = g.run("update-ref", "-d", ref, sha); e != nil {
				return rollback(fmt.Errorf("保留待核实引用 %s: %w", id, e))
			}
			undo = append(undo, func() error { _, err := g.run("update-ref", ref, sha, ""); return err })
		}
		plan.Removed = append(plan.Removed, id)
	}
	if e = w.save(receipt, plan); e != nil {
		return rollback(e)
	}
	return plan, nil
}
