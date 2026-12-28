package dm

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type cleanupArgs struct {
	Tasks   []string `json:"tasks"`
	IDs     []string `json:"ids"`
	Plan    string   `json:"plan"`
	Confirm bool     `json:"confirm"`
}
type cleanupPlan struct {
	ID         string            `json:"plan"`
	Candidates []artifact        `json:"candidates"`
	Bytes      int64             `json:"bytes"`
	Protected  map[string]string `json:"protected"`
	Removed    []string          `json:"removed,omitempty"`
}

func (w *workspace) artifactReferences(index assets) (map[string]string, error) {
	refs := map[string]string{}
	issues, err := w.issues()
	if err != nil {
		return nil, err
	}
	for _, issue := range issues {
		for _, id := range issue.Artifacts {
			refs[id] = "问题证据"
		}
	}
	samples, e := w.baselines()
	if e != nil {
		return nil, e
	}
	for _, s := range samples {
		refs[s.Sample.Asset] = "验收基准"
	}
	for _, x := range index.Items {
		for _, id := range x.Related {
			refs[id] = "被交付或对比引用"
		}
	}
	a, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	for _, active := range a.batches() {
		for _, x := range index.Items {
			if x.Batch == active.ID {
				refs[x.ID] = "当前批次"
			}
		}
	}
	for _, b := range a.Completed {
		var results map[string]outcome
		if e = w.read("acceptance/"+b+"/outcomes.yaml", &results); e != nil {
			return nil, e
		}
		for _, o := range results {
			for _, id := range o.Result.Artifacts {
				refs[id] = "验收结论引用"
			}
		}
	}
	for _, f := range index.Figures {
		if f == nil {
			continue
		}
		for _, v := range f.Versions {
			if v != nil && v.Asset != "" && (!strings.HasPrefix(f.ID, "fig-art-") && v.Asset != f.fileID(v.Number) || v.Keep || v.Requested || len(v.References) > 0 || v.State == "current" || v.State == "pending") {
				refs[v.Asset] = "图册保留或引用"
			}
		}
	}
	return refs, nil
}

// Move an entire owned version directory on the same filesystem before
// changing its index. A stop before index publication leaves all bytes in a
// deterministic location. A new confirmed plan can finish that exact move.
func (w *workspace) cleanupLocation(x artifact) (string, string, bool, error) {
	src, e := w.path(x.Dir)
	if e != nil {
		return "", "", false, e
	}
	rel := x.Dir + ".cleanup-" + fingerprint(x)[:16]
	dst, e := w.path(rel)
	if e != nil {
		return "", "", false, e
	}
	moved := !exists(src)
	dir := src
	if moved {
		dir = dst
	} else if exists(dst) {
		return "", "", false, errors.New("清理暂存位置已被占用")
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != len(x.Files) {
		return "", "", false, errors.New("成果目录含未登记文件或文件缺失")
	}
	if moved {
		x.Files = slices.Clone(x.Files)
		for i, f := range x.Files {
			if filepath.ToSlash(filepath.Dir(f.Path)) != x.Dir {
				return "", "", false, errors.New("成果目录不符")
			}
			x.Files[i].Path = rel + "/" + filepath.Base(f.Path)
		}
		x.Dir = rel
	}
	return src, dst, moved, w.verifyAsset(x)
}

func cleanupArtifacts(w *workspace, in cleanupArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	index, e := w.assets()
	if e != nil {
		return nil, e
	}
	refs, e := w.artifactReferences(index)
	if e != nil {
		return nil, e
	}
	plan := cleanupPlan{Candidates: []artifact{}, Protected: map[string]string{}}
	count := map[string]int{}
	for i := len(index.Items) - 1; i >= 0; i-- {
		x := index.Items[i]
		if x.Removed != "" || x.Kind != "acceptance" {
			continue
		}
		key := x.Task + "/" + x.Scene
		count[key]++
		if len(in.Tasks) > 0 && !slices.Contains(in.Tasks, x.Task) || len(in.IDs) > 0 && !slices.Contains(in.IDs, x.ID) {
			continue
		}
		switch {
		case x.Keep:
			plan.Protected[x.ID] = "长期保留"
		case refs[x.ID] != "":
			plan.Protected[x.ID] = refs[x.ID]
		case count[key] <= w.Config.Artifacts.Retention.Count:
			plan.Protected[x.ID] = "近期版本"
		default:
			if _, _, _, err := w.cleanupLocation(x); err != nil || valid(x.Task, x.ID) != nil || !strings.HasPrefix(x.Dir, "artifacts/acceptance/"+x.Task+"-") {
				plan.Protected[x.ID] = "归属或内容待核对"
				continue
			}
			plan.Candidates = append(plan.Candidates, x)
			for _, f := range x.Files {
				plan.Bytes += f.Size
			}
		}
	}
	plan.ID = fingerprint(plan)
	if !in.Confirm && in.Plan == "" {
		return plan, nil
	}
	if e = approval(in.Confirm); e != nil {
		return plan, e
	}
	if plan.ID != in.Plan {
		return plan, errors.New("清理计划已变化，请重新核对")
	}
	return w.executeCleanup(index, plan)
}

func (w *workspace) executeCleanup(index assets, plan cleanupPlan) (cleanupPlan, error) {
	for _, x := range plan.Candidates {
		src, dst, moved, e := w.cleanupLocation(x)
		if e != nil {
			return plan, e
		}
		if !moved {
			if e = os.Rename(src, dst); e != nil {
				return plan, e
			}
		}
		for i, item := range index.Items {
			if item.ID == x.ID {
				index.Items[i].Removed = now()
			}
		}
		if e = w.save(artifactFile, index); e != nil {
			if exists(src) {
				return plan, errors.Join(e, errors.New("原路径已被占用，请检查清理暂存目录 "+dst))
			}
			return plan, errors.Join(e, os.Rename(dst, src))
		}
		// Never recurse: newly added files must survive a concurrent edit.
		for _, f := range x.Files {
			p := filepath.Join(dst, filepath.Base(f.Path))
			if sha, err := sumFile(p); err != nil || sha != f.SHA {
				return plan, errors.New("暂存文件变化，保留待核对 " + p)
			}
			if e = os.Remove(p); e != nil {
				return plan, e
			}
		}
		if e = os.Remove(dst); e != nil {
			return plan, e
		}
		plan.Removed = append(plan.Removed, x.ID)
	}
	return plan, w.save("artifacts/cleanup/"+plan.ID+".yaml", plan)
}
