package dm

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Use immutable tree IDs. Neither a concurrent editor nor a clean filter
// can change a blob between path enumeration and content inspection.
func (g git) delta(base, tree string) (map[string]string, error) {
	if base == "" {
		var e error
		base, e = g.run("hash-object", "-t", "tree", "--stdin")
		if e != nil {
			return nil, e
		}
	}
	out, e := g.run("diff", "--raw", "--no-ext-diff", "--no-renames", "--no-abbrev", "-z", base, tree, "--")
	if e != nil {
		return nil, e
	}
	items := paths(out)
	changed := map[string]string{}
	for len(items) > 0 {
		fields := strings.Fields(items[0])
		if len(items) < 2 || len(fields) != 5 || !objectID(fields[3]) || !strings.HasPrefix(fields[0], ":") {
			return nil, errors.New("无法核实 Git 树差异和相对路径")
		}
		changed[items[1]] = fields[1] + " " + fields[3]
		items = items[2:]
	}
	return changed, nil
}
func (g git) protectPartial(head, index, tree string, files []string) error {
	if index == tree {
		return nil
	}
	staged, e := g.delta(head, index)
	if e != nil || len(staged) == 0 {
		return e
	}
	changed, e := g.delta(index, tree)
	if e != nil {
		return e
	}
	for _, name := range files {
		if changed[name] != "" && staged[name] != "" {
			return fmt.Errorf("%s 存在部分暂存，请先采用 staged 范围或单独核对", name)
		}
	}
	return nil
}
func (g git) scanTree(base, tree string, scan *commitScan) ([]string, error) {
	items, e := g.delta(base, tree)
	if e != nil {
		return nil, e
	}
	if len(items) == 0 {
		return nil, errors.New("没有可提交改动")
	}
	var files, blobs []string
	for name := range items {
		files = append(files, name)
	}
	slices.Sort(files)
	for _, name := range files {
		if protected(name) {
			return nil, fmt.Errorf("请排除本机或敏感文件 %s", name)
		}
		if _, e := within(g.dir, name); e != nil {
			return nil, e
		}
		mode, _, _ := strings.Cut(items[name], " ")
		switch mode {
		case "100644", "100755":
			blobs = append(blobs, name)
		case "000000": // deletion
		default:
			return nil, errors.New("特殊 Git 文件需要单独检查")
		}
	}
	for batch := range slices.Chunk(blobs, 32) {
		var ids []string
		for _, path := range batch {
			_, id, _ := strings.Cut(items[path], " ")
			ids = append(ids, id)
		}
		if len(batch) == 1 {
			data, _, e := g.exec(nil, "cat-file", "blob", ids[0])
			if e != nil {
				return nil, e
			}
			if e = scan.inspect(g, batch[0], data); e != nil {
				return nil, e
			}
			continue
		}
		data, _, e := g.exec([]byte(strings.Join(ids, "\n")+"\n"), "cat-file", "--batch")
		if e != nil {
			return nil, e
		}
		for i, name := range batch {
			var blob []byte
			blob, data, e = readBatch(data, ids[i])
			if e != nil {
				return nil, e
			}
			if e = scan.inspect(g, name, blob); e != nil {
				return nil, e
			}
		}
		if len(data) != 0 {
			return nil, errors.New("Git 批量对象回执包含额外内容")
		}
	}
	return files, nil
}
func readBatch(data []byte, expected string) ([]byte, []byte, error) {
	header, rest, _ := bytes.Cut(data, []byte{'\n'})
	size, found := strings.CutPrefix(string(header), expected+" blob ")
	n, e := strconv.Atoi(size)
	if !found || e != nil || n < 0 || n >= len(rest) || rest[n] != '\n' {
		return nil, nil, errors.New("Git 对象缺失或内容不完整")
	}
	return rest[:n], rest[n+1:], nil
}
