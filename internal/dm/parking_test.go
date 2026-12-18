package dm

import "testing"

func TestParkResume(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	first := s.ok("lead", "task allocate", Object{"confirm": true})
	if first["id"] != "1001" || s.ok("lead", "task allocate", Object{"confirm": true})["id"] != "1002" {
		t.Fatal("number reuse")
	}
	s.create("1001", "web")
	p := s.ok("lead", "task progress", Object{"id": "1001", "revision": 2, "summary": "暂停", "state": "paused"})
	in := Object{"id": "1001", "repo": "web", "revision": p["revision"]}
	x := s.ok("lead", "task park", in)
	in["head"] = x["head"]
	in["confirm"] = true
	in["idle"] = true
	parked := s.ok("lead", "task park", in)
	if exists(s.tree("1001", "web")) || gitTest(t, s.file("repos/web"), "rev-parse", "feat/1001") != x["head"] {
		t.Fatal("released wrong resource")
	}
	in["revision"] = parked["revision"]
	s.ok("lead", "task resume", in)
	if gitTest(t, s.tree("1001", "web"), "rev-parse", "HEAD") != x["head"] {
		t.Fatal("different branch")
	}
}
