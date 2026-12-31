package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type probe struct {
	Directory string `json:"directory,omitempty" yaml:"directory,omitempty"`
	StartedAt string `json:"started_at,omitempty" yaml:"started_at,omitempty"`
	Runtime   string `json:"runtime,omitempty" yaml:"runtime,omitempty"`
	State     string `json:"state"`
	Revision  string `json:"revision"`
	Resource  string `json:"resource"`
	Owner     string `json:"owner"`
	Updated   string `json:"updated"`
	Occupied  bool   `json:"occupied"`
	URL       string `json:"url"`
}
type serviceEndpoint struct {
	Instance   string `json:"instance_id,omitempty"`
	Host       string `json:"host"`
	Address    string `json:"address"`
	Port       int    `json:"port"`
	Connection string `json:"connection,omitempty"`
}

func (s opsSpec) dependencies(id string) map[string]serviceEndpoint {
	var refs map[string]serviceEndpoint
	for _, n := range s.Services[id].Deps {
		if refs == nil {
			refs = map[string]serviceEndpoint{}
		}
		b := s.Placements[n]
		dep := serviceEndpoint{Host: b.Host, Address: s.Hosts[b.Host].Address, Port: b.Port, Connection: b.Connection}
		if b.Source == "workspace" {
			dep.Instance = s.Run.Target.ID
		}
		refs[n] = dep
	}
	return refs
}

type hookInput struct {
	Recipe   *buildRecipe `json:"recipe,omitempty"`
	BuildKey string       `json:"build_key,omitempty"`
	Mode     string       `json:"mode,omitempty" yaml:"mode,omitempty"`
	Database string       `json:"database,omitempty" yaml:"database,omitempty"`

	Runtime      string                     `json:"runtime,omitempty"`
	Dependencies map[string]serviceEndpoint `json:"dependencies,omitempty"`
	Instance     string                     `json:"instance_id,omitempty"`
	Directories  map[string]string          `json:"directories,omitempty"`
	Ports        map[string]int             `json:"ports,omitempty"`
	Uses         []resourceUse              `json:"resources,omitempty"`
	Output       *buildOutput               `json:"output,omitempty"`
	Action       string                     `json:"action"`
	Profile      string                     `json:"profile"`
	Host         string                     `json:"host"`
	Address      string                     `json:"address"`
	Service      string                     `json:"service"`
	Revision     string                     `json:"revision"`
	Previous     string                     `json:"previous"`
	Preview      string                     `json:"preview"`
	Heads        map[string]string          `json:"heads"`
	Lease        string                     `json:"lease"`
	Resource     string                     `json:"resource"`
	Connection   string                     `json:"connection"`
	Port         int                        `json:"port"`
	Credential   any                        `json:"credential,omitempty"`
}

// Do not embed bytes.Buffer: io.Copy would use the promoted ReadFrom and
// bypass the size check in Write for child-process output.
type bounded struct{ buf bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 128<<10 {
		return 0, errors.New("脚本输出过长")
	}
	return b.buf.Write(p)
}

// Only execute explicitly trusted script files. No shell strings, no expansion
// of user arguments, no display or persistence of hook stdout/stderr.
func (w *workspace) hook(spec opsSpec, input hookInput, output any) error {
	input.Profile = spec.Profile
	input.Mode, input.Database = spec.Mode, spec.Database
	service := spec.Services[input.Service]
	binding := spec.Placements[input.Service]
	timeout := service.Timeout
	if timeout == 0 {
		timeout = 120
	}
	var argv []string
	if input.Service != "" {
		input.Host = binding.Host
		input.Runtime = binding.Runtime
		input.Port = binding.Port
		input.Connection = binding.Connection
		if r := spec.Run; r != nil {
			input.Instance = r.Target.ID
			// Builds happen before the new checkout is installed. Passing the
			// old directory would allow building one revision under another ID.
			if input.Action == "build" && service.Launch == "artifact" {
				input.Directories = map[string]string{}
				for _, repo := range service.Build {
					if r.Direct[repo] == "" {
						continue
					}
					dir := r.Directories[repo]
					if _, e := w.path(dir); e != nil {
						return e
					}
					input.Directories[repo] = dir
				}
			} else if input.Action != "build" {
				for _, dir := range r.Directories {
					if _, e := w.path(dir); e != nil {
						return e
					}
				}
				input.Directories = r.Directories
			}
			input.Ports = r.Ports
			input.Uses = binding.Resources
			input.Dependencies = spec.dependencies(input.Service)
		}
		argv = service.Actions[input.Action]
		if binding.Credential != "" {
			value, e := w.credential(binding.Credential, nil)
			if e != nil {
				return e
			}
			input.Credential = value
		}
	} else {
		if spec.Run != nil {
			input.Instance = spec.Run.Target.ID
		}
		argv = spec.Hosts[input.Host].Lease[input.Action]
	}
	input.Address = spec.Hosts[input.Host].Address
	if len(argv) == 0 {
		return fmt.Errorf("缺少已登记操作 %s/%s", input.Service, input.Action)
	}
	p, e := w.db("operations", "scripts", argv[0])
	if e != nil {
		return e
	}
	sha, e := sumFile(p)
	if e != nil || sha != spec.Scripts[argv[0]] {
		return errors.New("脚本内容已变化")
	}
	args := slices.Clone(argv[1:])
	executable := p
	switch strings.ToLower(filepath.Ext(p)) {
	case ".sh":
		executable = "sh"
		args = append([]string{p}, args...)
	case ".ps1":
		executable = "pwsh"
		args = append([]string{"-NoProfile", "-NonInteractive", "-File", p}, args...)
	case ".cmd", ".bat":
		return errors.New("请使用带 JSON 输入的脚本包装命令，避免命令行展开")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = w.Root
	projectEnv, e := w.scopedEnv(input.Profile, input.Service, input.Instance)
	if e != nil {
		return e
	}
	if input.Action == "build" && service.Resolved != nil {
		recipe, free, err := w.opsRecipe(service, input.Directories, projectEnv)
		if err != nil {
			return err
		}
		defer free()
		input.Recipe = &recipe
	}
	// Give service launchers explicit destinations. The control script's
	// reply and stderr remain private and are never copied into service logs.
	outPath, errPath := logNames(projectEnv["DEV_MGMT_LOG_DIR"])
	projectEnv["DEV_MGMT_STDOUT_LOG"] = outPath + ".log"
	projectEnv["DEV_MGMT_STDERR_LOG"] = errPath + ".log"
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(name) {
		case "PATH", "PATHEXT", "SYSTEMROOT", "WINDIR", "COMSPEC", "HOMEDRIVE", "HOMEPATH", "HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PROGRAMFILES", "USER", "USERNAME", "LANG", "LC_ALL", "SSH_AUTH_SOCK", "DOCKER_HOST", "DOCKER_CONTEXT", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "GIT_ALLOW_PROTOCOL":
			cmd.Env = append(cmd.Env, entry)
		}
	}
	for key, value := range projectEnv {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	data, e := json.Marshal(input)
	if e != nil {
		return errors.New("脚本输入无效")
	}
	cmd.Stdin = bytes.NewReader(append(data, '\n'))
	cmd.Stderr = io.Discard
	var buf bounded
	if output != nil {
		cmd.Stdout = &buf
	} else {
		cmd.Stdout = io.Discard
	}
	cmd.WaitDelay = 3 * time.Second
	if w.external != nil && input.Action == "build" && service.Launch == "artifact" {
		e = w.external(cmd.Run)
	} else {
		e = cmd.Run()
	}
	if e != nil {
		return fmt.Errorf("脚本 %s/%s 执行失败，已抑制标准输出和错误流", input.Service, input.Action)
	}
	if output != nil {
		if e = checkHookReply(buf.buf.Bytes(), input.Credential); e != nil {
			return e
		}
		if decode(buf.buf.Bytes(), output) != nil {
			return errors.New("检查脚本须返回脱敏的约定 JSON")
		}
	}
	return nil
}

// Inspect unescaped strings before filling the caller's result. JSON encoders
// may escape quotes, newlines, HTML characters or arbitrary Unicode.
func checkHookReply(data []byte, credential any) error {
	if secret.Match(data) {
		return errors.New("检查输出可能包含凭据，已拒绝")
	}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	for {
		v, e := d.Token()
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return errors.New("检查脚本须返回脱敏的约定 JSON")
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		if secret.MatchString(s) || credential != nil && containsCredential(credential, s) {
			return errors.New("检查输出可能包含凭据，已拒绝")
		}
	}
}
func containsCredential(input any, b string) bool {
	switch v := input.(type) {
	case string:
		return v != "" && (v == b || len(v) > 3 && strings.Contains(b, v))
	case float64:
		return containsCredential(fmt.Sprint(v), b)
	case map[string]any:
		for _, value := range v {
			if containsCredential(value, b) {
				return true
			}
		}
	case []any:
		for _, value := range v {
			if containsCredential(value, b) {
				return true
			}
		}
	}
	return false
}
func (w *workspace) probe(spec opsSpec, id string) (probe, error) {
	var reply struct {
		probe
		Resources    []resourceUse              `json:"resources"`
		Port         int                        `json:"port"`
		Dependencies map[string]serviceEndpoint `json:"dependencies"`
	}
	if e := w.hook(spec, hookInput{Action: "probe", Service: id}, &reply); e != nil {
		return probe{}, e
	}
	actual := reply.probe
	if mode := spec.Placements[id].Runtime; mode != "" && mode != "existing" && actual.State != "absent" && actual.Runtime != mode {
		return probe{}, fmt.Errorf("RUNTIME_MISMATCH 服务 %s 实测运行方式与 %s 不符，请保留现场并确认", id, mode)
	}
	if r := spec.Run; r != nil {
		b := spec.Placements[id]
		if b.Port != reply.Port || !maps.Equal(spec.dependencies(id), reply.Dependencies) {
			return probe{}, fmt.Errorf("%s 实际端口或上游入口不匹配，禁止串用实例", id)
		}
		if !slices.Equal(b.Resources, reply.Resources) {
			return probe{}, fmt.Errorf("%s 实际资源与声明不符，请核对连接、队列和入口", id)
		}
		if b.Source == "workspace" && actual.State != "absent" && actual.Owner != r.Target.ID {
			return probe{}, errors.New("服务归属不符，禁止覆盖")
		}
		if actual.State != "absent" && actual.Resource != "" {
			live, e := w.instances()
			if e != nil {
				return probe{}, e
			}
			for other, prior := range live {
				if other == r.Target.ID || prior.Version == "" {
					continue
				}
				for _, item := range prior.Services {
					if strings.EqualFold(item.Resource, actual.Resource) && (item.Managed || b.Source == "workspace") {
						return probe{}, fmt.Errorf("服务实际资源仍由实例 %s 管理或使用，禁止交叉接管", other)
					}
				}
			}
		}
	}
	if !slices.Contains([]string{"healthy", "absent", "unhealthy"}, actual.State) || actual.URL != "" && !publicLink(actual.URL) || actual.State == "healthy" && (actual.Revision == "" || actual.Resource == "") || safeObject(actual) != nil {
		return probe{}, errors.New("检查结果缺少健康状态、资源标识或实际版本，或入口含敏感信息")
	}
	return actual, nil
}

var errLeaseRefused = errors.New("环境拒绝操作，请核对实际占用")
var errLeaseUncertain = errors.New("占用回执不完整，请按原标识核对实际占用")

func (w *workspace) lease(spec opsSpec, host, action, token string) error {
	var reply struct {
		OK *bool `json:"ok"`
	}
	if e := w.hook(spec, hookInput{Action: action, Host: host, Lease: token}, &reply); e != nil {
		return e
	}
	if reply.OK == nil {
		return errLeaseUncertain
	}
	if !*reply.OK {
		return fmt.Errorf("%s/%s: %w", host, action, errLeaseRefused)
	}
	return nil
}
func (w *workspace) leases(spec opsSpec, hosts []string, action, undo, key string) error {
	var errs []error
	for i, h := range hosts {
		if e := w.lease(spec, h, action, key); e != nil {
			if undo != "" {
				var undoErr error
				for j := i - 1; j >= 0; j-- {
					undoErr = errors.Join(undoErr, w.lease(spec, hosts[j], undo, key))
				}
				if undoErr != nil || !errors.Is(e, errLeaseRefused) {
					return errors.Join(errLeaseUncertain, e, undoErr)
				}
				return e
			}
			errs = append(errs, e)
		}
	}
	return errors.Join(errs...)
}
