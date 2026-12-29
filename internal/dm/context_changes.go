package dm

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Presets are guidance for the caller, never a privilege or requirement
// for a particular executor. Project-specific rules stay independently valid.
type guidance struct {
	Preset       string
	Scenarios    map[string]string
	Repositories map[string]struct {
		Preset    string
		Scenarios map[string]string
	}
}

func (g guidance) resolve(repo, scenario string) Object {
	preset, source := g.Preset, "workspace"
	if v := g.Scenarios[scenario]; scenario != "" && v != "" {
		preset, source = v, "scenario"
	}
	if r, ok := g.Repositories[repo]; repo != "" && ok {
		if r.Preset != "" {
			preset, source = r.Preset, "repository"
		}
		if v := r.Scenarios[scenario]; scenario != "" && v != "" {
			preset, source = v, "repository_scenario"
		}
	}
	if !slices.Contains([]string{"flexible", "standard", "strict"}, preset) {
		preset, source = "standard", "unknown_preset"
	}
	return Object{"preset": preset, "source": source}
}

type briefQuery struct {
	Since    map[string]string `json:"since"`
	Repo     string            `json:"repo"`
	Scenario string            `json:"scenario"`
}
type contextQuery struct {
	byID
	Since map[string]string `json:"since"`
}

// The caller holds the cursor. No global "read" marker and no skipped
// state after a previous response fails to reach the client.
func sections(data Object, since map[string]string) Object {
	cursor := map[string]string{}
	out := Object{}
	for k, v := range data {
		h := fingerprint(v)[:24]
		cursor[k] = h
		if since[k] != h {
			out[k] = v
		}
	}
	for k := range since {
		if cursor[k] == "" && valid(k) == nil {
			out[k] = nil
		}
	}
	out["unchanged"] = len(out) == 0
	out["cursor"] = cursor
	return out
}
func briefChanges(w *workspace, q briefQuery) (any, error) {
	v, e := briefStatus(w, empty{})
	if e != nil {
		return nil, e
	}
	data := v.(Object)
	data["guidance"] = w.Config.Guidance.resolve(q.Repo, q.Scenario)
	if w.instructionSeed(false) != "" {
		data["upgrade"] = "旧版插件模板可用 workspace upgrade 预览。无需重新初始化，确认后仅更新 AGENTS.md。"
	}
	return sections(data, q.Since), nil
}
func contextChanges(w *workspace, q contextQuery) (any, error) {
	v, e := taskContext(w, q.byID)
	if e != nil {
		return nil, e
	}
	data := v.(Object)
	p, e := w.latestProgress(data["task"].(task))
	if e != nil {
		return nil, e
	}
	data["progress"] = p
	var draft checkpoint
	if e = optional(w.read(checkpointPath(q.ID), &draft)); e != nil {
		return nil, e
	}
	if draft.At != "" {
		data["checkpoint"] = draft
	}
	return sections(data, q.Since), nil
}

func (w *workspace) latestProgress(t task) (*progressArgs, error) {
	dir := "tasks/" + t.ID + "/progress"
	path, e := w.db(dir)
	if e != nil {
		return nil, e
	}
	files, e := os.ReadDir(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	latest, name := 0, ""
	for _, f := range files {
		part, _, ok := strings.Cut(f.Name(), "-")
		n, e := strconv.Atoi(part)
		if ok && e == nil && n > latest && n <= t.Rev && !f.IsDir() && strings.HasSuffix(f.Name(), ".yaml") {
			latest, name = n, f.Name()
		}
	}
	if name == "" {
		return nil, nil
	}
	var p struct{ Progress progressArgs }
	if e = w.read(dir+"/"+name, &p); e != nil {
		return nil, e
	}
	if p.Progress.ID != t.ID || p.Progress.Revision+1 != latest {
		return nil, errors.New("进度记录与任务修订号不符")
	}
	return &p.Progress, nil
}
