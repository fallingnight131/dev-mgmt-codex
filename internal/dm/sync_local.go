package dm

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// "main" refers strictly to the local branch. Never silently substitute
// a fetch receipt or another remote's branch.
func (g git) localSyncBase(tr *taskRepo, r repository, ref string) (string, error) {
	d := tr.Delivery
	names := []string{d.Target}
	if tr.Origin == nil {
		names = append(names, r.Primary, tr.Base)
	}
	for _, name := range names {
		if name == "" || g.branchName(name) != nil {
			continue
		}
		local := "refs/heads/" + name
		tracked := "refs/remotes/" + d.TargetRemote + "/" + name
		var resolved string
		switch {
		case ref == local || ref == name:
			resolved = local
		case d.TargetRemote != "" && (ref == tracked || ref == d.TargetRemote+"/"+name):
			resolved = tracked
		default:
			continue
		}
		head, e := g.rev(resolved)
		if e != nil || !objectID(head) {
			return "", fmt.Errorf("本地基线 %s 不可用，未获取远端", resolved)
		}
		return head, nil
	}
	return "", errors.New("请指定已登记的本地主干、交付目标或对应的远端跟踪引用。跟入父任务请用 parent_version")
}

type replayGraph struct {
	Merges      []string `json:"merges"`
	Tree        string   `json:"result_tree" yaml:"result_tree"`
	Shape       string   `json:"topology" yaml:"topology"`
	ParentDepth int      `json:"parent_depth" yaml:"parent_depth"`
}

// Compare the actual merge trees with Git's automatic results. A hand
// resolution or unrelated merge edit cannot be replayed by rebase-merges.
func (g git) graphShape(base, head string) (string, int, []string, error) {
	raw, e := g.run("rev-list", "--topo-order", "--reverse", "--parents", base+".."+head)
	if e != nil {
		return "", 0, nil, e
	}
	shape := map[string]string{base: "root"}
	var merges []string
	for line := range strings.Lines(raw) {
		row := strings.Fields(line)
		if len(row) < 2 || len(row) > 3 {
			return "", 0, nil, errors.New("重放范围含独立根或多父合并，不能证明语义等价")
		}
		var parents []string
		for _, id := range row[1:] {
			if shape[id] == "" {
				return "", 0, nil, errors.New("合并引入分叉点以外的历史，需单独核实")
			}
			parents = append(parents, shape[id])
		}
		if len(row) == 3 {
			tree, err := g.run("merge-tree", "--write-tree", row[1], row[2])
			actual, readErr := g.run("rev-parse", row[0]+"^{tree}")
			if err != nil || readErr != nil || tree != actual {
				return "", 0, nil, fmt.Errorf("合并提交 %s 含手工解决或额外改动，自动重放可能丢失内容", row[0])
			}
			merges = append(merges, row[0])
		}
		shape[row[0]] = fingerprint(parents)
	}
	return shape[head], len(shape) - 1, merges, nil
}
func (p *syncPlan) analyzeMerges(g git, parent string) error {
	graph := p.Graph
	var e error
	graph.Shape, p.Count, graph.Merges, e = g.graphShape(p.Replay, p.Before)
	if e != nil {
		return e
	}
	graph.Tree, e = g.run("merge-tree", "--write-tree", p.Before, p.Base)
	if e != nil || !objectID(graph.Tree) {
		return errors.New("目标与原历史有冲突，无法预先确认重放后的树")
	}
	if parent != "" {
		first, e := g.run("rev-list", "--first-parent", p.Replay+".."+p.Before)
		graph.ParentDepth = slices.Index(strings.Fields(first), parent)
		if e != nil || graph.ParentDepth < 0 {
			return errors.New("父任务分界不在第一父链上，无法确认来源")
		}
		p.Inherited = len(strings.Fields(first)) - graph.ParentDepth
	}
	p.Reason = "只在本地重放，保留合并拓扑，并核实最终内容和来源边界"
	return nil
}
func (p syncPlan) verifyMerges(g git, head string) (string, error) {
	shape, count, merges, e := g.graphShape(p.Base, head)
	actual, err := g.run("rev-parse", head+"^{tree}")
	if e != nil || err != nil || count != p.Count || shape != p.Graph.Shape || len(merges) != len(p.Graph.Merges) || actual != p.Graph.Tree {
		return "", errors.New("重放后的合并结构或最终内容不符，请核对恢复点")
	}
	if p.Inherited == 0 {
		return "", nil
	}
	after, err := g.rev(head + "~" + strconv.Itoa(p.Graph.ParentDepth))
	if err != nil || !objectID(after) {
		return "", errors.New("无法核实重放后的父任务分界")
	}
	return after, nil
}
