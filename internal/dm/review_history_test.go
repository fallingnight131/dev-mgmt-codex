package dm

import (
	"strings"
	"testing"
)

func TestMultipleDeliveryRounds(t *testing.T) {
	s, _, _ := remoteSandbox(t)
	w := s.workspace("lead")
	p := s.tree("1", "web")
	v1 := changeCommit(t, p, "feature", "one")
	s.publish("1")
	tr := s.task("1").Repos["web"]
	old := reviewArgs{ID: "1", Repo: "web", Platform: "gitlab", URL: "https://example.invalid/team/project/-/merge_requests/533", Source: tr.Delivery.Source, Target: "main", Head: v1, State: "merged", Merged: v1, Evidence: "API GET"}
	_, e := recordReview(w, old)
	must(t, e)
	v2 := changeCommit(t, p, "feature", "two")
	s.publish("1")
	next := old
	next.URL = "https://example.invalid/team/project/-/merge_requests/550"
	next.Head = v2
	next.State = "open"
	next.Merged = ""
	next.Pipeline = &pipelineRecord{ID: "15", Head: v1, Status: "running"}
	_, e = recordReview(w, next)
	wantError(t, e, "流水线")
	next.Pipeline.Head = v2
	_, e = recordReview(w, next)
	must(t, e)
	r := s.task("1")
	if got := r.Repos["web"]; got.Merged != "" || got.ReviewHead != v2 || got.Review != next.URL {
		t.Fatal(got)
	}
	_, e = recordReview(w, next)
	must(t, e)
	if r.Rev != s.task("1").Rev {
		t.Fatal("duplicate changed revision")
	}
	_, e = recordReview(w, old)
	wantError(t, e, "回执")
	next.Pipeline.Status = "success"
	_, e = recordReview(w, next)
	must(t, e)
	out := s.ok("lead", "git reviews", Object{"id": "1", "repo": "web"})
	if !strings.HasSuffix(out["current"].(string), "/550") || len(out["reviews"].(Object)) != 2 {
		t.Fatal(out)
	}
	events, e := w.reviewEvents("1", "web")
	must(t, e)
	if len(events) != 3 || events[0].Merged != v1 || events[2].Pipeline.Status != "success" {
		t.Fatal(events)
	}
	bad := next
	bad.URL = "https://example.invalid/team/project/-/merge_requests/551"
	bad.Select = true
	_, e = recordReview(w, bad)
	must(t, e)
	bad.Merged = v1
	_, e = recordReview(w, bad)
	wantError(t, e, "未合入")
}
func TestReviewIndexMigratesPointer(t *testing.T) {
	s, _, _ := remoteSandbox(t)
	w := s.workspace("lead")
	item := s.task("1")
	tr := item.Repos["web"]
	tr.Pushed = tr.Start
	tr.Review = "https://example.invalid/team/project/pull/3"
	tr.ReviewState = "closed"
	tr.ReviewHead = tr.Start
	tr.ReviewTarget = "main"
	must(t, item.save(w))
	input := taskRepoQuery{"1", "web"}
	out, e := listReviews(w, input)
	must(t, e)
	if len(out.(Object)["reviews"].(map[string][]reviewRecord)) != 1 {
		t.Fatal(out)
	}
	incoming := reviewArgs{ID: "1", Repo: "web", Source: tr.Delivery.Source, Platform: "github", Target: "main", Head: tr.Pushed, State: "open", URL: "https://example.invalid/team/project/pull/4", Evidence: "API"}
	_, e = recordReview(w, incoming)
	must(t, e)
	list, e := w.reviewEvents("1", "web")
	must(t, e)
	if len(list) != 2 || !list[0].Legacy {
		t.Fatal(list)
	}
	for _, link := range []string{"bad", "https://example.invalid/a/../pull/9", "https://example.invalid/a/issues/4"} {
		_, _, e = reviewID("github", link)
		wantError(t, e, "")
	}
	_, e = listReviews(w, taskRepoQuery{"1", "none"})
	wantError(t, e, "未登记")
	_, e = listReviews(w, taskRepoQuery{"none", "web"})
	wantError(t, e, "")
}

func TestReviewBoundPipeline(t *testing.T) {
	f := forge{request: forgeArgs{Platform: "gitlab", Project: "team/web", Host: "example.invalid", Number: 550}}
	tr := &taskRepo{Delivery: delivery{Source: "feat/1", Target: "main"}, Pushed: strings.Repeat("c", 40)}
	record := apiRecord{IID: 550, Web: "https://example.invalid/team/web/-/merge_requests/550", Source: "feat/1", Target: "main", SHA: tr.Pushed, SourceID: 1, TargetID: 1, State: "opened", HeadPipeline: &pipelineInfo{ID: 53, SHA: tr.Pushed, Status: "running", Web: "https://example.invalid/team/web/-/pipelines/53"}}
	a, e := f.normalize(record, tr)
	must(t, e)
	if a.Pipeline == nil || a.Pipeline.ID != "53" || a.Pipeline.Status != "running" || a.Pipeline.URL != record.HeadPipeline.Web {
		t.Fatal(a)
	}
	record.HeadPipeline.SHA = strings.Repeat("d", 40)
	a, e = f.normalize(record, tr)
	must(t, e)
	if a.Pipeline != nil {
		t.Fatal("pipeline belongs to a different change")
	}
	record.HeadPipeline.SHA = tr.Pushed
	record.HeadPipeline.Web = "https://elsewhere.invalid/new"
	a, e = f.normalize(record, tr)
	must(t, e)
	if a.Pipeline.URL != "" {
		t.Fatal("unrelated host")
	}
}

func TestDependencyAfterNewRound(t *testing.T) {
	s, repo, _ := remoteSandbox(t)
	w := s.workspace("lead")
	a, b := s.tree("1", "web"), s.tree("2", "web")
	first := changeCommit(t, a, "a", "first")
	s.publish("1")
	s.derive("1", "2", "")
	changeCommit(t, b, "b", "second")
	v2 := changeCommit(t, a, "a", "old mr update")
	s.publish("1")
	gitTest(t, repo, "merge", "--squash", "feat/1")
	gitTest(t, repo, "commit", "-qm", "A squash")
	base := gitTest(t, repo, "rev-parse", "HEAD")
	gitTest(t, repo, "push", "origin", "main")
	s.receiptFor("1", v2, "main", "merged", base)
	v3 := changeCommit(t, a, "a", "later mr")
	s.publish("1")
	child := s.task("2").Repos["web"]
	check := func(tip string, want bool) {
		t.Helper()
		child.Origin.Tip = tip
		yes, e := w.sourceLanded("web", child, w.git(b), base)
		must(t, e)
		if yes != want {
			t.Fatalf("%s => %v", tip, yes)
		}
	}
	check(first, true)
	check(v2, true)
	check(v3, false)
	if old := s.task("1").Repos["web"]; old.Merged != "" || old.Pushed != v3 {
		t.Fatal(old)
	}
	sync := Object{"id": "2", "repo": "web", "strategy": "rebase", "base_id": base, "replay_from": first, "confirm": true}
	s.ok("dev-2", "git sync", sync)
	if gitTest(t, b, "diff", "--name-only", "main...HEAD") != "b" || gitTest(t, a, "rev-parse", "HEAD") != v3 {
		t.Fatal("wrong scope")
	}
	events, e := w.reviewEvents("1", "web")
	must(t, e)
	entry := events[0]
	file := s.file(meta + "/" + reviewFolder("1", "web") + fingerprint(entry.reviewArgs) + ".yaml")
	write(t, file, strings.ReplaceAll(content(t, file), v2, v3))
	_, e = w.reviewEvents("1", "web")
	wantError(t, e, "原始记录")
	_, e = listReviews(s.workspace("missing"), taskRepoQuery{"1", "web"})
	if e == nil {
		t.Fatal("unbound access")
	}
}
