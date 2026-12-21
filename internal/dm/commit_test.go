package dm

import (
	"path/filepath"
	"testing"
)

func textCommitReview(t *testing.T, w *workspace, id, repo, name string, staged bool) commitReview {
	t.Helper()
	got, err := precommit(w, precommitArgs{id, repo})
	must(t, err)
	v := got.(commitInventory)
	r := commitReview{Scope: v.Scope, Cleanup: "核实文本改动，没有临时输出或废弃分支", Split: "单个文本变更，可独立回退"}
	for path, f := range v.Changes {
		if !f.Protected && (path != name || staged && f.Worktree != "") {
			r.Remaining = append(r.Remaining, reviewGroup{"keep", []string{path}, "保留用户所选范围外的修改"})
		}
	}
	return r
}

func (s sandbox) commit(id, repo, name string) Object {
	s.t.Helper()
	in := Object{"id": id, "repo": repo, "files": []string{name}, "title": "feat(app): 添加测试功能", "body": "实现所需功能并核实范围。", "verification": "已核对文本内容和预期路径"}
	in["review"] = textCommitReview(s.t, s.workspace("dev-"+id), id, repo, name, false)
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
	w := s.workspace("dev-1")
	s.refused("dev-1", "git commit", in, "PRECOMMIT_REQUIRED")
	in["review"] = textCommitReview(t, w, "1", "web", "main.txt", false)
	s.refused("dev-1", "git commit", in, "具体验证")
	in["verification"] = "已对照索引和工作树中的文本差异"
	s.refused("dev-1", "git commit", in, "部分暂存")
	in["files"] = []string{"new.txt"}
	in["review"] = textCommitReview(t, w, "1", "web", "new.txt", false)
	p := s.ok("dev-1", "git commit", in)
	write(t, filepath.Join(dir, "new.txt"), "newer")
	in["confirm"] = true
	in["plan"] = p["plan"]
	s.refused("dev-1", "git commit", in, "REVIEW_CHANGED")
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
	in["review"] = textCommitReview(t, w, "1", "web", "main.txt", true)
	p = s.ok("dev-1", "git commit", in)
	in["plan"] = p["plan"]
	in["confirm"] = true
	s.ok("dev-1", "git commit", in)
	if gitTest(t, dir, "show", "HEAD:main.txt") != "staged" || content(t, filepath.Join(dir, "main.txt")) != "working" {
		t.Fatal("partial lost")
	}
}
