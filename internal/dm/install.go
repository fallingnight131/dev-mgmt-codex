package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/fallingnight131/dev-mgmt-codex/plugins"
)

const pluginName = "dev-mgmt"
const installFolder = ".dev-mgmt/plugins/dev-mgmt"

func binaryName() string {
	if runtime.GOOS == "windows" {
		return "dev-mgmt.exe"
	}
	return "dev-mgmt"
}
func readPackage(source fs.FS) (map[string][]byte, error) {
	files := map[string][]byte{}
	e := fs.WalkDir(source, pluginName, func(p string, d fs.DirEntry, e error) error {
		if e != nil || d.IsDir() {
			return e
		}
		data, e := fs.ReadFile(source, p)
		if e != nil {
			return e
		}
		files[strings.TrimPrefix(p, pluginName+"/")] = data
		return nil
	})
	if e != nil {
		return nil, e
	}
	var m struct{ Name, Version string }
	if json.Unmarshal(files["plugin.json"], &m) != nil || m.Name != pluginName || m.Version != Version || len(files["skills/workspace/SKILL.md"]) == 0 {
		return nil, errors.New("插件清单与内嵌版本不一致")
	}
	return files, nil
}
func checkPackage(dir, checksum string, files map[string][]byte) error {
	for rel, b := range files {
		p, e := within(dir, rel)
		if e != nil {
			return e
		}
		got, e := os.ReadFile(p)
		if e != nil || !bytes.Equal(b, got) {
			return fmt.Errorf("插件文件缺失或已变化 %s", rel)
		}
	}
	exe, e := within(dir, "bin", binaryName())
	if e != nil {
		return e
	}
	hash, e := sumFile(exe)
	if e != nil || hash != checksum {
		return errors.New("CLI 校验失败")
	}
	return nil
}
func preparePackage(dir, src, checksum string, files map[string][]byte) (err error) {
	parent := filepath.Dir(dir)
	if e := os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	if exists(dir) {
		return checkPackage(dir, checksum, files)
	}
	tmp, e := os.MkdirTemp(parent, ".install-")
	if e != nil {
		return e
	}
	// Only the private staging folder created by this invocation is ours.
	// After rename its former path can belong to someone else.
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(tmp))
		}
	}()
	for _, rel := range keys(files) {
		p, e := within(tmp, rel)
		if e != nil {
			return e
		}
		if e = atomic(p, files[rel]); e != nil {
			return e
		}
	}
	bin := filepath.Join(tmp, "bin", binaryName())
	if e = copyNew(src, bin); e != nil {
		return e
	}
	if e = os.Chmod(bin, 0700); e != nil {
		return e
	}
	if e = checkPackage(tmp, checksum, files); e != nil {
		return e
	}
	return os.Rename(tmp, dir)
}
func codexPlugin(cwd string, dst any, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", append(append([]string{"plugin"}, args...), "--json")...)
	cmd.Dir = cwd
	var msg bytes.Buffer
	cmd.Stderr = &msg
	b, e := cmd.Output()
	if e != nil {
		return fmt.Errorf("codex plugin %s 执行失败: %w %s", args[0], e, scrub(msg.Bytes()))
	}
	if json.Unmarshal(b, dst) != nil {
		return errors.New("当前 Codex CLI 未返回预期安装回执")
	}
	return nil
}
func marketplace(data []byte, source string) (string, []byte, error) {
	// Preserve unrelated data, including extension fields and large numbers.
	m := map[string]json.RawMessage{}
	if data != nil {
		if json.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &m) != nil || m == nil {
			return "", nil, errors.New("个人插件目录不是有效 JSON，未改写")
		}
	} else {
		m["name"] = json.RawMessage(`"fallingnight-tools"`)
		m["plugins"] = json.RawMessage("[]")
	}
	var name string
	var items []json.RawMessage
	if json.Unmarshal(m["name"], &name) != nil || valid(name) != nil || json.Unmarshal(m["plugins"], &items) != nil {
		return "", nil, errors.New("请核实个人插件目录格式")
	}
	entry, e := json.Marshal(Object{"name": pluginName, "source": Object{"source": "local", "path": source}, "policy": Object{"installation": "AVAILABLE", "authentication": "ON_INSTALL"}, "category": "Productivity"})
	if e != nil {
		return "", nil, e
	}
	seen := false
	for idx, raw := range items {
		var item struct {
			Name   string
			Source struct{ Source, Path string }
		}
		if json.Unmarshal(raw, &item) != nil {
			return "", nil, errors.New("个人插件条目异常")
		}
		if item.Name != pluginName {
			continue
		}
		if seen || item.Source.Source != "local" || !strings.HasPrefix(item.Source.Path, "./"+installFolder+"/") {
			return "", nil, errors.New("检测到其他来源的 dev-mgmt，保留原登记")
		}
		items[idx] = entry
		seen = true
	}
	if !seen {
		items = append(items, entry)
	}
	m["plugins"], e = json.Marshal(items)
	if e != nil {
		return "", nil, e
	}
	b, e := json.MarshalIndent(m, "", "  ")
	return name, append(b, '\n'), e
}
func replaceCatalog(path string, original, next []byte) error {
	seen, e := os.ReadFile(path)
	if e != nil && !errors.Is(e, os.ErrNotExist) || !bytes.Equal(seen, original) {
		return errors.New("个人插件目录发生并发变化，停止安装")
	}
	return atomic(path, next)
}

func installPlugin(w *workspace, in confirmation) (any, error) {
	profile, e := os.UserHomeDir()
	if e != nil {
		return nil, e
	}
	profile, e = canonical(profile)
	if e != nil {
		return nil, e
	}
	src, e := os.Executable()
	if e != nil {
		return nil, e
	}
	return installFrom(profile, src, plugins.Files, in)
}

// Validate both parts of the distribution before creating any profile files.
func installFrom(profile, src string, assets fs.FS, in confirmation) (any, error) {
	hash, e := sumFile(src)
	if e != nil {
		return nil, e
	}
	files, e := readPackage(assets)
	if e != nil {
		return nil, e
	}
	catalog, e := within(profile, ".agents", "plugins", "marketplace.json")
	if e != nil {
		return nil, e
	}
	rel := installFolder + "/" + Version + "-" + hash[:16]
	dir, e := within(profile, rel)
	if e != nil {
		return nil, e
	}
	response := Object{"source": dir, "catalog": catalog, "sha256": hash, "os": runtime.GOOS, "arch": runtime.GOARCH}
	if _, e = exec.LookPath("codex"); e != nil {
		return response, errors.New("未找到 Codex CLI")
	}
	if _, e = exec.LookPath("git"); e != nil {
		return response, errors.New("未找到 Git")
	}
	if in.Confirm {
		lp, e := within(profile, meta, "install.lock")
		if e != nil {
			return response, e
		}
		unlock, e := acquire(lp)
		if e != nil {
			return response, e
		}
		defer unlock()
	}
	original, e := os.ReadFile(catalog)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		return response, e
	}
	name, next, e := marketplace(original, "./"+rel)
	if e != nil {
		return response, e
	}
	id := pluginName + "@" + name
	response["plugin_id"] = id
	response["installed"] = false
	if !in.Confirm {
		return response, nil
	}
	if e = preparePackage(dir, src, hash, files); e != nil {
		return response, e
	}
	if !bytes.Equal(original, next) {
		if original != nil {
			backup, e := within(profile, meta, "catalog-backups", digest(original)+".json")
			if e != nil {
				return response, e
			}
			if e = seed(backup, original); e != nil {
				return response, e
			}
			if saved, err := os.ReadFile(backup); err != nil || !bytes.Equal(saved, original) {
				return response, errors.New("个人插件目录备份核验失败，保留原登记")
			}
			response["catalog_backup"] = backup
		}
		if e = replaceCatalog(catalog, original, next); e != nil {
			return response, e
		}
	}
	var added struct {
		PluginID string `json:"pluginId"`
		Path     string `json:"installedPath"`
	}
	if e = codexPlugin(profile, &added, "add", id); e != nil {
		return response, e
	}
	if added.PluginID != id || !filepath.IsAbs(added.Path) {
		return response, errors.New("Codex 安装回执不匹配")
	}
	if e = checkPackage(added.Path, hash, files); e != nil {
		return response, e
	}
	var list struct {
		Installed []struct {
			PluginID           string `json:"pluginId"`
			Installed, Enabled bool
		}
	}
	if e = codexPlugin(profile, &list, "list"); e != nil {
		return response, e
	}
	count := 0
	for _, item := range list.Installed {
		if item.PluginID == id && item.Installed && item.Enabled {
			count++
		}
	}
	if count != 1 {
		return response, errors.New("未找到唯一已启用的插件，请检查 Codex 设置")
	}
	exe := filepath.Join(added.Path, "bin", binaryName())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--root", profile, "doctor")
	cmd.Dir = profile
	var checked struct {
		OK      bool
		Version string
	}
	out, e := cmd.Output()
	if e != nil || json.Unmarshal(out, &checked) != nil || !checked.OK || checked.Version != Version {
		return response, errors.New("缓存程序未通过自检")
	}
	response["installed"] = true
	response["enabled"] = true
	response["cache"] = added.Path
	response["cli"] = exe
	return response, nil
}
