package dm

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/fallingnight131/dev-mgmt-codex/internal/codex"
)

const pluginID = "dev-mgmt@dev-mgmt-codex"
const hookSettings = "请在 Codex 的「设置 → Hooks」或 CLI 的 /hooks 核对 " + pluginID + " 的来源和命令，由你决定是否信任。"

type hookReport struct {
	State   string            `json:"state"`
	Events  map[string]string `json:"events,omitempty"`
	Message string            `json:"message"`
}

// Never include command lines, other plugins, paths or raw server errors
// in the report that the installing agent will share with the user.
type listedHook struct {
	PluginID, EventName, Source, SourcePath, HandlerType, TrustStatus string
	Enabled                                                           *bool
}
type hookListing struct {
	Cwd    string
	Hooks  []listedHook
	Errors []json.RawMessage
}

func unknownHooks() hookReport {
	return hookReport{State: "unknown", Message: "无法核实当前安装副本的钩子状态。" + hookSettings}
}

func installedHooks(dir, manifest string) hookReport {
	if !exists(manifest) {
		return unknownHooks()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var result struct{ Data []hookListing }
	if codex.Discover(ctx, dir, Version, nil, &result) != nil || len(result.Data) != 1 || !samePath(dir, result.Data[0].Cwd) {
		return unknownHooks()
	}
	return reviewHooks(manifest, result.Data[0])
}

func reviewHooks(manifest string, list hookListing) hookReport {
	if len(list.Errors) != 0 || list.Hooks == nil {
		return unknownHooks()
	}
	names := map[string]string{"userPromptSubmit": "UserPromptSubmit", "stop": "Stop", "postCompact": "PostCompact"}
	states := map[string]string{}
	for _, h := range list.Hooks {
		if h.PluginID != pluginID {
			continue
		}
		event := names[h.EventName]
		if event == "" || states[event] != "" || h.Source != "plugin" || h.HandlerType != "command" || !samePath(manifest, h.SourcePath) || h.Enabled == nil {
			return unknownHooks()
		}
		if !*h.Enabled {
			states[event] = "disabled"
			continue
		}
		switch h.TrustStatus {
		case "trusted", "managed", "modified", "untrusted":
			states[event] = h.TrustStatus
		default:
			return unknownHooks()
		}
	}
	var review, disabled, missing []string
	for _, event := range []string{"UserPromptSubmit", "Stop", "PostCompact"} {
		switch states[event] {
		case "":
			states[event] = "missing"
			missing = append(missing, event)
		case "disabled":
			disabled = append(disabled, event)
		case "untrusted", "modified":
			review = append(review, event)
		}
	}
	r := hookReport{Events: states, State: "ready"}
	if len(disabled) != 0 {
		r.State = "disabled"
		r.Message += strings.Join(disabled, "、") + " 已禁用，保留当前选择。"
	}
	if len(review) != 0 {
		r.State = "review"
		r.Message += strings.Join(review, "、") + " 待审核，信任前不会运行。" + hookSettings
	}
	if len(missing) != 0 {
		r.State = "missing"
		r.Message += "未发现 " + strings.Join(missing, "、") + "，请刷新插件并核对安装来源。"
	}
	if r.State == "ready" {
		r.Message = "三个钩子均已启用并通过信任检查。"
	}
	return r
}
