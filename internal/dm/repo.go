package dm

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

type delivery struct {
	Platform     string `json:"platform"`
	PushRemote   string `json:"push_remote" yaml:"push_remote"`
	Source       string `json:"source_branch" yaml:"source_branch"`
	TargetRemote string `json:"target_remote" yaml:"target_remote"`
	Target       string `json:"target_branch" yaml:"target_branch"`
}
type repository struct {
	Name             string                    `json:"name"`
	Path             string                    `json:"path"`
	Description      string                    `json:"description"`
	Responsibilities []string                  `json:"responsibilities"`
	Depends          []string                  `json:"depends_on" yaml:"depends_on"`
	Primary          string                    `json:"primary_branch" yaml:"primary_branch"`
	Remote           string                    `json:"primary_remote" yaml:"primary_remote"`
	Base             string                    `json:"base"`
	Delivery         delivery                  `json:"delivery"`
	Overrides        map[string]map[string]any `json:"overrides"`
}
type reference struct {
	Path        string `json:"path"`
	Description string `json:"description"`
	Access      string `json:"access"`
	Location    string `json:"location"`
}
type catalog struct {
	Repos      map[string]repository `json:"repositories" yaml:"repositories"`
	References map[string]reference  `json:"references"`
}

func (w *workspace) catalog() (catalog, error) {
	var c catalog
	err := w.read("repositories.yaml", &c)
	if c.Repos == nil {
		c.Repos = map[string]repository{}
	}
	if c.References == nil {
		c.References = map[string]reference{}
	}
	return c, err
}
func (w *workspace) original(r repository, check bool) (git, error) {
	p := w.Root
	if r.Path != "." {
		var err error
		p, err = w.path(r.Path)
		if err != nil {
			return git{}, err
		}
		first := strings.Split(filepath.ToSlash(r.Path), "/")[0]
		if slices.Contains([]string{meta, "worktrees", "references", "artifacts"}, strings.ToLower(first)) {
			return git{}, errors.New("不能将参考仓库、工作树或管理目录登记为原仓库")
		}
	}
	g := w.git(p)
	if err := g.root(); err != nil {
		return g, err
	}
	common, err := g.common()
	if err != nil {
		return g, err
	}
	if !samePath(common, filepath.Join(p, ".git")) {
		return g, errors.New("需要原仓库根目录")
	}
	if check {
		b, err := g.branch()
		if err != nil {
			return g, err
		}
		if b != r.Primary {
			return g, fmt.Errorf("原仓库 %s 未在登记主分支 %s", r.Path, r.Primary)
		}
	}
	return g, nil
}
func (w *workspace) repo(id string) (repository, git, error) {
	c, err := w.catalog()
	if err != nil {
		return repository{}, git{}, err
	}
	r, ok := c.Repos[id]
	if !ok {
		return r, git{}, fmt.Errorf("内部仓库 %s 未登记", id)
	}
	g, err := w.original(r, true)
	return r, g, err
}
func (g git) baseRef(base string) (string, error) {
	if err := g.branchName(base); err != nil {
		return "", err
	}
	remotes, err := g.remotes()
	if err != nil {
		return "", err
	}
	local := "refs/heads/" + base
	for _, name := range remotes {
		if strings.HasPrefix(base, name+"/") {
			if id, e := g.rev(local); e != nil {
				return "", e
			} else if id != "" {
				return "", errors.New("本地分支与远端基线同名，有歧义")
			}
			return "refs/remotes/" + base, nil
		}
	}
	return local, nil
}

// Only a verified tracking ref can be offered as the remote version of a
// local development baseline. Never infer a remote from a similar name.
func (r repository) fetchRef(g git, base, ref string) (string, error) {
	if strings.HasPrefix(ref, "refs/remotes/") {
		return ref, nil
	}
	if r.Remote == "" {
		return "", nil
	}
	if base == r.Primary {
		return "refs/remotes/" + r.Remote + "/" + base, nil
	}
	if base != r.Base {
		return "", nil
	}
	info, err := g.run("for-each-ref", "--format=%(refname)%00%(upstream)", ref)
	if err != nil {
		return "", err
	}
	local, upstream, _ := strings.Cut(info, "\x00")
	if local != ref || !strings.HasPrefix(upstream, "refs/remotes/") || strings.Contains(upstream, "\n") {
		return "", nil
	}
	return upstream, nil
}
func (g git) inspect(remote string) (Object, error) {
	if err := g.root(); err != nil {
		return nil, err
	}
	refs, err := g.run("for-each-ref", "--format=%(refname) %(objectname)", "refs/heads", "refs/remotes")
	if err != nil {
		return nil, err
	}
	worktrees, err := g.run("worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	branch, err := g.branch()
	if err != nil {
		return nil, err
	}
	head, err := g.rev("HEAD")
	if err != nil {
		return nil, err
	}
	clean, err := g.clean(false)
	if err != nil {
		return nil, err
	}
	names, err := g.remotes()
	if err != nil {
		return nil, err
	}
	result := Object{"branch": branch, "head": head, "dirty": !clean, "remotes": names,
		"worktrees": worktrees, "local_refs": strings.Split(refs, "\n")}
	if remote != "" {
		branches, err := g.remoteBranches(remote)
		if err != nil {
			return nil, err
		}
		result["remote_heads"] = branches
	}
	return result, nil
}

type inspectArgs struct {
	Path   string `json:"path"`
	Remote string `json:"remote"`
}

func inspectRepo(w *workspace, a inspectArgs) (any, error) {
	p := w.Root
	if a.Path != "." {
		var err error
		p, err = w.path(a.Path)
		if err != nil {
			return nil, err
		}
	}
	return w.git(p).inspect(a.Remote)
}

func (w *workspace) validateRepo(r *repository, probe bool) error {
	g, err := w.original(*r, false)
	if err != nil {
		return err
	}
	if r.Primary == "" {
		r.Primary = "main"
	}
	if r.Base == "" {
		r.Base = r.Primary
	}
	if err := g.branchName(r.Primary); err != nil {
		return err
	}
	if err := g.branchName(r.Base); err != nil {
		return err
	}
	names, err := g.remotes()
	if err != nil {
		return err
	}
	if len(names) == 1 && r.Remote == "" {
		r.Remote = names[0]
	}
	if len(names) > 0 && !slices.Contains(names, r.Remote) {
		return errors.New("请选择 primary_remote")
	}
	if probe && r.Remote != "" {
		heads, err := g.remoteBranches(r.Remote)
		if err != nil {
			return err
		}
		if len(heads) > 0 && heads[r.Primary] == "" {
			return fmt.Errorf("远端没有 refs/heads/%s，请让用户选择已有分支", r.Primary)
		}
	}
	id, err := g.rev("refs/heads/" + r.Primary)
	if err != nil {
		return err
	}
	if id != "" {
		return nil
	}
	current, err := g.branch()
	if err != nil {
		return err
	}
	if current == r.Primary {
		return nil
	}
	remoteID, err := g.rev("refs/remotes/" + r.Remote + "/" + r.Primary)
	if err != nil {
		return err
	}
	if remoteID == "" {
		return fmt.Errorf("本地缺少主分支 %s 的可用引用，未自动拉取", r.Primary)
	}
	return nil
}
func switchPrimary(g git, r repository) error {
	branch, err := g.branch()
	if err != nil {
		return err
	}
	if branch == r.Primary {
		return nil
	}
	if err = g.idle(); err != nil {
		return err
	}
	clean, err := g.clean(false)
	if err != nil {
		return err
	}
	if !clean {
		return fmt.Errorf("保留 %s 的未完成工作，请先执行 task adopt", r.Path)
	}
	sha, err := g.rev("refs/heads/" + r.Primary)
	if err != nil {
		return err
	}
	if sha == "" {
		if _, err = g.run("branch", "--track", r.Primary, "refs/remotes/"+r.Remote+"/"+r.Primary); err != nil {
			return err
		}
	}
	_, err = g.run("switch", "--no-overwrite-ignore", r.Primary)
	return err
}
