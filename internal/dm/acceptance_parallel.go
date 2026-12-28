package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v3"
)

func (a acceptance) batches() []*batch {
	if a.Active == nil {
		return nil
	}
	return append([]*batch{a.Active}, a.Parallel...)
}
func (a acceptance) full(limit int) bool {
	return a.Active != nil && 1+len(a.Parallel) >= max(1, limit)
}
func (a acceptance) frozenIDs() map[string]bool {
	ids := map[string]bool{}
	for _, b := range a.batches() {
		if b.Instance == "" {
			ids["legacy"] = true
		} else {
			ids[b.Instance] = true
		}
	}
	return ids
}
func (a acceptance) byBatch(id string) *batch {
	for _, b := range a.batches() {
		if b.ID == id {
			return b
		}
	}
	return nil
}
func (a *acceptance) removeBatch(id string) {
	if a.Active.ID == id {
		a.Active = nil
		if len(a.Parallel) > 0 {
			a.Active = a.Parallel[0]
			a.Parallel = a.Parallel[1:]
		}
	} else {
		a.Parallel = slices.DeleteFunc(a.Parallel, func(b *batch) bool { return b.ID == id })
	}
}

// Batch concurrency is independent from the number of running instances.
// The live resource declarations also cover acceptance-only SSO and accounts.
func (w *workspace) parallelCheck(a acceptance, run *instanceRun) error {
	if a.Active == nil {
		return nil
	}
	live, e := w.instances()
	if e != nil {
		return e
	}
	for _, b := range a.batches() {
		r := live[b.Instance]
		if b.Phase != "" || b.Instance == "" || r.Run == nil || r.Version != b.Version.ID || run.Target.ID == b.Instance {
			return fmt.Errorf("FROZEN 批次 %s 正在使用实例或尚待恢复", b.ID)
		}
		if len(b.Pinned) > 0 || len(r.Run.Claims) == 0 && len(r.Services) > 0 || len(run.Claims) == 0 && len(live[run.Target.ID].Services) > 0 {
			return fmt.Errorf("等待批次 %s，请核实共享环境或未声明资源的隔离范围", b.ID)
		}
	}
	if issues := live.issues(run, a.frozenIDs(), true); len(issues) > 0 {
		return fmt.Errorf("等待 %s 释放 %s", issues[0].Owner, issues[0].Resource.Kind)
	}
	return nil
}

type concurrencyArgs struct {
	Max           int    `json:"max_concurrency"`
	Confirm       bool   `json:"confirm"`
	LegacyStopped bool   `json:"legacy_stopped"`
	Plan          string `json:"plan"`
}

func setConcurrency(w *workspace, a concurrencyArgs) (any, error) {
	if e := w.require("primary"); e != nil {
		return nil, e
	}
	if a.Max < 1 {
		return nil, errors.New("并发上限应为正数")
	}
	state, e := w.acceptance()
	if e != nil {
		return nil, e
	}
	if state.Active != nil {
		return nil, errors.New("请先完成现有验收批次")
	}
	if e = w.checkInterrupted(); e != nil {
		return nil, e
	}
	file, e := w.db("workspace.yaml")
	if e != nil {
		return nil, e
	}
	raw, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	before := w.Config.Acceptance.Max
	plan := fingerprint([]any{digest(raw), a.Max, w.Root})
	result := Object{"before": before, "max_concurrency": a.Max, "plan": plan, "legacy_clients_blocked": a.Max > 1}
	if !a.Confirm || before == a.Max {
		return result, nil
	}
	if a.Plan != plan {
		return result, errors.New("PLAN_CHANGED 工作区或并发范围变化")
	}
	if !a.LegacyStopped {
		return result, errors.New("请先核实所有旧版写入进程已停止，旧客户端无法识别并行批次")
	}
	var users sessions
	if e = w.read(sessionsFile, &users); e != nil {
		return result, e
	}
	for _, s := range append([]session{users.Primary, users.Operations}, users.Others...) {
		if s.ID != "" {
			if e = w.runIdle(s.ID); e != nil {
				return result, e
			}
		}
	}
	var doc yaml.Node
	if e = yaml.Unmarshal(raw, &doc); e != nil {
		return nil, e
	}
	if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("请先核对工作区配置")
	}
	root := doc.Content[0]
	config := mappingValue(root, "acceptance")
	if config.Kind != yaml.MappingNode || config.Anchor != "" {
		return nil, errors.New("验收配置不是普通映射，请先核实")
	}
	field := mappingValue(config, "max_concurrency")
	if field.Kind != yaml.ScalarNode && (field.Kind != yaml.MappingNode || len(field.Content) > 0) || field.Anchor != "" {
		return nil, errors.New("请核实并发配置及锚点引用")
	}
	*field = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(a.Max), HeadComment: field.HeadComment, LineComment: field.LineComment, FootComment: field.FootComment}
	backup := "local/migrations/acceptance-" + digest(raw) + ".yaml"
	bp, e := w.db(backup)
	if e != nil {
		return result, e
	}
	if e = seed(bp, raw); e != nil {
		return result, e
	}
	if h, err := sumFile(bp); err != nil || h != digest(raw) {
		return result, errors.New("并发迁移备份不符，未改动配置")
	}
	result["backup"] = backup
	if current, err := sumFile(file); err != nil || current != digest(raw) {
		return result, errors.New("PLAN_CHANGED 配置已变动，保留原现场")
	}
	return result, w.save("workspace.yaml", &doc)
}
func mappingValue(n *yaml.Node, name string) *yaml.Node {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == name {
			return n.Content[i+1]
		}
	}
	item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: name}, item)
	return item
}
