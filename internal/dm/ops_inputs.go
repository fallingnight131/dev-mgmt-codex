package dm

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

func (j job) outputKey() string {
	if j.BuildKey != "" {
		return j.BuildKey
	}
	return j.Revision
}

// Read committed object IDs in one Git process. Overlay exactly the
// reviewed working files, including additions and deletions. An unrelated
// commit outside the declared inputs must not invalidate the service.
func (w *workspace) scopedInputs(run *instanceRun, repo string, roots []string) (string, error) {
	dir, e := w.path(run.Directories[repo])
	if e != nil {
		return "", e
	}
	g := w.git(dir)
	head := run.Code.Heads[repo]
	if !objectID(head) || run.working[repo] == nil {
		return "", errors.New("缺少已核实的实时工作树输入")
	}
	for _, root := range roots {
		if _, e = within(dir, root); e != nil || protected(root) {
			return "", fmt.Errorf("请核实 %s 构建输入路径", repo)
		}
	}
	raw, e := g.run(append([]string{"ls-tree", "-r", "-z", "--full-tree", head, "--"}, roots...)...)
	if e != nil {
		return "", e
	}
	entries := map[string]string{}
	for _, row := range paths(raw) {
		info, path, ok := strings.Cut(row, "\t")
		if !ok || (!strings.HasPrefix(info, "100644 blob ") && !strings.HasPrefix(info, "100755 blob ")) {
			return "", errors.New("构建输入含链接或嵌套仓库，需先核实真实输入")
		}
		entries[path] = info
	}
	var fresh []string
	for _, path := range keys(run.working[repo]) {
		if !slices.ContainsFunc(roots, func(r string) bool { return path == r || strings.HasPrefix(path, r+"/") }) {
			continue
		}
		if run.working[repo][path] == "deleted" {
			delete(entries, path)
			continue
		}
		fresh = append(fresh, path)
	}
	// hash-object without -w never installs a file in the object store.
	for group := range slices.Chunk(fresh, 32) {
		ids, e := g.run(append([]string{"hash-object", "--no-filters", "--"}, group...)...)
		if e != nil || len(strings.Fields(ids)) != len(group) {
			return "", errors.New("无法核实实时构建输入")
		}
		for i, id := range strings.Fields(ids) {
			name := group[i]
			path, e := within(dir, name)
			if e != nil {
				return "", e
			}
			st, e := os.Lstat(path)
			if e != nil || !st.Mode().IsRegular() {
				return "", errors.New("实时构建输入已变化")
			}
			mode := "100644"
			if st.Mode().Perm()&0111 != 0 {
				mode = "100755"
			}
			entries[name] = mode + " blob " + id
		}
	}
	if len(entries) == 0 {
		return "", fmt.Errorf("%s 的构建输入不存在", repo)
	}
	return fingerprint(entries), nil
}
