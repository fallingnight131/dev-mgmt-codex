package dm

import (
	"errors"
	"slices"
)

// A nil value inherits the project setting. Zero explicitly disables it.
// A budget is advisory. It never grants permission to run cleanup.
type cacheLimits struct {
	Limit   *int64 `json:"limit_bytes,omitempty" yaml:"limit_bytes,omitempty"`
	Reserve *int64 `json:"reserve_bytes,omitempty" yaml:"reserve_bytes,omitempty"`
}
type budgetArgs struct {
	Scope   string       `json:"scope"`
	Limits  *cacheLimits `json:"limits"`
	Plan    string       `json:"plan"`
	Confirm bool         `json:"confirm"`
}
type spaceReport struct {
	cacheLimits
	Available uint64 `json:"available_bytes"`
	Need      int64  `json:"need_bytes"`
	Allocated *int64 `json:"allocated_bytes,omitempty"`
	Release   uint64 `json:"release_bytes"`
	Status    string `json:"status"`
}

func (b cacheLimits) valid() bool {
	return (b.Limit == nil || *b.Limit >= 0) && (b.Reserve == nil || *b.Reserve >= 0)
}
func (b cacheLimits) overlay(local cacheLimits) cacheLimits {
	if local.Limit != nil {
		b.Limit = local.Limit
	}
	if local.Reserve != nil {
		b.Reserve = local.Reserve
	}
	return b
}

func (w *workspace) budgets() (cacheLimits, cacheLimits, error) {
	var project, local cacheLimits
	if w.buildSettings("operations/cache-budget.yaml", &project) != nil || w.buildSettings("local/cache-budget.yaml", &local) != nil ||
		!project.valid() || !local.valid() {
		return project, local, errors.New("请核对项目与本机的缓存预算，字节数不能为负")
	}
	return project, local, nil
}

func cacheBudget(w *workspace, a budgetArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	p, l, e := w.budgets()
	if e != nil {
		return nil, e
	}
	if a.Limits == nil && a.Scope == "" && !a.Confirm {
		return Object{"project": p, "local": l, "effective": p.overlay(l)}, nil
	}
	if w.require("primary", "operations") != nil || a.Limits == nil || !a.Limits.valid() || !slices.Contains([]string{"local", "project"}, a.Scope) {
		return nil, errors.New("调整预算需主会话或运维明确指定 project 或 local 和完整 limits")
	}
	plan := fingerprint([]any{"budget", w.Root, w.Actor, p, l, a.Scope, a.Limits})
	file := "local/cache-budget.yaml"
	if a.Scope == "project" {
		p = *a.Limits
		file = "operations/cache-budget.yaml"
	} else {
		l = *a.Limits
	}
	out := Object{"plan": plan, "project": p, "local": l, "effective": p.overlay(l)}
	if !a.Confirm {
		return out, nil
	}
	if plan != a.Plan {
		return out, errors.New("PLAN_CHANGED 请核实预算范围和本机覆盖")
	}
	return out, w.save(file, a.Limits)
}

func (b cacheLimits) evaluate(free uint64, need int64, used *cacheUsage) spaceReport {
	r := spaceReport{cacheLimits: b, Available: free, Need: need, Status: "ok"}
	required := uint64(need)
	if b.Reserve != nil {
		required += uint64(*b.Reserve)
	}
	if free < required {
		r.Release = required - free
		r.Status = "low_space"
	}
	if used != nil {
		r.Allocated = &used.Allocated
	}
	if b.Limit != nil && *b.Limit > 0 {
		if used != nil && used.Allocated > *b.Limit {
			r.Release = max(r.Release, uint64(used.Allocated-*b.Limit))
			if r.Status == "ok" {
				r.Status = "over_limit"
			}
		} else if (used == nil || used.Skipped > 0) && r.Release == 0 {
			r.Status = "unmeasured"
		}
	}
	return r
}

func (w *workspace) space(need int64) (spaceReport, error) {
	p, l, e := w.budgets()
	if e != nil {
		return spaceReport{}, e
	}
	free, e := cacheFree(w.Root)
	return p.overlay(l).evaluate(free, need, nil), e
}

// Prefer the least disruptive tier, then the cheaper known rebuild, then
// larger recoverable allocations. Count physical links over the entire set.
type cacheSuggestion struct {
	Goal    uint64   `json:"goal_bytes"`
	IDs     []string `json:"ids"`
	Mode    string   `json:"mode"`
	Reclaim int64    `json:"reclaimable_bytes"`
	Enough  bool     `json:"enough"`
}

func suggestCaches(goal uint64, rows []cacheChoice, sizes map[string]cacheMeasure) cacheSuggestion {
	s := cacheSuggestion{Goal: goal}
	choices := slices.DeleteFunc(slices.Clone(rows), func(r cacheChoice) bool { return r.Retain != "" || r.Usage.Allocated == 0 })
	slices.SortStableFunc(choices, func(a, b cacheChoice) int {
		if a.Tier != b.Tier {
			return slices.Index(cacheModes, a.Tier) - slices.Index(cacheModes, b.Tier)
		}
		if a.Cost != b.Cost {
			if b.Cost == 0 || a.Cost > 0 && a.Cost < b.Cost {
				return -1
			}
			return 1
		}
		if a.Usage.Reclaim > b.Usage.Reclaim {
			return -1
		}
		if a.Usage.Reclaim < b.Usage.Reclaim {
			return 1
		}
		return 0
	})
	var all cacheMeasure
	for _, c := range choices {
		all.merge(sizes[c.Entry.ID])
		s.IDs = append(s.IDs, c.Entry.ID)
		if uint64(all.Reclaim) >= goal {
			break
		}
	}
	// Trim completely redundant entries, including files still held outside
	// the selection. Do not add the estimates of overlapping hard links.
	for i := len(s.IDs) - 1; i >= 0; i-- {
		m := sizes[s.IDs[i]]
		loss := m.Reclaim
		for file, n := range m.multi {
			if n < file.links && all.multi[file] == file.links {
				loss += file.bytes
			}
		}
		if loss == 0 || uint64(all.Reclaim-loss) >= goal {
			for file, n := range m.multi {
				all.multi[file] -= n
			}
			all.Reclaim -= loss
			s.IDs[i] = ""
		} else if s.Mode == "" {
			s.Mode = choices[i].Tier
		}
	}
	s.IDs = slices.DeleteFunc(s.IDs, func(id string) bool { return id == "" })
	s.Reclaim, s.Enough = all.Reclaim, uint64(all.Reclaim) >= goal
	return s
}
