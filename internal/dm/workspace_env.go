package dm

import (
	"errors"
	"os"
)

type envArgs struct {
	Recipe   string `json:"recipe"`
	TaskID   string `json:"task"`
	Cache    string `json:"cache"`
	CacheKey string `json:"cache_key"`
	Instance string `json:"instance_id"`
	Profile  string `json:"profile"`
	Service  string `json:"service"`
}

// workspace env returns only an overlay for an agent's child process. Never
// return the inherited environment: it can contain credentials.
func workspaceEnv(w *workspace, in envArgs) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	env, err := w.scopedEnv(in.Profile, in.Service, in.Instance)
	if err != nil {
		return nil, err
	}
	if in.Recipe != "" {
		r, e := w.recipe(in.Recipe)
		if e != nil {
			return nil, e
		}
		if in.TaskID != "" && w.buildOwner(in.TaskID) != nil {
			return nil, errors.New("请核实编译方案对应的任务")
		}
		r, e = r.resolve(in.TaskID, &in, nil)
		if e != nil {
			return nil, e
		}
		r.overlay(in.Recipe, env)
	}
	if err = w.bindCache(in, in.TaskID, env); err != nil {
		return nil, err
	}
	return Object{"root": w.Root, "env": env}, nil
}

// Keep recreatable caches separate from persistent service data. Directories
// specific to a package manager are created by that tool on first use.
func (w *workspace) projectEnv(profile, service string) (map[string]string, error) {
	return w.scopedEnv(profile, service, "")
}
func (w *workspace) scopedEnv(profile, service, instance string) (map[string]string, error) {
	if profile == "" {
		profile = w.Config.Operations.Default
	}
	if err := valid(profile); err != nil {
		return nil, err
	}
	scope := profile
	if service != "" {
		if err := valid(service); err != nil {
			return nil, err
		}
		scope += "/" + service
	}
	env := map[string]string{"DEV_MGMT_ROOT": w.Root}
	tmp := "cache/tmp"
	if instance != "" {
		if e := valid(instance); e != nil {
			return nil, e
		}
		scope = "instances/" + instance + "/" + scope
		tmp += "/" + scope
		env["DEV_MGMT_INSTANCE_ID"] = instance
	}
	for _, dir := range []struct {
		key, path string
		create    bool
	}{
		{"DEV_MGMT_TMP_DIR", tmp, true},
		{"DEV_MGMT_DOWNLOAD_DIR", "cache/downloads", true},
		{"DEV_MGMT_CACHE_DIR", "cache/packages", true},
		{"DEV_MGMT_DATA_DIR", "local/data/" + scope, true},
		{"DEV_MGMT_LOG_DIR", "local/logs/" + scope, true},
		{"pnpm_config_store_dir", "cache/packages/pnpm/store", false},
		{"pnpm_config_cache_dir", "cache/packages/pnpm/cache", false},
		{"pnpm_config_state_dir", "cache/packages/pnpm/state", false},
		{"npm_config_cache", "cache/packages/npm", false},
		{"YARN_CACHE_FOLDER", "cache/packages/yarn", false},
		{"PIP_CACHE_DIR", "cache/packages/pip", false},
		{"UV_CACHE_DIR", "cache/packages/uv", false},
		{"GOCACHE", "cache/packages/go/build", false},
		{"GOMODCACHE", "cache/packages/go/mod", false},
		{"NUGET_PACKAGES", "cache/packages/nuget", false},
		{"XDG_CACHE_HOME", "cache/xdg", false},
	} {
		p, err := w.db(dir.path)
		if err != nil {
			return nil, err
		}
		if dir.create || exists(p) {
			if err := os.MkdirAll(p, 0700); err != nil {
				return nil, err
			}
		}
		env[dir.key] = p
	}
	for _, key := range []string{"TEMP", "TMP", "TMPDIR", "GOTMPDIR"} {
		env[key] = env["DEV_MGMT_TMP_DIR"]
	}
	return env, nil
}
