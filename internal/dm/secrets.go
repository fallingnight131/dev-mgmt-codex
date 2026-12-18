package dm

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type secretArgs struct {
	Ref     string `json:"ref"`
	Value   any    `json:"value"`
	Confirm bool   `json:"confirm"`
	Replace bool   `json:"replace"`
}

func (w *workspace) credential(ref string, write *secretArgs) (any, error) {
	if !w.Config.Secrets.Enabled {
		return nil, errors.New("本机 JSON 秘密存储尚未启用")
	}
	names := strings.Split(ref, ".")
	if len(names) < 2 || len(names) > 8 || valid(names...) != nil {
		return nil, errors.New("凭据引用应为 环境.路径.名称")
	}
	path, e := w.db("local", "secrets", names[0]+".json")
	if e != nil {
		return nil, e
	}
	values := Object{}
	data, e := os.ReadFile(path)
	if e == nil {
		if json.Unmarshal(data, &values) != nil || values == nil {
			return nil, errors.New("本机凭据格式错误，已隐藏内容")
		}
	} else if !errors.Is(e, fs.ErrNotExist) {
		return nil, errors.New("无法打开指定凭据文件")
	}
	parent := values
	for _, k := range names[1 : len(names)-1] {
		item, ok := parent[k]
		if !ok && write != nil {
			item = Object{}
			parent[k] = item
		}
		sub, ok := item.(map[string]any)
		if !ok {
			return nil, errors.New("引用路径缺失或类型不匹配")
		}
		parent = sub
	}
	key := names[len(names)-1]
	value, found := parent[key]
	if write == nil {
		if !found || value == nil || value == "" {
			return nil, errors.New("指定凭据尚未设置")
		}
		return value, nil
	}
	if found && !write.Replace {
		return nil, errors.New("已存在该项，更新前请显式确认覆盖")
	}
	if write.Value == nil || write.Value == "" {
		return nil, errors.New("需要非空凭据")
	}
	if exists(filepath.Join(w.Root, ".git")) {
		g := w.git(w.Root)
		tracked, e := g.run("ls-files", "-z", "--", w.rel(path))
		if e != nil || tracked != "" {
			return nil, errors.New("秘密不能写入 Git 跟踪路径")
		}
		if _, e = g.run("check-ignore", "--", w.rel(path)); e != nil {
			return nil, errors.New("请先设置本机目录忽略规则")
		}
	}
	parent[key] = write.Value
	b, e := json.MarshalIndent(values, "", "  ")
	if e != nil {
		return nil, errors.New("无法序列化凭据")
	}
	return nil, savePrivate(path, append(b, '\n'), privateAccess)
}
func savePrivate(path string, data []byte, restrict func(string, bool) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err := restrict(dir, true); err != nil {
		return errors.New("无法限制本机目录访问权限")
	}
	if err := replaceFile(path, data, func(p string) error { return restrict(p, false) }); err != nil {
		return errors.New("保存凭据或设置文件权限失败")
	}
	return nil
}
func putSecret(w *workspace, in secretArgs) (any, error) {
	if e := w.require("primary", "operations"); e != nil {
		return nil, e
	}
	if e := approval(in.Confirm); e != nil {
		return nil, e
	}
	if _, e := w.credential(in.Ref, &in); e != nil {
		return nil, e
	}
	_, e := w.credential(in.Ref, nil)
	return Object{"saved": e == nil}, e
}
func checkSecret(w *workspace, in struct {
	Ref string `json:"ref"`
}) (any, error) {
	if e := w.require("primary", "operations"); e != nil {
		return nil, e
	}
	_, e := w.credential(in.Ref, nil)
	return Object{"available": e == nil}, e
}
