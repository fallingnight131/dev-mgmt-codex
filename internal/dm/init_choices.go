package dm

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Settings are an allowlist. A user choice must never turn into an arbitrary
// YAML write, an executable command, or an approval of a later operation.
func settingValue(setting, value string) (any, error) {
	switch setting {
	case "git.sync_strategy":
		if value == "rebase" || value == "merge" {
			return value, nil
		}
	case "commit.language":
		if valid(value) == nil {
			return value, nil
		}
	case "commit.format":
		if value == "conventional" || value == "custom" {
			return value, nil
		}
	case "commit.require_body", "commit.cleanup_before_commit", "commit.verify_before_commit":
		if value == "true" || value == "false" {
			return value == "true", nil
		}
	case "commit.split_strategy":
		if value == "auto" || value == "single" {
			return value, nil
		}
	case "base", "delivery.target_branch":
		if !strings.ContainsAny(value, " \t\r\n") && !strings.HasPrefix(value, "-") {
			return value, nil
		}
	}
	return nil, fmt.Errorf("不支持的初始化配置项或取值 %s", setting)
}

func (p *initReview) addOverrideQuestions(id string, r repository, defaults config) {
	for _, pair := range []struct{ setting, fallback string }{
		{"git.sync_strategy", defaults.Git.Sync}, {"commit.language", defaults.Commit.Language},
		{"commit.format", defaults.Commit.Format}, {"commit.require_body", strconv.FormatBool(defaults.Commit.Body)},
		{"commit.cleanup_before_commit", strconv.FormatBool(defaults.Commit.Cleanup)},
		{"commit.verify_before_commit", strconv.FormatBool(defaults.Commit.Verify)},
		{"commit.split_strategy", defaults.Commit.Split},
	} {
		section, key, _ := strings.Cut(pair.setting, ".")
		current, ok := r.Overrides[section][key]
		if !ok || fmt.Sprint(current) == pair.fallback {
			continue
		}
		if slices.ContainsFunc(p.Questions, func(q initQuestion) bool { return q.Repo == id && q.Setting == pair.setting }) {
			continue
		}
		keyID := "setting:" + id + ":" + pair.setting
		if old, ok := p.Index.Decisions[keyID]; ok && old.Value == fmt.Sprint(current) && !affected(old.Question, p.Changed) {
			continue
		}
		p.Questions = append(p.Questions, initQuestion{
			ID: keyID, Repo: id, Setting: pair.setting,
			Subject: fmt.Sprintf("仓库 %s 的 %s 与工作区默认值不同，最终采用哪一项？", id, pair.setting),
			Options: []string{fmt.Sprint(current), pair.fallback},
		})
	}
}

func (p *initReview) validateQuestions() error {
	ids := map[string]bool{}
	settings := map[string]bool{}
	for _, q := range p.Questions {
		if q.ID == "" || ids[q.ID] || strings.TrimSpace(q.Subject) == "" || len(q.Options) < 2 || safeObject(q) != nil {
			return errors.New("冲突项必须脱敏，包含唯一 ID、问题和至少两个不同选项")
		}
		ids[q.ID] = true
		if q.Repo != "" || q.Setting != "" {
			if _, ok := p.Catalog.Repos[q.Repo]; !ok {
				return fmt.Errorf("冲突项 %s 未指定已登记的仓库", q.ID)
			}
		}
		if q.Setting != "" {
			key := q.Repo + ":" + q.Setting
			if settings[key] {
				return fmt.Errorf("请合并同一设置的多个冲突项 %s", key)
			}
			settings[key] = true
		}
		for _, source := range q.Sources {
			if p.Index.Sources[source] == "" {
				return fmt.Errorf("冲突项 %s 的规范来源已缺失，请重新核对", q.ID)
			}
		}
		for i, v := range q.Options {
			if strings.TrimSpace(v) == "" || slices.Contains(q.Options[:i], v) {
				return errors.New("选项不可空白或重复")
			}
			if q.Setting != "" {
				if _, err := settingValue(q.Setting, v); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (p *initReview) resolve(w *workspace, q initQuestion, v string) error {
	if q.Setting == "" {
		return nil
	}
	r := p.Catalog.Repos[q.Repo]
	switch q.Setting {
	case "base", "delivery.target_branch":
		if err := w.git(w.Root).branchName(v); err != nil {
			return err
		}
		if q.Setting == "base" {
			r.Base = v
		} else {
			r.Delivery.Target = v
		}
	default:
		section, key, _ := strings.Cut(q.Setting, ".")
		if r.Overrides == nil {
			r.Overrides = map[string]map[string]any{}
		}
		if r.Overrides[section] == nil {
			r.Overrides[section] = map[string]any{}
		}
		// All offered values have already passed the setting-specific check.
		r.Overrides[section][key], _ = settingValue(q.Setting, v)
	}
	p.Catalog.Repos[q.Repo] = r
	return nil
}
