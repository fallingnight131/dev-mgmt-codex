package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
)

// Entries are local, per task/repository and contain only scoped digests.
// A read-only query never creates an approval.
type reviewedMatches struct {
	w    *workspace
	path string
	keys map[string]bool
}

func (r *reviewedMatches) load() (map[string]bool, error) {
	if r == nil {
		return nil, nil
	}
	if r.keys == nil {
		var approvals map[string]bool
		if e := optional(r.w.read(r.path, &approvals)); e != nil {
			return nil, e
		}
		if approvals == nil {
			approvals = map[string]bool{}
		}
		r.keys = approvals
	}
	return r.keys, nil
}

func (s *commitScan) remember(g git, decisions []secretDecision) error {
	if len(decisions) == 0 {
		return nil
	}
	r := g.reviews
	for _, d := range decisions {
		r.keys[s.reuse[d.ID]] = true
	}
	return r.w.save(r.path, r.keys)
}

type matchReviewArgs struct {
	ID        string           `json:"id"`
	Repo      string           `json:"repo"`
	Files     []string         `json:"files"`
	Decisions []secretDecision `json:"decisions"`
	Plan      string           `json:"plan"`
	Confirm   bool             `json:"confirm"`
}

// A preview may run without a commit or a prepared Git index. Compare
// explicitly selected local files to HEAD in the same way as a commit.
func reviewSecrets(w *workspace, a matchReviewArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if len(a.Files) == 0 || safeObject(a) != nil {
		return nil, errors.New("请指定需复核的文件和脱敏依据")
	}
	t, e := w.task(a.ID)
	if e != nil {
		return nil, e
	}
	g, e := w.checkout(t, a.Repo, false)
	if e != nil {
		return nil, e
	}
	if a.Confirm && t.Repos[a.Repo].Owner != w.Actor && w.require("primary", "operations") != nil {
		return nil, errors.New("仅任务负责人、主会话或运维可登记复核")
	}
	head, e := g.rev("HEAD")
	if e != nil {
		return nil, e
	}
	slices.Sort(a.Files)
	scan := newCommitScan(head, commitArgs{}, a.Files)
	for i, name := range a.Files {
		if protected(name) || i > 0 && name == a.Files[i-1] {
			return nil, errors.New("复核路径重复或受保护")
		}
		p, e := within(g.dir, name)
		if e != nil {
			return nil, e
		}
		if e = scan.inspectFile(g, name, p); e != nil {
			return nil, e
		}
	}
	key := fingerprint([]any{a.ID, a.Repo, head, a.Files, scan.findings, scan.reuse, w.Actor})
	out := Object{"findings": scan.findings, "reviewed": scan.known, "plan": key}
	if !a.Confirm {
		return out, nil
	}
	if a.Plan != key {
		return out, errors.New("PLAN_CHANGED 请重新核对当前命中")
	}
	if e = scan.check(a.Decisions, true); e != nil {
		return out, e
	}
	if e = scan.remember(g, a.Decisions); e != nil {
		return out, e
	}
	out["recorded"] = len(a.Decisions)
	return out, nil
}

func (g git) checkedSource(head, name, path string) (string, error) {
	if hash, err := inspectAndHash(path); err == nil {
		return hash, nil
	} else if g.reviews == nil {
		return "", err
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return "", errors.New("预览来源必须为普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	scan := newCommitScan(head, commitArgs{}, []string{name})
	if err = scan.inspect(g, name, data); err != nil {
		return "", err
	}
	if err = scan.check(nil, true); err != nil {
		return "", fmt.Errorf("疑似敏感文件 %s，先用 git review-secrets 复核: %w", name, err)
	}
	return digest(data), nil
}
