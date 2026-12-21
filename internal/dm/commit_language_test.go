package dm

import (
	"path/filepath"
	"testing"
)

func TestCommitUserLanguage(t *testing.T) {
	s := lab(t)
	setupRepos(s, "web")
	s.create("1", "web")
	dir := s.tree("1", "web")
	w := s.workspace("dev-1")
	if w.Config.Commit.Language != "user" {
		t.Fatal("new projects should follow the user's language")
	}
	in := commitRequest()
	write(t, filepath.Join(dir, "main.txt"), "selected")
	for _, title := range []string{"功能(agent): 增加流程", "feat(智能体): 增加流程", "feat(---): 增加流程", "feat(agent):  ", "feat(agent): first\nfix(app): second"} {
		in.Title = title
		_, err := gitCommit(w, in)
		wantError(t, err, "提交格式")
	}
	for _, tc := range []struct{ title, body string }{
		{"feat(agent): 展示智能体工作流程并按权限区分概况和业务记录", "按权限展示可见的记录。"},
		{"feat(agent): Show the agent workflow", "Separate the overview and activity by permission."},
		{"fix(agent): 履歴の表示を修正", "権限に応じて表示を切り替えます。"},
		{"docs(agent): Actualizar el flujo de trabajo", "Describir los permisos de cada vista."},
	} {
		write(t, filepath.Join(dir, "main.txt"), tc.body)
		in.Title, in.Body, in.Confirm = tc.title, tc.body, false
		in.Review = textCommitReview(t, w, in.ID, in.Repo, "main.txt", false)
		preview, e := gitCommit(w, in)
		must(t, e)
		if preview.(Object)["language"] != "user" {
			t.Fatal(preview)
		}
		in.Plan, in.Confirm = preview.(Object)["plan"].(string), true
		_, e = gitCommit(w, in)
		must(t, e)
		if msg := gitTest(t, dir, "log", "-1", "--format=%B"); msg != tc.title+"\n\n"+tc.body {
			t.Fatal(msg)
		}
	}
	// Existing explicit project and repository preferences still apply.
	w.Config.Commit.Language = "zh-CN"
	write(t, filepath.Join(dir, "main.txt"), "edit")
	in.Title, in.Body, in.Confirm = "fix(agent): Check permissions", "Verify the access rules.", false
	_, err := gitCommit(w, in)
	wantError(t, err, "中文")
	in.Language = "en-US"
	in.Review = textCommitReview(t, w, in.ID, in.Repo, "main.txt", false)
	plan, err := gitCommit(w, in)
	must(t, err)
	in.Confirm, in.Plan = true, plan.(Object)["plan"].(string)
	in.Language = "user"
	_, err = gitCommit(w, in)
	wantError(t, err, "PLAN_CHANGED")
	in.Language = "en-US"
	_, err = gitCommit(w, in)
	must(t, err)
	if w.Config.Commit.Language != "zh-CN" {
		t.Fatal("one-off choice changed the project default")
	}
}
