package dm

import (
	"os"
	"slices"
	"testing"
)

func disputeFixture(t *testing.T) (sandbox, *workspace, conflictArgs) {
	t.Helper()
	s := lab(t)
	s.setup(nil)
	w := s.workspace("lead")
	for _, id := range []string{"a", "b", "free"} {
		x := task{ID: id, Title: id, State: "developing"}
		must(t, x.save(w))
	}
	return s, w, conflictArgs{Type: "requirement", Scope: "title", Evidence: "different labels", Options: []option{
		{Task: "a", Rule: "first", Source: "meeting", Revision: "1", Proposed: "2026-01-01T12:00:00Z"},
		{Task: "b", Rule: "second", Source: "meeting", Revision: "2", Proposed: "2026-02-01T12:00:00Z"},
	}}
}

func TestConflictDeliveryGuards(t *testing.T) {
	s, w, a := disputeFixture(t)
	_, e := reportConflict(s.workspace("unknown"), a)
	wantError(t, e, "职责")
	for _, modify := range []func(*conflictArgs){
		func(x *conflictArgs) { x.Evidence = sampleAssignment + "sample-secret" },
		func(x *conflictArgs) { x.Type = "invalid" },
		func(x *conflictArgs) { x.Options[0].Task = "none" },
		func(x *conflictArgs) { x.Options[1].Task = "a" },
	} {
		bad := a
		bad.Options = slices.Clone(a.Options)
		modify(&bad)
		_, e := reportConflict(w, bad)
		wantError(t, e, "")
	}
	_, e = reportConflict(rejectRecord(t, w, "conflicts/history", 1), a)
	wantError(t, e, errInterrupted.Error())
	out, e := reportConflict(w, a)
	must(t, e)
	d := out.(dispute)
	if d.Recommended != "b" || d.Choice != "" || d.State != "pending" {
		t.Fatal(d)
	}
	wantError(t, w.deliveryClear("b"), "复验")
	must(t, w.deliveryClear("free"))
	decision := decisionArgs{ID: d.ID, Choice: "b", Confirm: true, Revision: d.Revision, Reason: "confirmed by user"}
	_, e = resolveConflict(s.workspace("ops"), decision)
	wantError(t, e, "职责")
	for _, modify := range []func(*decisionArgs){
		func(x *decisionArgs) { x.ID = "not-a-case" },
		func(x *decisionArgs) { x.ID = "case-missing" },
		func(x *decisionArgs) { x.Choice = "absent" },
		func(x *decisionArgs) { x.Reason = "api_key=" + "invalid-example" },
		func(x *decisionArgs) { x.Retest = "premature" },
		func(x *decisionArgs) { x.Revision++ },
	} {
		bad := decision
		modify(&bad)
		_, e = resolveConflict(w, bad)
		wantError(t, e, "")
	}
	_, e = resolveConflict(rejectRecord(t, w, "conflicts/history", 1), decision)
	wantError(t, e, errInterrupted.Error())
	for _, pair := range [][2]string{{"defer", "deferred"}, {"separate", "separate"}, {"b", "decided"}} {
		decision.Choice = pair[0]
		out, e = resolveConflict(w, decision)
		must(t, e)
		d = out.(dispute)
		if d.State != pair[1] {
			t.Fatal(d)
		}
		wantError(t, w.deliveryClear("a"), "复验")
		decision.Revision = d.Revision
	}
	decision.Retest = "both task branches checked"
	_, e = resolveConflict(w, decision)
	must(t, e)
	must(t, w.deliveryClear("a"))
	decision.Revision++
	_, e = resolveConflict(w, decision)
	wantError(t, e, "已解决")
	file := "state/conflicts/" + d.ID + ".yaml"
	brokenRecord(t, w, file, func() error { _, e := reportConflict(w, a); return e })
	must(t, w.save(file, dispute{ID: "case-other"}))
	_, e = listConflicts(w, empty{})
	wantError(t, e, "无效")
	wantError(t, w.filterDisputes(&composition{}, map[string]string{}), "无效")
}

func TestConflictPreviewProtection(t *testing.T) {
	_, w, a := disputeFixture(t)
	w.Config.Conflict.Requirement = "earliest"
	w.Config.Conflict.Recommended = "earliest"
	a.Discards = true
	out, e := reportConflict(w, a)
	must(t, e)
	d := out.(dispute)
	if d.State != "pending" || d.Recommended != "a" || d.Choice != "" {
		t.Fatal("discarding work bypassed confirmation")
	}
	one := composition{Tasks: []inputTask{{ID: "a"}}}
	blocked := map[string]string{}
	must(t, w.filterDisputes(&one, blocked))
	if len(blocked) != 0 || len(one.Tasks) != 1 {
		t.Fatal("blocked an isolated task")
	}
	next := []inputTask{{ID: "a", Depends: []string{"new"}}, {ID: "free"}, {ID: "b"}}
	c := composition{Tasks: next}
	must(t, w.filterDisputes(&c, blocked))
	if len(c.Tasks) != 1 || c.Tasks[0].ID != "free" || blocked["a"] == "" || blocked["b"] == "" {
		t.Fatal(c, blocked)
	}
	v := previewState{Current: &version{ID: "previous", Input: composition{Tasks: []inputTask{{ID: "a", Depends: []string{"prior"}}}}}}
	must(t, w.save(previewFile, v))
	c.Tasks = next
	must(t, w.filterDisputes(&c, blocked))
	if len(c.Tasks) != 2 || !slices.Equal(c.Tasks[0].Depends, []string{"prior"}) || c.Tasks[1].ID != "free" {
		t.Fatal("preview did not retain the last unambiguous input")
	}
	brokenRecord(t, w, previewFile, func() error { c.Tasks = next; return w.filterDisputes(&c, blocked) })
	decision := decisionArgs{ID: d.ID, Revision: d.Revision, Choice: "a", Reason: "reviewed", Confirm: true}
	_, e = resolveConflict(rejectRecord(t, w, "memory/current/decisions", 1), decision)
	wantError(t, e, errInterrupted.Error())
	wantError(t, w.deliveryClear("a"), "复验")
	a.Discards = false
	out, e = reportConflict(w, a)
	must(t, e)
	if current := out.(dispute); current.State != "decided" || current.Choice != "a" {
		t.Fatal(current)
	}
	c.Tasks = next
	blocked = map[string]string{}
	must(t, w.filterDisputes(&c, blocked))
	if len(blocked) != 0 || len(c.Tasks) != 3 {
		t.Fatal(c)
	}
	a.Options[0].Proposed = a.Options[1].Proposed
	out, e = reportConflict(w, a)
	must(t, e)
	if tied := out.(dispute); tied.State != "pending" || tied.Recommended != "" {
		t.Fatal("ambiguous time produced an automatic decision")
	}
}

func TestConflictInventory(t *testing.T) {
	s, w, _ := disputeFixture(t)
	brokenRecord(t, w, previewFile, func() error { _, e := listConflicts(w, empty{}); return e })
	for _, id := range []string{"../external", "missing"} {
		must(t, w.save(previewFile, previewState{Conflicts: []string{id}}))
		_, e := listConflicts(w, empty{})
		wantError(t, e, "")
	}
	must(t, w.save("state/conflicts/merge-1.yaml", collision{ID: "merge-1", Repo: "web", Paths: []string{"title.txt"}}))
	must(t, w.save(previewFile, previewState{Conflicts: []string{"merge-1"}}))
	got := s.ok("lead", "conflict list", nil)
	if len(got["merge"].([]any)) != 1 || len(got["reports"].([]any)) != 0 {
		t.Fatal(got)
	}
	p := s.file(meta + "/state/conflicts")
	must(t, os.Rename(p, p+".original"))
	_, e := w.disputes()
	if !os.IsNotExist(e) {
		t.Fatal(e)
	}
	linkDir(t, t.TempDir(), p)
	_, e = w.disputes()
	wantError(t, e, "链接")
}
