package dm

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestPrune(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	var all []string
	for i := 1; i <= 4; i++ {
		write(t, filepath.Join(s.tree("1", "web"), "main.txt"), fmt.Sprint(i))
		all = append(all, s.files("web", "1").ID)
	}
	old := s.ok("ops", "preview prune", nil)
	if len(old["candidates"].(Object)) != 2 {
		t.Fatal(old)
	}
	s.ok("dev-1", "acceptance request", Object{"instance_id": "release", "task": "1", "criteria": "检查首版", "cases": []string{"回归"}, "version": all[0]})
	s.fail("ops", "preview prune", Object{"plan": old["plan"], "confirm": true})
	p := s.ok("ops", "preview prune", nil)
	if len(p["candidates"].(Object)) != 1 {
		t.Fatal(p)
	}
	s.ok("ops", "preview prune", Object{"plan": p["plan"], "confirm": true})
	target := runTarget{ID: "history", Source: runSource{Kind: "saved", Version: all[1]}, FilesOnly: []string{"web"}}
	s.fail("ops", "ops plan", Object{"targets": []runTarget{target}})
	target.Source.Version = all[0]
	applyTargets(s, "start", target)
	if content(t, s.file("worktrees/integration/history/web/main.txt")) != "1" {
		t.Fatal("lost pinned version")
	}
}
