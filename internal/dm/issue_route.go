package dm

import (
	"errors"
	"slices"
	"strings"
)

type routeArgs struct {
	ID     string  `json:"id"`
	Ticket *ticket `json:"ticket"`
}

func sameTicket(a, b *ticket) bool {
	return a != nil && b != nil && a.Platform == b.Platform && a.Project == b.Project && a.Number == b.Number
}

func (w *workspace) lookupIssue(a routeArgs) (*issue, error) {
	x := a.Ticket
	if x == nil {
		if a.ID == "" {
			return nil, nil // Pasted text or an unregistered request.
		}
		i, err := w.issue(a.ID)
		return &i, err
	}
	if a.ID != "" || strings.TrimSpace(x.Platform) == "" || strings.TrimSpace(x.Project) == "" || strings.TrimSpace(x.Number) == "" || (x.URL != "" && !publicLink(x.URL)) || safeObject(x) != nil {
		return nil, errors.New("请用本地问题 ID 或已核实的平台、项目、编号定位工单")
	}
	all, err := w.issues()
	if err != nil {
		return nil, err
	}
	var found *issue
	for _, i := range all {
		if !sameTicket(i.Ticket, x) {
			continue
		}
		if found != nil || (x.URL != "" && i.Ticket.URL != x.URL) {
			return nil, errors.New("同一工单的关联记录或链接有歧义，请先核实")
		}
		found = &i
	}
	return found, nil
}

func openTask(t task) bool {
	return slices.Contains([]string{"pending", "developing", "paused", "blocked", "ready", "delivered"}, t.State)
}

func canRoute(t task) bool {
	if !openTask(t) {
		return false
	}
	for _, r := range t.Repos {
		if !r.Retired {
			return true
		}
	}
	return false
}

// Neither ticket text nor title similarity is authorization to start work.
// Expose the actual delivery context for the Agent's recommendation.
func routeIssue(w *workspace, a routeArgs) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	i, err := w.lookupIssue(a)
	if err != nil {
		return nil, err
	}
	all, err := w.tasks()
	if err != nil {
		return nil, err
	}
	candidates := []Object{}
	for _, t := range all {
		if !openTask(t) {
			continue
		}
		linked := i != nil && (slices.Contains(i.Tasks, t.ID) || slices.Contains(t.Issues, i.ID))
		repos := Object{}
		for id, r := range t.Repos {
			if !r.Retired {
				repos[id] = Object{"branch": r.Branch, "base": r.Base, "target": r.Delivery.Target, "owner": r.Owner, "parked": r.Parked != "", "merged": r.Merged, "pushed": r.Pushed, "review": r.Review, "review_state": r.ReviewState}
			}
		}
		candidates = append(candidates, Object{"id": t.ID, "title": t.Title, "state": t.State, "revision": t.Rev, "summary": t.Summary, "repositories": repos, "from_task": t.Parent, "linked": linked})
	}
	return Object{"issue": i, "candidates": candidates}, nil
}

type linkArgs struct {
	ID           string `json:"id"`
	Revision     int    `json:"revision"`
	Task         string `json:"task"`
	TaskRevision int    `json:"task_revision"`
	Confirm      bool   `json:"confirm"`
}

func linkIssue(w *workspace, a linkArgs) (any, error) {
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	t, err := w.task(a.Task)
	if err != nil {
		return nil, err
	}
	if err = w.taskRole(t, "primary"); err != nil {
		return nil, err
	}
	if err = stale(a.TaskRevision, t.Rev); err != nil {
		return nil, err
	}
	if !openTask(t) {
		return nil, errors.New("只能归入未完结且可用的任务")
	}
	i, err := w.issue(a.ID)
	if err != nil {
		return nil, err
	}
	if err = stale(a.Revision, i.Revision); err != nil {
		return nil, err
	}
	if !slices.Contains(i.Tasks, t.ID) {
		i.Tasks = append(i.Tasks, t.ID)
	} else if slices.Contains(t.Issues, i.ID) {
		return i, nil
	}
	return w.storeIssue(i, t.ID)
}
