package dm

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gofrs/flock"
	"go.yaml.in/yaml/v3"
)

const meta = ".dev-mgmt"

//go:embed workspace.yaml
var defaults []byte

type workspace struct {
	isolatedCheckout bool
	external         func(func() error) error
	Root, Actor      string
	Config           config
	// Keep external effects local to each CLI invocation and its checkouts.
	gitOutput  gitOutput
	saveRecord func(string, any) error
}
type config struct {
	Guidance guidance
	Version  int
	Git      struct {
		Sync     string `yaml:"sync_strategy"`
		Template string `yaml:"personal_branch"`
	}
	Preview struct {
		LegacyRefresh *bool `yaml:"auto_refresh"`
		Watch         bool  `yaml:"watch_user_saves"`
		Uncommitted   bool  `yaml:"include_uncommitted"`
	}
	Commit struct {
		Language     string
		Format       string
		Body         bool `yaml:"require_body"`
		commitPolicy `yaml:",inline"`
	}
	Acceptance struct {
		Max         int  `yaml:"max_concurrency"`
		Freeze      bool `yaml:"freeze_version"`
		Environment string
	}
	Artifacts struct {
		Retention struct {
			Requested bool `yaml:"keep_user_requested"`
			Failure   bool `yaml:"keep_failure_evidence"`
			Count     int  `yaml:"auto_acceptance_keep_last"`
		}
	}
	Conflict struct {
		Requirement string
		Recommended string `yaml:"recommended_priority"`
	}
	Operations struct {
		Default string `yaml:"default_profile"`
	}
	Secrets  struct{ Enabled bool }
	Figures  figurePolicy   `yaml:"figures"`
	Rotation rotationConfig `yaml:"session_rotation"`
}

func now() string               { return time.Now().UTC().Format(time.RFC3339Nano) }
func token() string             { b := make([]byte, 16); rand.Read(b); return hex.EncodeToString(b) }
func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// The same record can be read back into either a typed struct or an object
// map. Canonicalize object key order before comparing plans and receipts.
func fingerprint(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var obj any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err = d.Decode(&obj); err != nil {
		panic(err)
	}
	canonical, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return digest(canonical)
}
func sumFile(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func exists(p string) bool { _, err := os.Lstat(p); return !errors.Is(err, fs.ErrNotExist) }
func canonical(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
func openWorkspace(p, actor string) (*workspace, error) {
	root, err := canonical(p)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() || filepath.Dir(root) == root {
		return nil, errors.New("工作区必须是具体项目目录")
	}
	if actor != "" {
		if err := valid(actor); err != nil {
			return nil, err
		}
	}
	return &workspace{Root: root, Actor: actor, gitOutput: at(root).output, saveRecord: saveYAML}, nil
}
func (w *workspace) initialized() bool {
	p, err := w.path(meta, "workspace.yaml")
	return err == nil && exists(p)
}

var identifier = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.-]*$`)

func valid(ids ...string) error {
	for _, s := range ids {
		if !identifier.MatchString(s) || len(s) > 150 || !portable(s) {
			return errors.New("无效 ID，请使用字母、数字、中文、点、连字符或下划线")
		}
	}
	return nil
}
func portable(s string) bool {
	return utf8.ValidString(s) && s != "" && s != "." && s != ".." && filepath.IsLocal(s) && !strings.EqualFold(s, ".git") &&
		!strings.HasSuffix(s, ".") && !strings.HasSuffix(s, " ") && !strings.ContainsAny(s, "/\\:<>\"|?*") && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Every subpath may originate in a hand-edited YAML file. Refuse links, including
// junctions, rather than trusting a lexical prefix comparison.
func within(base string, parts ...string) (string, error) {
	p := base
	for _, part := range parts {
		if !filepath.IsLocal(part) {
			return "", errors.New("需要工作区相对路径")
		}
		for _, piece := range strings.Split(filepath.ToSlash(part), "/") {
			if !portable(piece) {
				return "", fmt.Errorf("不安全的路径 %q", part)
			}
			p = filepath.Join(p, piece)
			st, err := os.Lstat(p)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return "", err
			}
			if err == nil && st.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
				return "", fmt.Errorf("不能穿过链接或特殊文件 %s", p)
			}
		}
	}
	return p, nil
}
func (w *workspace) path(parts ...string) (string, error) { return within(w.Root, parts...) }
func (w *workspace) db(parts ...string) (string, error) {
	return within(w.Root, append([]string{meta}, parts...)...)
}
func (w *workspace) rel(p string) string { r, _ := filepath.Rel(w.Root, p); return filepath.ToSlash(r) }

func atomic(p string, b []byte) error {
	return replaceFile(p, b, nil)
}

// Complete permissions before making a new file visible. A failed write,
// sync or ACL change must leave the previous version at its original path.
func replaceFile(p string, b []byte, prepare func(string) error) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".dm-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if prepare != nil {
		if err = prepare(f.Name()); err != nil {
			return err
		}
	}
	return os.Rename(f.Name(), p)
}
func seed(path string, data []byte) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return atomic(path, data)
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("已有非普通文件 %s", path)
	}
	return nil
}
func readYAML(p string, dst any) error {
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if err = yaml.Unmarshal(b, dst); err != nil {
		return fmt.Errorf("配置 %s 无效: %w", filepath.Base(p), err)
	}
	return nil
}
func saveYAML(p string, v any) error {
	data, err := encodeYAML(v)
	if err != nil {
		return err
	}
	return atomic(p, data)
}
func encodeYAML(v any) ([]byte, error) {
	var data bytes.Buffer
	enc := yaml.NewEncoder(&data)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}
func (w *workspace) read(name string, dst any) error {
	path, err := w.db(name)
	if err != nil {
		return err
	}
	return readYAML(path, dst)
}
func optional(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
func (w *workspace) save(name string, value any) error {
	path, err := w.db(name)
	if err != nil {
		return err
	}
	return w.saveRecord(path, value)
}
func (w *workspace) write(name string, text string) error {
	path, err := w.db(name)
	if err != nil {
		return err
	}
	return atomic(path, []byte(text))
}
func acquire(path string) (func(), error) { return acquireMode(path, false) }
func (w *workspace) readerLease(name string) (func(), error) {
	path, e := w.db("state", name+".lock")
	if e != nil {
		return nil, e
	}
	return acquireMode(path, true)
}
func acquireMode(path string, shared bool) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	l := flock.New(path)
	attempt := l.TryLock
	if shared {
		attempt = l.TryRLock
	}
	ok, err := attempt()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("BUSY 资源正在使用 %s", filepath.Base(path))
	}
	return func() { _ = l.Unlock() }, nil
}
func (w *workspace) lock(name string) (func(), error) {
	p, err := w.db("state", name+".lock")
	if err != nil {
		return nil, err
	}
	return acquire(p)
}
func (w *workspace) readConfig() error {
	var c config
	c.Git.Template = "local/{alias}" // Protect legacy personal branches, never create them.
	if err := yaml.Unmarshal(defaults, &c); err != nil {
		return err
	}
	// Absence in pre-upgrade projects means retain the existing workflow.
	c.Guidance = guidance{Preset: "standard"}
	if err := w.read("workspace.yaml", &c); err != nil {
		return err
	}
	if c.Version != 1 || c.Acceptance.Max < 1 || !c.Acceptance.Freeze || (c.Acceptance.Environment != "preview" && c.Acceptance.Environment != "instance") {
		return errors.New("需要 v1 配置、正数并发上限、版本冻结及 instance 或 preview 验收环境")
	}
	if (c.Git.Sync != "rebase" && c.Git.Sync != "merge") || !strings.Contains(c.Git.Template, "{alias}") || c.Artifacts.Retention.Count < 0 {
		return errors.New("同步策略、个人主干模板或成果保留数量无效")
	}
	if c.Figures.DraftDays < 0 || c.Figures.DraftDays > 36500 || c.Figures.IdleDays < 0 || c.Figures.IdleDays > 36500 || c.Figures.Recent < 0 {
		return errors.New("图册归档天数需为 0 至 36500，保留数量不能为负")
	}
	if c.Preview.LegacyRefresh != nil && !*c.Preview.LegacyRefresh {
		c.Preview.Watch = false
	}
	c.Acceptance.Environment = "instance"
	w.Config = c
	return nil
}
