package dm

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestPrune(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	useLegacySelection(s)
	s.create("1", "web")
	var all []string
	for i := 1; i <= 4; i++ {
		write(t, filepath.Join(s.tree("1", "web"), "main.txt"), fmt.Sprint(i))
		v := s.refresh()["current"].(Object)
		all = append(all, v["id"].(string))
	}
	old := s.ok("ops", "preview prune", nil)
	if len(old["candidates"].(Object)) != 2 {
		t.Fatal(old)
	}
	s.ok("dev-1", "acceptance request", Object{"task": "1", "criteria": "检查首版", "cases": []string{"回归"}, "version": all[0]})
	s.fail("ops", "preview prune", Object{"plan": old["plan"], "confirm": true})
	p := s.ok("ops", "preview prune", nil)
	if len(p["candidates"].(Object)) != 1 {
		t.Fatal(p)
	}
	s.ok("ops", "preview prune", Object{"plan": p["plan"], "confirm": true})
	s.fail("ops", "preview refresh", Object{"version": all[1], "confirm": true})
	s.ok("ops", "preview refresh", Object{"version": all[0], "confirm": true})
	if content(t, s.preview("web", "main.txt")) != "1" {
		t.Fatal("lost pinned version")
	}
}
