package dm

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func sampleImage(t *testing.T, p string, n uint8) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 20, 15))
	img.Set(5, 5, color.RGBA{n, 0, 0, 255})
	f, e := os.Create(p)
	must(t, e)
	must(t, png.Encode(f, img))
	must(t, f.Close())
}
func TestAssets(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	p := s.file("结果.png")
	sampleImage(t, p, 12)
	save := Object{"id": "one", "task": "1", "scene": "评分表", "source": "demo v1", "files": []string{"结果.png"}, "reviewed": true}
	v := s.ok("dev-1", "artifact save", save)
	s.ok("dev-1", "artifact save", save)
	sampleImage(t, p, 13)
	s.fail("dev-1", "artifact save", save)
	save["id"] = "two"
	save["source"] = "demo v2"
	s.ok("dev-1", "artifact save", save)
	compared := s.ok("lead", "artifact compare", Object{"left": "one", "right": "two"})
	if compared["rendered"] != true {
		t.Fatal(compared)
	}
	baseline := Object{"sample": Object{"id": "reference", "artifact": "one", "scope": "评分表", "conditions": "同一测试数据"}}
	s.fail("lead", "artifact baseline", baseline)
	baseline["confirm"] = true
	s.ok("lead", "artifact baseline", baseline)
	s.fail("lead", "artifact baseline", baseline)
	s.ok("lead", "artifact deliver", Object{"id": "two", "confirm": true})
	original := v["files"].([]any)[0].(Object)["path"].(string)
	sampleImage(t, s.file(original), 0)
	s.fail("lead", "artifact deliver", Object{"id": "one", "confirm": true})
	if s.ok("lead", "artifact list", Object{"verify": true})["issues"].(Object)["one"] == nil {
		t.Fatal("tampering missed")
	}
	w, e := openWorkspace(s.dir, "lead")
	must(t, e)
	if _, e = w.pinSamples([]string{"reference"}); e == nil {
		t.Fatal("altered sample accepted")
	}
}
func TestAcceptance(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	useLegacySelection(s)
	for _, id := range []string{"1", "2"} {
		s.create(id, "web")
		write(t, filepath.Join(s.tree(id, "web"), id+".txt"), "old")
		s.ok("dev-"+id, "acceptance request", Object{"task": id, "criteria": "正确输出", "cases": []string{"导出"}, "requires_output": id == "1"})
	}
	s.ok("ops", "preview watch", Object{"once": true})
	b := s.ok("ops", "acceptance start", nil)["active"].(Object)
	batch := b["id"].(string)
	old := b["preview"].(Object)["id"]
	if len(b["tasks"].(Object)) != 2 {
		t.Fatal(b)
	}
	s.fail("ops", "acceptance start", nil)
	write(t, filepath.Join(s.tree("1", "web"), "1.txt"), "v2")
	if s.refresh()["status"] != "frozen" {
		t.Fatal("missing freeze")
	}
	s.ok("dev-1", "acceptance request", Object{"task": "1", "criteria": "复验", "cases": []string{"复验"}})
	write(t, filepath.Join(s.tree("1", "web"), "1.txt"), "latest")
	if v := s.refresh(); v["status"] != "frozen" || content(t, s.preview("web", "1.txt")) != "old" {
		t.Fatal(v)
	}
	result := Object{"batch": batch, "task": "1", "outcome": "passed", "evidence": "导出结果正确"}
	s.fail("dev-1", "acceptance result", result)
	write(t, s.file("output.txt"), "sample")
	x := s.ok("dev-1", "artifact save", Object{"task": "1", "scene": "导出", "batch": batch, "files": []string{"output.txt"}, "source": "v1", "reviewed": true})
	result["artifacts"] = []any{x["id"]}
	s.ok("dev-1", "acceptance result", result)
	finish := Object{"batch": batch, "jobs_stopped": true}
	s.fail("ops", "acceptance finish", finish)
	s.ok("dev-2", "acceptance result", Object{"batch": batch, "task": "2", "outcome": "failed", "evidence": "标题异常"})
	state := s.ok("ops", "acceptance finish", finish)
	if state["queued"] != float64(1) || content(t, s.preview("web", "1.txt")) != "latest" {
		t.Fatal(state)
	}
	s.ok("ops", "preview refresh", Object{"version": old, "confirm": true})
	if content(t, s.preview("web", "1.txt")) != "old" {
		t.Fatal("pinned version not restored")
	}
	if s.ok("ops", "acceptance start", nil)["active"] != nil {
		t.Fatal("stale version should not start")
	}
	s.refresh()
	s.ok("ops", "acceptance start", nil)
}
