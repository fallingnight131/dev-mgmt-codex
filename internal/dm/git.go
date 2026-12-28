package dm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type gitOutput func(*exec.Cmd) ([]byte, error)

type git struct {
	external   func(func() error) error
	dir, index string
	who        *identity
	output     gitOutput
	reviews    *reviewedMatches
}

func at(p string) git                 { return git{dir: p, output: (*exec.Cmd).Output} }
func (w *workspace) git(p string) git { return git{dir: p, output: w.gitOutput, external: w.external} }

// A linked checkout shares the process runner, never an alternate index or author.
func (g git) checkoutAt(p string) git  { return git{dir: p, output: g.output, external: g.external} }
func (g git) as(who identity) git      { g.who = &who; return g }
func (g git) withIndex(idx string) git { g.index = idx; return g }

var remoteURL = regexp.MustCompile(`(?i)\b(?:https?|ssh)://\S+`)

const keyMaterial = `-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----|\b(?:gh[pousr]_|github_pat_|glpat-|sk-(?:proj-)?)\w[\w-]{16,}`

// An empty dotenv assignment ends at the newline. In particular, do not
// consume the name of the next assignment and miss its actual value.
var secret = regexp.MustCompile(`(?im)` + keyMaterial + `|(?:password|passwd|api[_-]?key|access[_-]?token|client[_-]?secret|private[_-]?key)["']?[ \t]*(?:=[ \t]*["']?|[:=]\s*["']|:\s*)[a-z0-9_+/.-]{8,}|authorization:\s*(?:bearer|basic)\s+\S+`)

func scrub(b []byte) string {
	if secret.Match(b) {
		return "[已隐藏敏感输出]"
	}
	s := remoteURL.ReplaceAllString(strings.TrimSpace(string(b)), "[remote]")
	if len(s) > 600 {
		s = s[:600] + "…"
	}
	return s
}
func safeText(values ...string) error {
	for _, v := range values {
		if secret.MatchString(v) {
			return errors.New("疑似秘密，先脱敏再保存")
		}
	}
	return nil
}
func protected(name string) bool {
	for _, n := range strings.Split(strings.ToLower(filepath.ToSlash(name)), "/") {
		if slices.Contains([]string{".git", ".dev-mgmt", ".ssh", ".aws", ".netrc", ".npmrc", ".pypirc", ".env", "id_rsa", "id_ed25519", "credentials", "credentials.json", "secrets.json", "node_modules", "target", "dist", "__pycache__", ".venv"}, n) {
			return true
		}
		if strings.HasPrefix(n, ".env.") && !slices.Contains([]string{".env.example", ".env.sample", ".env.template"}, n) {
			return true
		}
		if slices.Contains([]string{".pem", ".key", ".pfx", ".p12", ".keystore", ".log", ".jks"}, filepath.Ext(n)) {
			return true
		}
	}
	return false
}
func inspectContent(path string) error { _, err := inspectAndHash(path); return err }
func inspectAndHash(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("不是普通文件 %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	reader := io.TeeReader(f, hash)
	b := make([]byte, 128*1024+512)
	for left := 0; ; {
		n, err := reader.Read(b[left:])
		if secret.Match(b[:left+n]) {
			return "", fmt.Errorf("疑似敏感文件，请脱敏或从范围中排除 %s", path)
		}
		if errors.Is(err, io.EOF) {
			return hex.EncodeToString(hash.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
		total := left + n
		left = min(total, 512)
		copy(b, b[total-left:total])
	}
}
func gitEnv() []string {
	// The CLI chooses pathspec semantics per command. Inheriting a caller's
	// literal mode disables root migration exclusions and Git's own stash paths.
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_NAMESPACE", "GIT_OBJECT_DIRECTORY",
			"GIT_LITERAL_PATHSPECS", "GIT_GLOB_PATHSPECS", "GIT_NOGLOB_PATHSPECS", "GIT_ICASE_PATHSPECS",
			"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
			"GIT_NO_LAZY_FETCH", "GIT_AUTHOR_DATE", "GIT_COMMITTER_DATE", "GIT_EDITOR", "GIT_TERMINAL_PROMPT", "GIT_OPTIONAL_LOCKS", "GCM_INTERACTIVE", "LC_ALL", "GIT_MERGE_AUTOEDIT", "GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS":
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_EDITOR=true", "GIT_OPTIONAL_LOCKS=0", "GIT_MERGE_AUTOEDIT=no", "LC_ALL=C")
}
func (g git) exec(input []byte, args ...string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// Stash builds its own :(literal) pathspecs. A global literal flag would
	// prevent it from cleaning newly stashed untracked files.
	prefix := []string{"--no-pager", "-c", "core.quotePath=false"}
	// check-ignore rejects magic pathspecs, including the literal flag.
	if slices.Contains([]string{"ls-files", "add", "diff", "restore", "commit", "ls-tree"}, args[0]) {
		prefix = append(prefix, "--literal-pathspecs")
	}
	cmd := exec.CommandContext(ctx, "git", append(prefix, args...)...)
	cmd.Dir = g.dir
	cmd.Env = gitEnv()
	if g.who != nil {
		if err := g.who.check(); err != nil {
			return nil, -1, err
		}
		cmd.Env = append(cmd.Env, "GIT_AUTHOR_NAME="+g.who.Name, "GIT_AUTHOR_EMAIL="+g.who.Email, "GIT_COMMITTER_NAME="+g.who.Name, "GIT_COMMITTER_EMAIL="+g.who.Email)
	}
	if g.index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+g.index)
	}
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	var out []byte
	var err error
	if g.external != nil && slices.Contains([]string{"ls-remote", "push", "fetch"}, args[0]) {
		err = g.external(func() error { var e error; out, e = g.output(cmd); return e })
	} else {
		out, err = g.output(cmd)
	}
	if err != nil {
		code := -1
		if cmd.ProcessState != nil {
			code = cmd.ProcessState.ExitCode()
		}
		return out, code, fmt.Errorf("git %s (%s): %w %s", args[0], g.dir, err, scrub(stderr.Bytes()))
	}
	return out, 0, nil
}
func (g git) run(args ...string) (string, error) {
	b, _, err := g.exec(nil, args...)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", errors.New("Git 数据含非 UTF-8 路径，已停止")
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}
func (g git) rev(ref string) (string, error) {
	out, status, err := g.exec(nil, "rev-parse", "--quiet", "--verify", "--end-of-options", ref+"^{commit}")
	if status == 1 {
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}
func (g git) branch() (string, error) {
	out, status, err := g.exec(nil, "symbolic-ref", "-q", "HEAD")
	if status == 1 {
		return "", nil
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "refs/heads/"), err
}
func (g git) branchName(b string) error {
	if b == "" || b == "HEAD" || b == "@" || strings.HasPrefix(b, "-") || strings.HasPrefix(b, "refs/") {
		return errors.New("无效分支名")
	}
	_, err := g.run("check-ref-format", "refs/heads/"+b)
	return err
}
func (g git) root() error {
	top, err := g.run("rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if !samePath(top, g.dir) {
		return fmt.Errorf("不是 Git 仓库根 %s", g.dir)
	}
	return nil
}
func samePath(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}
func (g git) common() (string, error) {
	return g.run("rev-parse", "--path-format=absolute", "--git-common-dir")
}
func (g git) idle() error {
	dir, err := g.run("rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	for _, p := range []string{"rebase-merge", "rebase-apply", "MERGE_HEAD", "REVERT_HEAD", "CHERRY_PICK_HEAD", "BISECT_START", "sequencer", "index.lock"} {
		if exists(filepath.Join(dir, p)) {
			return fmt.Errorf("Git 操作尚未结束 %s", p)
		}
	}
	if unmerged, err := g.run("ls-files", "-u", "-z"); err != nil {
		return err
	} else if unmerged != "" {
		return errors.New("存在未解决冲突")
	}
	return nil
}
func (g git) clean(ignored bool) (bool, error) {
	args := []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=none"}
	if ignored {
		args = append(args, "--ignored=matching")
	}
	out, err := g.run(args...)
	return out == "", err
}
func (g git) ancestor(a, b string) (bool, error) {
	_, code, err := g.exec(nil, "merge-base", "--is-ancestor", a, b)
	if code == 1 {
		return false, nil
	}
	return code == 0, err
}
func (g git) remotes() ([]string, error) {
	s, err := g.run("remote")
	return strings.Fields(s), err
}
func (g git) remoteHash(remote string, push bool) (string, error) {
	names, err := g.remotes()
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(remote, "-") || !slices.Contains(names, remote) {
		return "", errors.New("远端未登记")
	}
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	url, err := g.run(append(args, remote)...)
	if err != nil {
		return "", err
	}
	if strings.Contains(url, "\n") || url == "" {
		return "", errors.New("远端地址不唯一")
	}
	return digest([]byte(url)), nil
}
func (g git) remoteBranches(remote string) (map[string]string, error) {
	if _, err := g.remoteHash(remote, false); err != nil {
		return nil, err
	}
	b, err := g.run("ls-remote", "--heads", remote)
	if err != nil {
		return nil, err
	}
	heads := map[string]string{}
	for _, line := range strings.Split(b, "\n") {
		if sha, name, ok := strings.Cut(line, "\trefs/heads/"); ok {
			heads[name] = sha
		}
	}
	return heads, nil
}
func paths(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}
