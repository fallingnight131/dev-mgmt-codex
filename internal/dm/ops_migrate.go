package dm

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type migrationInput struct {
	Plan    string `json:"plan"`
	Confirm bool   `json:"confirm"`
}
type migrationReport struct {
	State     string            `json:"state"`
	Plan      string            `json:"plan"`
	Changes   []string          `json:"changes"`
	Preserved []string          `json:"preserved"`
	Profiles  map[string]string `json:"profiles"`
	Blocked   []string          `json:"blocked,omitempty"`
	Backup    string            `json:"backup,omitempty"`
	Next      string            `json:"next"`
}

// Edit only the obsolete keys. Preserve comments, custom sections and
// per-instance watch preferences. A custom legacy template remains a Git
// protection rule and is never used to create or switch a branch.
func migratedSettings(raw []byte) ([]byte, []string, error) {
	var doc yaml.Node
	if yaml.Unmarshal(raw, &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, errors.New("请核对工作区配置")
	}
	root := doc.Content[0]
	var changed []string
	for i := 0; i < len(root.Content); i += 2 {
		section, obj := root.Content[i].Value, root.Content[i+1]
		if obj.Kind != yaml.MappingNode {
			continue
		}
		// A disabled legacy watcher must stay disabled. New watch permission
		// is always scoped to an explicitly subscribed, running instance.
		if section == "preview" {
			var refresh *bool
			var flags map[string]yaml.Node
			if e := obj.Decode(&flags); e != nil {
				return nil, nil, e
			}
			if node, ok := flags["auto_refresh"]; ok {
				if err := node.Decode(&refresh); err != nil || refresh == nil {
					return nil, nil, errors.New("旧监听配置无效")
				}
				if !*refresh {
					var watch *yaml.Node
					for k := 0; k < len(obj.Content); k += 2 {
						if obj.Content[k].Value == "watch_user_saves" {
							watch = obj.Content[k+1]
						}
					}
					if watch == nil {
						watch = &yaml.Node{}
						obj.Content = append(obj.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "watch_user_saves"}, watch)
					}
					if watch.Value != "false" {
						changed = append(changed, "preview.watch_user_saves")
					}
					if e := watch.Encode(false); e != nil {
						return nil, nil, e
					}
				}
			}
		}
		for j := len(obj.Content) - 2; j >= 0; j -= 2 {
			key, v := section+"."+obj.Content[j].Value, obj.Content[j+1]
			switch {
			case key == "preview.auto_refresh", key == "preview.auto_include_new_tasks", key == "git.personal_branch" && v.Value == "local/{alias}":
				obj.Content = slices.Delete(obj.Content, j, j+2)
			case key == "acceptance.environment" && v.Value == "preview":
				v.Value = "instance"
			default:
				continue
			}
			changed = append(changed, key)
		}
	}
	if len(changed) == 0 {
		return raw, nil, nil
	}
	b, e := encodeYAML(&doc)
	if bytes.Contains(raw, []byte("\r\n")) {
		b = bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n"))
	}
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		b = append([]byte{0xef, 0xbb, 0xbf}, b...)
	}
	var check config
	if e == nil && yaml.Unmarshal(b, &check) != nil {
		return nil, nil, errors.New("迁移会破坏配置，保留原文件")
	}
	return b, changed, e
}

func migrateOperations(w *workspace, in migrationInput) (any, error) {
	if err := w.require("primary", "operations"); err != nil {
		return nil, err
	}
	p, e := w.db("workspace.yaml")
	if e != nil {
		return nil, e
	}
	raw, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	next, changes, e := migratedSettings(raw)
	if e != nil {
		return nil, e
	}
	r := migrationReport{State: "current", Changes: changes, Profiles: map[string]string{}, Next: "旧清单已停用。按方案 ops discover 核对运行方式，保留原数据和脚本。"}
	if len(changes) > 0 {
		r.State = "review"
	}
	for _, path := range []string{"operations/preview.yaml", previewFile, "state/preview-transition.yaml", endpointsFile, "state/watcher.yaml"} {
		file, err := w.db(path)
		if err != nil {
			return nil, err
		}
		if exists(file) {
			r.Preserved = append(r.Preserved, path)
		}
	}
	var transition struct{ Status string }
	if err := optional(w.read("state/preview-transition.yaml", &transition)); err != nil {
		return nil, err
	}
	if transition.Status != "" && transition.Status != "complete" {
		r.Blocked = append(r.Blocked, "旧预览切换尚未结束，请先核对工作树和运行现场")
	}
	choices, e := w.choices()
	if e != nil {
		return nil, e
	}
	for _, profile := range choices.Profiles {
		r.Profiles[profile.ID] = profile.RuntimeState
	}
	old, e := w.liveRecord(nil)
	if e != nil {
		return nil, e
	}
	if old.Version != "" || len(old.Services) > 0 {
		r.Blocked = append(r.Blocked, "原方案仍有服务，请先核实交接")
	}
	for _, id := range keys(choices.Current) {
		if choices.Current[id].Version != "" {
			r.Blocked = append(r.Blocked, "运行实例 "+id)
		}
	}
	if frozen, e := w.frozen(); e != nil {
		return nil, e
	} else if frozen {
		r.Blocked = append(r.Blocked, "正在验收")
	}
	if err := w.checkInterrupted(); err != nil {
		return nil, err
	}
	// Lock order is non-blocking. A stale PID alone never permits stopping
	// a process and must not lock the project out after a reboot.
	lock, e := w.db("state", "preview-watch.lock")
	if e != nil {
		return nil, e
	}
	if exists(lock) || in.Confirm {
		release, err := w.lock("preview-watch")
		if err != nil {
			if !strings.Contains(err.Error(), "BUSY") {
				return nil, err
			}
			r.Blocked = append(r.Blocked, "监听进行中，请核实 ID 后 preview stop")
		} else {
			defer release()
		}
	}
	if len(r.Blocked) > 0 {
		r.State = "blocked"
	}
	r.Plan = fingerprint([]any{digest(raw), digest(next), r, choices.Choice})
	if !in.Confirm {
		return r, nil
	}
	if in.Plan != r.Plan {
		return nil, errors.New("PLAN_CHANGED 请重新 ops migrate 核对范围")
	}
	if len(r.Blocked) > 0 {
		return r, errors.New("迁移存在活动占用，保留原配置")
	}
	if len(changes) == 0 {
		return r, nil
	}
	r.Backup = "local/migrations/workspace-" + digest(raw) + ".yaml"
	backup, e := w.db(r.Backup)
	if e != nil {
		return nil, e
	}
	if e = seed(backup, raw); e != nil {
		return nil, e
	}
	if got, e := sumFile(backup); e != nil || got != digest(raw) {
		return nil, errors.New("旧配置备份不一致，保留现场")
	}
	e = replaceFile(p, next, func(string) error {
		if got, err := sumFile(p); err != nil || got != digest(raw) {
			return errors.New("PLAN_CHANGED 工作区配置在迁移期间变化")
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	r.State = "migrated"
	return r, nil
}
