package dm

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

const identityFile = "local/git-identities.yaml"

type identity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}
type library struct {
	Identities map[string]identity `json:"identities"`
}
type binding struct {
	Identity string `json:"identity"`
}
type bindings struct {
	Default string             `json:"default_identity" yaml:"default_identity"`
	Repos   map[string]binding `json:"repositories" yaml:"repositories"`
	Alias   string             `json:"personal_branch_alias,omitempty" yaml:"personal_branch_alias,omitempty"`
}

func (i identity) check() error {
	left, right, ok := strings.Cut(i.Email, "@")
	if !ok || left == "" || right == "" || strings.Contains(right, "@") || i.Name == "" || i.Name != strings.TrimSpace(i.Name) ||
		strings.ContainsAny(i.Name+i.Email, "<>") || strings.IndexFunc(i.Name+i.Email, unicode.IsControl) >= 0 || strings.IndexFunc(i.Email, unicode.IsSpace) >= 0 {
		return errors.New("无效的提交姓名或邮箱")
	}
	return nil
}
func (i identity) verify(g git) error {
	for _, field := range []string{"GIT_AUTHOR_IDENT", "GIT_COMMITTER_IDENT"} {
		got, err := g.as(i).run("var", field)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(got, i.Name+" <"+i.Email+"> ") {
			return errors.New("Git 实际身份不一致")
		}
	}
	return nil
}

// The library outlives a marketplace upgrade. Never put it in a versioned
// plugin directory, or create a second library when an older one exists.
func identityPath() (string, error) {
	const file = "git-identities.yaml"
	if dir := os.Getenv("DEV_MGMT_HOME"); dir != "" {
		if !filepath.IsAbs(dir) {
			return "", errors.New("DEV_MGMT_HOME 需要绝对路径")
		}
		if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
			return "", errors.New("无效身份库目录")
		}
		return within(dir, file)
	}
	home, err := os.UserHomeDir()
	root := os.Getenv("CODEX_HOME")
	if root == "" {
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".codex")
	}
	if !filepath.IsAbs(root) {
		return "", errors.New("CODEX_HOME 需要绝对路径")
	}
	if info, e := os.Lstat(root); e == nil && !info.IsDir() {
		return "", errors.New("无效 Codex 目录")
	}
	path, err := within(root, "dev-mgmt", file)
	if err != nil || home == "" {
		return path, err
	}
	legacy, err := within(home, meta, file)
	if err != nil || !exists(legacy) {
		return path, err
	}
	if exists(path) {
		return "", errors.New("发现新旧两份 Git 身份库，请用 DEV_MGMT_HOME 指定要使用的目录")
	}
	return legacy, nil
}
func loadLibrary() (library, error) {
	p, err := identityPath()
	if err != nil {
		return library{}, err
	}
	return readLibrary(p)
}
func readLibrary(p string) (library, error) {
	l := library{}
	err := optional(readYAML(p, &l))
	if l.Identities == nil {
		l.Identities = map[string]identity{}
	}
	return l, err
}

type addPerson struct {
	ID string `json:"id"`
	identity
	Replace bool `json:"replace"`
	Confirm bool `json:"confirm"`
}

func addIdentity(_ *workspace, a addPerson) (any, error) {
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	if err := valid(a.ID); err != nil {
		return nil, err
	}
	if err := a.check(); err != nil {
		return nil, err
	}
	p, err := identityPath()
	if err != nil {
		return nil, err
	}
	unlock, err := acquire(p + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	l, err := readLibrary(p)
	if err != nil {
		return nil, err
	}
	if prev, ok := l.Identities[a.ID]; ok && prev != a.identity && !a.Replace {
		return nil, errors.New("修改共享身份影响所有引用项目，请先确认 replace=true")
	}
	l.Identities[a.ID] = a.identity
	return Object{"id": a.ID}, saveYAML(p, l)
}
func listIdentities(w *workspace, _ empty) (any, error) {
	l, err := loadLibrary()
	if err != nil {
		return nil, err
	}
	var b bindings
	if err = optional(w.read(identityFile, &b)); err != nil {
		return nil, err
	}
	return Object{"library": l, "project": b}, nil
}
func lookup(id string) (identity, error) {
	l, err := loadLibrary()
	if err != nil {
		return identity{}, err
	}
	i, ok := l.Identities[id]
	if !ok {
		return identity{}, errors.New("未选择有效提交身份，请检查 identity list")
	}
	return i, i.check()
}

type usePerson struct {
	ID      string `json:"id"`
	Repo    string `json:"repo"`
	Alias   string `json:"alias"`
	Confirm bool   `json:"confirm"`
}

func useIdentity(w *workspace, a usePerson) (any, error) {
	if err := approval(a.Confirm); err != nil {
		return nil, err
	}
	if err := w.require("primary"); err != nil {
		return nil, err
	}
	_, err := lookup(a.ID)
	if err != nil {
		return nil, err
	}
	var b bindings
	if err = optional(w.read(identityFile, &b)); err != nil {
		return nil, err
	}
	if a.Repo != "" {
		if err = valid(a.Repo); err != nil {
			return nil, err
		}
		if a.Alias != "" {
			return nil, errors.New("个人别名按项目设置")
		}
		if b.Repos == nil {
			b.Repos = map[string]binding{}
		}
		b.Repos[a.Repo] = binding{a.ID}
	} else {
		b.Default = a.ID
		if a.Alias != "" && a.Alias != b.Alias {
			if b.Alias != "" && exists(filepath.Join(w.Root, meta, "state", "preview.yaml")) {
				return nil, errors.New("请先迁移已有个人主干")
			}
			b.Alias = a.Alias
		}
		if err = valid(b.Alias); b.Alias != "" && err != nil {
			return nil, fmt.Errorf("请显式提供有效 alias: %w", err)
		}
	}
	return b, w.save(identityFile, b)
}
func (w *workspace) person(repo, oneTime string) (identity, error) {
	var b bindings
	if err := optional(w.read(identityFile, &b)); err != nil {
		return identity{}, err
	}
	if oneTime != "" {
		return lookup(oneTime)
	}
	if x, ok := b.Repos[repo]; ok {
		return lookup(x.Identity)
	}
	return lookup(b.Default)
}

// An optional pre-0.8 binding protects a custom branch. New identities do not need an alias.
func (w *workspace) legacyBranch() (string, error) {
	var b bindings
	if err := w.read(identityFile, &b); err != nil {
		return "", err
	}
	if b.Alias == "" {
		return "", nil
	}
	if err := valid(b.Alias); err != nil {
		return "", errors.New("请先选择个人主干别名")
	}
	return strings.ReplaceAll(w.Config.Git.Template, "{alias}", b.Alias), nil
}
