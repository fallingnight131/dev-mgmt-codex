package dm

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type cacheStatInfo struct {
	disk, node, links uint64
	bytes             int64
}
type cacheUsage struct {
	Files     int64 `json:"files"`
	Logical   int64 `json:"logical_bytes"`
	Allocated int64 `json:"allocated_bytes"`
	Reclaim   int64 `json:"reclaimable_bytes"`
	Skipped   int64 `json:"skipped"`
}
type cacheMeasure struct {
	cacheUsage
	multi map[cacheStatInfo]uint64
}

// A storage inventory has no authorization or liveness information. Never
// label raw occupancy (including protected files) as reclaimable.
func (u cacheUsage) inventory() Object {
	return Object{"files": u.Files, "logical_bytes": u.Logical, "allocated_bytes": u.Allocated, "skipped": u.Skipped}
}

func (m *cacheMeasure) add(s cacheStatInfo, n uint64) {
	if s.links == 1 {
		m.Allocated += s.bytes
		m.Reclaim += s.bytes
		return
	}
	if m.multi == nil {
		m.multi = map[cacheStatInfo]uint64{}
	}
	if m.multi[s] == 0 {
		m.Allocated += s.bytes
	}
	m.multi[s] += n
	// A link outside this selection still holds the allocation.
	if m.multi[s] == s.links {
		m.Reclaim += s.bytes
	}
}
func (m *cacheMeasure) merge(x cacheMeasure) {
	m.Files += x.Files
	m.Logical += x.Logical
	m.Skipped += x.Skipped
	// Count shared files again using the union, not a sum of per-directory estimates.
	for s, n := range x.multi {
		x.Allocated -= s.bytes
		if n == s.links {
			x.Reclaim -= s.bytes
		}
		m.add(s, n)
	}
	m.Allocated += x.Allocated
	m.Reclaim += x.Reclaim
}
func cacheProtected(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, ".env") || strings.HasPrefix(n, ".dm-") ||
		slices.Contains([]string{".git", meta, ".ssh", ".aws", ".npmrc", ".pypirc", ".netrc", "credentials", "credentials.json", "secrets", "secret", "private", "release.json", "pg_version", "backup", "backups", "artifacts", "data", "logs", "volumes", "dump.rdb", "ibdata1", "wallet.dat", "id_rsa", "id_ed25519", "agents.md"}, n) ||
		slices.Contains([]string{".db", ".db3", ".sqlite", ".sqlite3", ".sql", ".dump", ".bak", ".mdf", ".ldf", ".pem", ".key", ".pfx", ".kdbx", ".index", ".log", ".safetensors", ".ckpt", ".onnx", ".gguf", ".pt"}, filepath.Ext(n)) ||
		strings.HasSuffix(n, "-wal") || strings.HasSuffix(n, "-shm") || strings.HasSuffix(n, "-journal")
}

type cacheNode struct {
	name        string
	stat        cacheStatInfo
	mode        fs.FileMode
	size, mtime int64
}
type cacheScan struct {
	cacheMeasure
	rootID    string
	stamp     string
	newest    int64
	protected bool
	programs  bool
	nodes     []cacheNode
}

func (v cacheScan) unsafe(path string) bool {
	// Never take a whole runnable output tree. Rust compiler intermediates
	// may themselves be executables, but only in separately selected leaves.
	if v.protected || v.Skipped != 0 {
		return true
	}
	profile, leaf := filepath.Base(filepath.Dir(path)), filepath.Base(path)
	return v.programs && ((profile != "debug" && profile != "release") || (leaf != "deps" && leaf != "build"))
}

// Scan only at an explicit inventory/cleanup boundary. Bind confirmation to
// names, file IDs, sizes, link counts and timestamps, without reading contents.
func scanCache(root string, manifest bool) (cacheScan, error) {
	var v cacheScan
	h := sha256.New()
	var disk uint64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		rel, _ := filepath.Rel(root, path)
		skip := func() error {
			v.Skipped++
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !info.Mode().IsRegular() && !info.IsDir() || info.Mode()&(fs.ModeIrregular|fs.ModeSymlink) != 0 {
			return skip()
		}
		s, e := cacheStat(path, info)
		if e != nil || s.node == 0 || s.links == 0 || s.bytes < 0 {
			return errors.New("无法核实缓存文件身份或磁盘占用")
		}
		if rel == "." {
			disk = s.disk
			v.rootID = fingerprint([]uint64{s.disk, s.node})
		} else if s.disk != disk {
			return skip()
		}
		if rel != "." && (cacheProtected(d.Name()) || !portable(d.Name())) {
			v.protected = true
		}
		if !d.IsDir() {
			if info.Mode().Perm()&0111 != 0 || slices.Contains([]string{".exe", ".dll", ".pdb", ".dylib", ".so", ".msi", ".app", ".jar", ".war"}, strings.ToLower(filepath.Ext(d.Name()))) {
				v.programs = true
			}
			v.Files++
			v.Logical += info.Size()
			v.add(s, 1)
		}
		node := cacheNode{rel, s, info.Mode(), info.Size(), info.ModTime().UnixNano()}
		v.newest = max(v.newest, node.mtime)
		fmt.Fprintf(h, "%q %d %d %d %d %d %d %d\n", rel, s.disk, s.node, s.links, s.bytes, node.mode, node.size, node.mtime)
		if manifest {
			v.nodes = append(v.nodes, node)
		}
		return nil
	})
	v.stamp = fmt.Sprintf("%x", h.Sum(nil))
	return v, err
}

type cacheInspectArgs struct {
	Task   string `json:"task"`
	Repo   string `json:"repo"`
	Module string `json:"module"`
	Path   string `json:"path"`
	Key    string `json:"key"`
	Need   int64  `json:"need_bytes"`
}

func inspectCache(w *workspace, a cacheInspectArgs) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	if a.Need < 0 || a.Key != "" && valid(a.Key) != nil {
		return nil, errors.New("请核对预计所需字节数和兼容标识")
	}
	book, err := w.cacheBook()
	if err != nil {
		return nil, err
	}
	space, err := w.space(a.Need)
	if err != nil {
		return nil, err
	}
	if a.Task != "" {
		if err = w.buildOwner(a.Task); err != nil {
			return nil, err
		}
	}
	rows := []cacheEntry{}
	var history buildUsage
	status := map[string]Object{}
	if a.Task != "" {
		if history, err = w.buildBook(a.Task); err != nil {
			return nil, err
		}
	}
	for _, id := range keys(book) {
		c := book[id]
		if !c.matches(a.Task, a.Repo, a.Module) {
			continue
		}
		if a.Key != "" {
			if c.Key != a.Key || c.Scope == "orphan" {
				continue
			}
			if c.Scope == "task" {
				t, e := w.task(c.Task)
				if e != nil || !openTask(t) || w.cacheOwner(c) != nil {
					continue
				}
			}
		}
		rows = append(rows, c)
		if a.Task != "" {
			status[c.ID] = history.assess(c)
		}
	}
	out := Object{"entries": rows, "available_bytes": space.Available, "low_space": space.Status == "low_space", "budget": space}
	if a.Task != "" {
		out["assessment"] = status
	}
	if a.Path == "" {
		return out, nil
	}
	if a.Path != cacheRoot && !cacheLocation(a.Path) {
		return nil, errors.New("只能按工作区相对路径盘点项目缓存")
	}
	dir, err := w.path(a.Path)
	if err != nil {
		return nil, err
	}
	if info, e := os.Lstat(dir); e == nil && !info.IsDir() {
		return nil, errors.New("盘点路径不是普通目录")
	}
	children, err := os.ReadDir(dir)
	if os.IsNotExist(err) && a.Path == cacheRoot {
		out["missing"] = true
	} else if err != nil {
		return nil, err
	}
	var total cacheMeasure
	items := []Object{}
	loose := cacheMeasure{}
	byPath := map[string]cacheEntry{}
	for _, c := range book {
		byPath[strings.ToLower(c.Path)] = c
	}
	group := byPath[strings.ToLower(a.Path)]
	if group.ID != "" && !group.matches(a.Task, a.Repo, a.Module) {
		return nil, errors.New("指定的目录和盘点范围不符")
	}
	if group.Kind == "group" && a.Task == "" && w.cacheOwner(group) == nil {
		if history, err = w.buildBook(group.Task); err != nil {
			return nil, err
		}
	}
	for _, item := range children {
		// Do not surface arbitrary file names, secret paths or external link targets.
		if item.Type()&(fs.ModeIrregular|fs.ModeSymlink) != 0 || !portable(item.Name()) || cacheProtected(item.Name()) {
			total.Skipped++
			continue
		}
		sub := a.Path + "/" + item.Name()
		scan, e := scanCache(filepath.Join(dir, item.Name()), false)
		if e != nil {
			total.Skipped++
			continue
		}
		total.merge(scan.cacheMeasure)
		if !item.IsDir() {
			loose.merge(scan.cacheMeasure)
			continue
		}
		c, known := byPath[strings.ToLower(sub)]
		row := Object{"path": sub, "usage": scan.inventory(), "review": !known || scan.unsafe(sub) || c.Kind == "group" || c.Kind == "location" || c.Scope == "shared"}
		if known {
			row["id"] = c.ID
		} else if group.Kind == "group" && w.cacheOwner(group) == nil {
			child := cacheChild(group, item.Name())
			row["id"] = child.ID
			assessment := history.assess(child)
			if d, ok := history.Notes[child.ID]; ok && (d.State == "retired" || d.State == "idle") && !d.matches(filepath.Join(dir, item.Name()), child, scan) {
				assessment = Object{"status": "unknown", "reason": "目录或内容已变化"}
			}
			row["assessment"] = assessment
			row["review"] = scan.unsafe(sub) || assessment["status"] == "unknown"
		}
		items = append(items, row)
	}
	out["directories"], out["loose_files"], out["usage"] = items, loose.inventory(), total.inventory()
	if a.Path == cacheRoot {
		out["budget"] = space.cacheLimits.evaluate(space.Available, a.Need, &total.cacheUsage)
	}
	return out, nil
}
