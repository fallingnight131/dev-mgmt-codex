package dm

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"
)

// Runtime describes how each service runs. Code location, host, environment,
// database and deployment strategy are independent choices.
type runtimeSelection struct {
	Profile  string            `json:"profile"`
	Services map[string]string `json:"services"`
	By       string            `json:"by"`
	At       string            `json:"at"`
}

func runtimeFile(profile string) string { return "operations/runtimes/" + profile + ".yaml" }

func validateRuntimes(selected map[string]string, placements map[string]placement) error {
	for _, id := range keys(selected) {
		mode := selected[id]
		if valid(id) != nil || !slices.Contains([]string{"native", "docker", "compose", "existing"}, mode) {
			return errors.New("服务运行方式仅支持 native、docker、compose 和 existing")
		}
		b, ok := placements[id]
		if len(placements) > 0 && !ok || ok && (b.Source == "existing") != (mode == "existing") {
			return fmt.Errorf("请核对服务 %s 与方案中的外部依赖归属", id)
		}
		if b.Runtime != "" && b.Runtime != mode {
			return fmt.Errorf("服务 %s 的声明与已选运行方式冲突，请先核实原方案", id)
		}
	}
	return nil
}

// A confirmed choice can precede creation of the service adapters. It never
// creates a command, trusts a script or declares a service to be healthy.
func (w *workspace) savedRuntimes(profile string) (runtimeSelection, error) {
	var v runtimeSelection
	if err := w.read(runtimeFile(profile), &v); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return runtimeSelection{}, nil
		}
		return v, err
	}
	_, err := time.Parse(time.RFC3339Nano, v.At)
	if err != nil || v.Profile != profile || len(v.Services) == 0 || valid(v.By) != nil || validateRuntimes(v.Services, nil) != nil {
		return v, errors.New("运行方式记录不完整或方案不符，请核实原文件")
	}
	return v, nil
}

func (w *workspace) bindRuntimes(profile string, placements map[string]placement) (runtimeSelection, error) {
	saved, err := w.savedRuntimes(profile)
	if err != nil {
		return saved, err
	}
	if err = validateRuntimes(saved.Services, placements); err != nil {
		return saved, err
	}
	for id, b := range placements {
		if mode := saved.Services[id]; mode != "" {
			b.Runtime = mode
			placements[id] = b
		}
		if b.Runtime != "" {
			if err := validateRuntimes(map[string]string{id: b.Runtime}, placements); err != nil {
				return saved, err
			}
		}
	}
	return saved, nil
}

func (s opsSpec) requireRuntimes() error {
	for _, id := range s.Order {
		b := s.Placements[id]
		if b.Source == "workspace" && b.Runtime == "" {
			return fmt.Errorf("RUNTIME_CHOICE_REQUIRED 请先 ops discover 并确认 %s 的运行方式，禁止直接调用历史脚本", id)
		}
	}
	return nil
}

type runtimeArgs struct {
	Profile    string            `json:"profile"`
	Tasks      []string          `json:"tasks"`
	Containers bool              `json:"containers"`
	Plan       string            `json:"plan"`
	Services   map[string]string `json:"services"`
	Confirm    bool              `json:"confirm"`
}

func chooseRuntime(w *workspace, in runtimeArgs) (any, error) {
	if err := w.require("primary", "operations"); err != nil {
		return nil, err
	}
	if err := approval(in.Confirm); err != nil {
		return nil, err
	}
	d, err := w.discover(in)
	if err != nil {
		return nil, err
	}
	if d.Plan != in.Plan {
		return nil, errors.New("PLAN_CHANGED 运行证据或已选方式变化，请重新 ops discover")
	}
	if len(in.Services) == 0 {
		return nil, errors.New("请逐项确认服务和运行方式")
	}
	if err = validateRuntimes(in.Services, d.Declared); err != nil {
		return nil, err
	}
	for id, b := range d.Declared {
		if in.Services[id] == "" && b.Source != "existing" {
			return nil, fmt.Errorf("缺少服务 %s 的选择", id)
		}
	}
	if maps.Equal(d.Selected.Services, in.Services) {
		return d.Selected, nil
	}
	if err = w.runtimeChangeAllowed(d.Profile); err != nil {
		return nil, err
	}
	saved := runtimeSelection{d.Profile, in.Services, w.Actor, now()}
	return saved, w.save(runtimeFile(d.Profile), saved)
}

func (w *workspace) runtimeChangeAllowed(profile string) error {
	if err := w.checkInterrupted(); err != nil {
		return err
	}
	old, err := w.liveRecord(nil)
	if err != nil {
		return err
	}
	live, err := w.instances()
	if err != nil {
		return err
	}
	live["legacy"] = old // Reserved by validInstanceID.
	for _, r := range live {
		if profile == r.Profile && (r.Version != "" || len(r.Services) > 0) {
			return errors.New("请先核实并交接运行中的实例，不能直接切换运行方式")
		}
	}
	a, err := w.acceptance()
	if err != nil {
		return err
	}
	for _, b := range a.batches() {
		if b.Profile == profile {
			return errors.New("正在验收，保留原运行方式")
		}
	}
	return nil
}
