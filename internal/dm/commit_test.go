package dm

import (
	"path/filepath"
	"testing"
)

func (s sandbox) commit(id, repo, name string) Object {
	s.t.Helper()
	in := Object{"id": id, "repo": repo, "files": []string{name}, "title": "feat(app): 添加测试功能", "body": "实现所需功能并核实范围。", "verification": "测试通过"}
	p := s.ok("dev-"+id, "git commit", in)
	in["confirm"] = true
	in["plan"] = p["plan"]
	return s.ok("dev-"+id, "git commit", in)
}
func TestCommit(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	write(t, filepath.Join(dir, "main.txt"), "staged")
	gitTest(t, dir, "add", "main.txt")
	write(t, filepath.Join(dir, "main.txt"), "working")
	write(t, filepath.Join(dir, "new.txt"), "new")
	in := Object{"id": "1", "repo": "web", "files": []string{"main.txt"}, "title": "feat(app): 测试", "body": "测试部分暂存", "verification": "已检查"}
	s.fail("dev-1", "git commit", in)
	in["files"] = []string{"new.txt"}
	p := s.ok("dev-1", "git commit", in)
	write(t, filepath.Join(dir, "new.txt"), "newer")
	in["confirm"] = true
	in["plan"] = p["plan"]
	s.fail("dev-1", "git commit", in)
	s.commit("1", "web", "new.txt")
	if gitTest(t, dir, "show", "HEAD:main.txt") != "base" || gitTest(t, dir, "show", ":main.txt") != "staged" {
		t.Fatal("index leak")
	}
	if gitTest(t, dir, "log", "-1", "--format=%ae %ce") != "test@example.invalid test@example.invalid" {
		t.Fatal("wrong identity")
	}
	delete(in, "files")
	in["staged"] = true
	in["confirm"] = false
	p = s.ok("dev-1", "git commit", in)
	in["plan"] = p["plan"]
	in["confirm"] = true
	s.ok("dev-1", "git commit", in)
	if gitTest(t, dir, "show", "HEAD:main.txt") != "staged" || content(t, filepath.Join(dir, "main.txt")) != "working" {
		t.Fatal("partial lost")
	}
}
