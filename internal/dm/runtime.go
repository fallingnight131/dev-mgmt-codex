package dm

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

type runtimeStatus struct {
	Verified  string                   `json:"verified_at,omitempty" yaml:"verified_at,omitempty"`
	Structure map[string]string        `json:"-" yaml:"structure,omitempty"`
	Run       *instanceRun             `json:"run,omitempty" yaml:"run,omitempty"`
	Hold      string                   `json:"hold,omitempty" yaml:"hold,omitempty"`
	Previous  string                   `json:"previous,omitempty" yaml:"previous,omitempty"`
	Profile   string                   `json:"profile"`
	Version   string                   `json:"version"`
	Plan      string                   `json:"plan"`
	Config    string                   `json:"config"`
	Services  map[string]serviceStatus `json:"services"`
}

func (r serviceStatus) matches(p probe) bool {
	return p.Resource == r.Resource && p.Revision == r.Revision && (r.StartedAt == "" || r.StartedAt == p.StartedAt)
}

type serviceStatus struct {
	StartedAt string `json:"started_at,omitempty" yaml:"started_at,omitempty"`
	Source    string `json:"source_version,omitempty" yaml:"source_version,omitempty"`
	BuildKey  string `json:"build_key,omitempty" yaml:"build_key,omitempty"`
	Retained  bool   `json:"retained,omitempty" yaml:"retained,omitempty"`
	Runtime   string `json:"runtime,omitempty" yaml:"runtime,omitempty"`
	Resource  string `json:"resource"`
	Managed   bool   `json:"managed"`
	State     string `json:"state"`
	Revision  string `json:"revision"`
	URL       string `json:"url"`
	Target    string `json:"target"`
	At        string `json:"at"`
}

const endpointsFile = "state/operations/endpoints.yaml"

func (w *workspace) verifiedRuntime(profile string, v *version) (Object, error) {
	var config struct{ Services map[string]any }
	if e := w.read("operations/profiles/"+profile+".yaml", &config); e != nil {
		return nil, e
	}
	if len(config.Services) == 0 {
		var live runtimeStatus
		if e := optional(w.read(endpointsFile, &live)); e != nil {
			return nil, e
		}
		if len(live.Services) > 0 {
			return nil, errors.New("存在运行中的服务，请使用实际运行方案")
		}
		return Object{"profile": profile, "version": v.ID, "mode": "workspace"}, nil
	}
	var r runtimeStatus
	if e := w.read(endpointsFile, &r); e != nil {
		return nil, e
	}
	if r.Profile != profile || r.Version != v.ID {
		return nil, errors.New("运行版本与待验收版本不符")
	}
	spec, _, e := w.trusted(profile)
	if e != nil {
		return nil, e
	}
	if spec.Hash != r.Config {
		return nil, errors.New("运行配置已变化，请重新核实实际部署")
	}
	for id := range config.Services {
		actual, e := w.probe(spec, id)
		rec := r.Services[id]
		if e != nil || actual.State != "healthy" || rec.State != "healthy" || !rec.matches(actual) || actual.URL != rec.URL {
			return nil, errors.New("服务未就绪或实际版本已变化 " + id)
		}
	}
	return Object{"profile": profile, "version": r.Version, "plan": r.Plan, "config": r.Config, "services": r.Services}, nil
}

// endpoints.yaml is published last. Preserve the exact previous bytes of
// its two companion records, including comments, until all three writes
// succeed. Never undo a concurrent edit made outside the workspace lock.
func (w *workspace) publishRuntime(r runtimeStatus) (cause, undoErr error) {
	encoded, e := encodeYAML(r)
	if e != nil {
		return e, nil
	}
	for _, name := range []string{"state/operations/resources.yaml", "state/operations/active-profile.yaml"} {
		p, e := w.db(name)
		if e != nil {
			return e, nil
		}
		original, e := os.ReadFile(p)
		if e != nil && !os.IsNotExist(e) {
			return e, nil
		}
		if e = w.save(name, r); e != nil {
			return e, nil
		}
		defer func() {
			if cause == nil {
				return
			}
			path, e := w.db(name)
			if e == nil {
				current, readErr := os.ReadFile(path)
				switch {
				case readErr != nil || !bytes.Equal(current, encoded):
					e = fmt.Errorf("运行记录已变化，保留并核对 %s", name)
				case original == nil:
					e = os.Remove(path)
				default:
					e = atomic(path, original)
				}
			}
			undoErr = errors.Join(undoErr, e)
		}()
	}
	return w.save(endpointsFile, r), nil
}
