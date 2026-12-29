package dm

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Editions belong to the signed-off handover, never to a mutable topic
// folder. The ticket binds the edition and its human-readable inventory.
type researchEdition struct {
	Topic string         `json:"topic"`
	Files []researchFile `json:"files"`
}

type researchFile struct {
	Path     string `json:"path"`
	Hash     string `json:"sha256" yaml:"sha256"`
	Snapshot string `json:"snapshot"`
}

func researchReference(name string) bool {
	return strings.HasPrefix(name, "docs/research/") || strings.HasPrefix(name, "artifacts/experiments/") ||
		name == "调研.md" || name == "技术可行性验证.md" || name == "技术验证.md"
}

func (v *researchEdition) marker() string {
	if v.Topic == "" {
		return "任务成果 · " + fingerprint(v)
	}
	return "完结调研 · " + v.Topic + " · " + fingerprint(v)
}

func (v *researchEdition) valid() bool {
	if v.Topic != "" && !portable(v.Topic) || safeObject(v) != nil {
		return false
	}
	for _, f := range v.Files {
		if _, err := hex.DecodeString(f.Hash); err != nil || len(f.Hash) != 64 || !resultReference(f.Path) ||
			protected(f.Path) || f.Snapshot != researchSnapshot(f.Path, f.Hash) {
			return false
		}
	}
	return true
}

// Share the existing Markdown history. Store selected attachments as
// non-executable blobs, retaining the original name in the inventory.
func researchSnapshot(name, hash string) string {
	suffix := ".bin"
	if strings.EqualFold(filepath.Ext(name), ".md") {
		suffix = ".md"
	}
	if researchReference(name) {
		return meta + "/history/research/" + hash + suffix
	}
	return meta + "/history/results/" + hash + suffix
}

func (w *workspace) researchPaths(topic string, refs []string) ([]string, error) {
	var paths []string
	for _, file := range []string{"调研.md", "技术验证.md"} {
		p, err := w.path("docs", "research", topic, file)
		if err != nil {
			return nil, err
		}
		if exists(p) {
			paths = append(paths, w.rel(p))
		}
	}
	// Directory references remain links. Never recursively capture a data
	// set, credentials, weights or paths found inside a document.
	for _, ref := range refs {
		name := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(ref)), "./")
		if !researchReference(name) {
			continue
		}
		name = strings.TrimSuffix(name, "/")
		p, err := w.path(name)
		if err != nil || protected(name) {
			return nil, errors.New("请核对调研资料的相对路径，不能包含受保护文件或链接")
		}
		info, err := os.Lstat(p)
		if err != nil {
			return nil, fmt.Errorf("调研引用不可用 %s: %w", name, err)
		}
		if !info.IsDir() {
			paths = append(paths, name)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

func (w *workspace) freezeResearch(t task, topic string, n *handoverNote) (*researchEdition, error) {
	if n.ResearchTopic != "" {
		if t.ResearchTopic != "" && n.ResearchTopic != t.ResearchTopic {
			return nil, errors.New("调研主题与登记不符，请核对任务及来源")
		}
		topic = n.ResearchTopic
	}
	// A v0.14 task run in the primary session may have no binding or
	// declared topic. Use a real, explicitly referenced topic document.
	if t.ResearchTopic == "" && n.ResearchTopic == "" && len(t.Repos) == 0 {
		for _, ref := range n.References {
			name := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(ref)), "./")
			parts := strings.Split(name, "/")
			if len(parts) == 4 && strings.HasPrefix(name, "docs/research/") && (parts[3] == "调研.md" || parts[3] == "技术验证.md") {
				if p, e := w.path(name); e == nil && exists(p) {
					topic = parts[2]
					break
				}
			}
		}
	}
	if topic == "" && len(n.Files) == 0 {
		return nil, nil
	}
	var paths []string
	if topic != "" {
		if !portable(topic) || safeText(topic) != nil {
			return nil, errors.New("请核实调研主题目录")
		}
		var err error
		paths, err = w.researchPaths(topic, n.References)
		if err != nil {
			return nil, err
		}
	}
	return w.freezeFiles(topic, paths, n)
}

// Only explicitly selected files in managed output directories qualify.
// Never traverse a directory or treat arbitrary references as input.
func resultReference(name string) bool {
	return researchReference(name) || strings.HasPrefix(name, "docs/") || strings.HasPrefix(name, "artifacts/")
}

func (w *workspace) freezeFiles(topic string, paths []string, n *handoverNote) (*researchEdition, error) {
	for _, name := range n.Files {
		paths = append(paths, strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(name)), "./"))
	}
	slices.Sort(paths)
	v := &researchEdition{Topic: topic, Files: []researchFile{}}
	for _, name := range slices.Compact(paths) {
		file, err := w.pinResearch(name)
		if err != nil {
			return nil, err
		}
		v.Files = append(v.Files, file)
		n.References = append(n.References, name+" → "+file.Snapshot)
	}
	n.References = append(n.References, v.marker())
	return v, nil
}

func (w *workspace) pinResearch(name string) (researchFile, error) {
	var result researchFile
	src, err := w.path(name)
	if err != nil || protected(name) || !resultReference(name) {
		return result, errors.New("不能留存受保护的调研资料")
	}
	hash, err := inspectAndHash(src)
	if err != nil {
		return result, err
	}
	dst, err := w.path(researchSnapshot(name, hash))
	if err != nil {
		return result, err
	}
	if !exists(dst) {
		tmp := dst + "." + token() + ".tmp"
		if err = copyNew(src, tmp); err != nil {
			return result, err
		}
		defer os.Remove(tmp)
		if actual, e := sumFile(tmp); e != nil || actual != hash {
			return result, errors.New("复制期间调研成果已变化，请重新核对")
		}
		if err = publishHandover(tmp, dst); err != nil && !errors.Is(err, os.ErrExist) {
			return result, err
		}
	}
	if !matchesResearchFile(dst, hash) {
		return result, errors.New("已保存的调研版本有变化，请保留现场并核实")
	}
	return researchFile{Path: name, Hash: hash, Snapshot: w.rel(dst)}, nil
}

func matchesResearchFile(path, hash string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	actual, err := sumFile(path)
	return err == nil && actual == hash
}

// Before accepting desktop receipts, changes to the final draft require a
// new handover. Later edits to a live document never invalidate a release.
func (w *workspace) checkResearchSources(v *researchEdition) error {
	refs := make([]string, 0, len(v.Files))
	for _, f := range v.Files {
		p, err := w.path(f.Path)
		if err != nil || !matchesResearchFile(p, f.Hash) {
			return errors.New("调研原件已变化，请重新核对并提取交接")
		}
		if researchReference(f.Path) {
			refs = append(refs, f.Path)
		}
	}
	if v.Topic == "" {
		return nil
	}
	current, err := w.researchPaths(v.Topic, refs)
	if err != nil || !slices.Equal(current, refs) {
		return errors.New("调研文件范围已变化，请重新核对并提取交接")
	}
	return nil
}

func (w *workspace) verifyResearch(note string, v *researchEdition) error {
	text, err := os.ReadFile(note)
	if err != nil || !strings.Contains(string(text), v.marker()) || !v.valid() {
		return errors.New("调研版本与交接清单不符")
	}
	return w.verifyResearchFiles(v)
}

func (w *workspace) verifyResearchFiles(v *researchEdition) error {
	for _, file := range v.Files {
		p, err := w.path(file.Snapshot)
		if err != nil || !matchesResearchFile(p, file.Hash) {
			return errors.New("调研快照缺失或已变化，请先核对原件和备份")
		}
	}
	return nil
}
