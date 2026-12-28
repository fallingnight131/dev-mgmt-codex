package dm

import (
	"fmt"
	"os"
	"strings"
)

type pictureTransfer struct {
	lines  []string
	digest string
	gaps   bool
}

// Recompute at prepare, accept and before archiving. Retain the full digest
// but keep the handover short even for a very large gallery.
func (w *workspace) pictureHandover(x session) (pictureTransfer, error) {
	var out pictureTransfer
	a, e := w.figures()
	if e != nil {
		return out, e
	}
	m, e := w.captures()
	if e != nil {
		return out, e
	}
	pending := w.waitingFor(m, x.ID)
	var checks []string
	for _, c := range pending {
		preserved := false
		if c.SHA != "" && c.Path == c.staged() {
			if path, e := w.path(c.Path); e == nil {
				if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() {
					sha, e := sumFile(path)
					preserved = e == nil && sha == c.SHA
				}
			}
		}
		checks = append(checks, fingerprint([]any{c, preserved}))
		out.gaps = out.gaps || !preserved
	}
	if len(pending) > 0 {
		out.lines = append(out.lines, fmt.Sprintf("- %d 项待核实，请查 figure inbox。未保全原件时保留原会话。", len(pending)))
	}
	for _, id := range keys(a.Figures) {
		f := a.Figures[id]
		for _, v := range f.Versions {
			if v.State == "archived" {
				continue
			}
			own := v.Session == x.ID || v.Shown[x.ID] != "" || x.Task != "" && f.Task == x.Task
			if !own && x.Role != "primary" {
				continue
			}
			row := w.figureRow(a, f, v)
			if row.Availability == "removed" {
				continue
			}
			state := v.State
			if reason := w.figureDrift(v); v.State != "stale" && reason != "" {
				state = "pending · " + reason
			}
			if row.Warning != "" {
				state += " · " + row.Warning
				if own {
					out.gaps = true
				}
			}
			checks = append(checks, fingerprint([]any{row, state}))
			if len(out.lines) < 60 {
				out.lines = append(out.lines, fmt.Sprintf("- %s · %s · %s · %s", f.ref(v.Number), strings.ReplaceAll(f.Title, "`", ""), state, v.Origin))
			}
		}
	}
	if len(checks) > 0 {
		out.lines = append(out.lines, fmt.Sprintf("共 %d 条，请用 figure find 核对实际原件和待核实项。图册入口 artifacts/figures/index.html。", len(checks)))
		out.digest = fingerprint(checks)
	}
	return out, nil
}
func (w *workspace) pictureClear(x session) error {
	pics, err := w.pictureHandover(x)
	if err != nil {
		return err
	}
	if pics.gaps {
		return fmt.Errorf("旧会话仍有待处理图片，请核实 figure inbox 和原件后再归档")
	}
	return nil
}
func (w *workspace) figureStatus(result Object) {
	a, e := w.figures()
	if e != nil {
		result["figure_error"] = e.Error()
		return
	}
	m, e := w.captures()
	if e != nil {
		result["figure_error"] = e.Error()
		return
	}
	scope := w.Actor
	if w.require("primary") == nil {
		scope = ""
	}
	counts := map[string]int{}
	for _, f := range a.Figures {
		for _, v := range f.Versions {
			counts[v.State]++
		}
	}
	info := Object{"count": len(a.Figures), "states": counts, "inbox": len(m.waiting(scope)), "capture_inline": w.Config.Figures.Capture}
	if len(a.Figures) > 0 {
		info["gallery"] = figureDir + "/index.html"
	}
	result["figures"] = info
}
