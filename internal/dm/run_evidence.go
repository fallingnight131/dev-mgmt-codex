package dm

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Only explicitly declared repeatable checks can skip execution. External
// fixtures, ignored inputs and tool versions belong in the caller's scope.
// No arguments, environment values or captured output are copied here.
type checkRecord struct {
	Inputs    string
	Status    string
	At        string
	ElapsedMS int64 `yaml:"elapsed_ms"`
	Exit      int   `yaml:"exit_code"`
}

func checkFileHash(path string, optional bool) (string, error) {
	st, e := os.Lstat(path)
	if optional && os.IsNotExist(e) {
		return "missing", nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return "", errors.New("验证输入不是可核实的普通文件")
	}
	h, e := sumFile(path)
	return st.Mode().String() + ":" + h, e
}

func (w *workspace) checkInputs(cmd *exec.Cmd, r runOptions, s runScope) (string, error) {
	g := w.git(s.root)
	head, e := g.run("rev-parse", "--verify", "HEAD")
	if e != nil {
		return "", e
	}
	index, e := g.run("ls-files", "-v", "--stage", "-z")
	if e != nil {
		return "", e
	}
	for _, entry := range paths(index) {
		if !strings.HasPrefix(entry, "H 100") {
			return "", errors.New("无法复用含特殊索引或未解决冲突的检查")
		}
	}
	diff, e := g.run("diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", head)
	if e != nil {
		return "", e
	}
	extra, e := g.run("ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return "", e
	}
	changed := map[string]string{}
	for _, name := range append(paths(diff), paths(extra)...) {
		p, e := within(s.root, name)
		if e != nil {
			return "", e
		}
		h, e := checkFileHash(p, true)
		if e != nil {
			return "", e
		}
		changed[name] = h
	}
	inputs := map[string]string{}
	if s.recipe != nil {
		stamp, err := s.recipe.inputs(s.dir)
		if err != nil {
			return "", err
		}
		inputs[".dev-mgmt/recipe-inputs"] = stamp
	}
	for _, name := range []string{"AGENTS.md", "AGENTS.override.md", meta + "/workspace.yaml", meta + "/repositories.yaml", meta + "/services.yaml", meta + "/environments.yaml"} {
		p, e := w.path(name)
		if e != nil {
			return "", e
		}
		h, e := checkFileHash(p, true)
		if e != nil {
			return "", e
		}
		inputs[name] = h
	}
	for _, name := range r.samples {
		p, e := w.path(name)
		if e != nil {
			return "", e
		}
		h, e := checkFileHash(p, false)
		if e != nil {
			return "", e
		}
		inputs[name] = h
	}
	exe, e := sumFile(cmd.Path)
	if e != nil {
		return "", e
	}
	env := slices.DeleteFunc(slices.Clone(cmd.Env), func(s string) bool { return strings.HasPrefix(s, "DEV_MGMT_BUILD_NONCE=") })
	slices.Sort(env)
	return fingerprint([]any{"check-v1", cmd.Dir, cmd.Path, exe, r.argv, r.chain, r.testEnv, env, head, digest([]byte(index)), changed, inputs}), nil
}

func (w *workspace) runCheck(ctx context.Context, cmd *exec.Cmd, r runOptions, s runScope) (any, int, error) {
	before, err := w.checkInputs(cmd, r, s)
	var previous checkRecord
	if r.reuse && err == nil && w.read(s.checkFile, &previous) == nil && previous.Inputs == before && previous.Status == "passed" && previous.Exit == 0 && previous.At != "" {
		return Object{"check": r.check, "reused": true, "verified_at": previous.At, "inputs": before, "exit_code": 0, "previous_elapsed_ms": previous.ElapsedMS, "cwd": w.rel(s.dir)}, 0, nil
	}
	// Invalidate a previous success before starting, including on interruption.
	record := checkRecord{Inputs: before, At: now(), Status: "running", Exit: -1}
	if e := w.save(s.checkFile, record); e != nil {
		return nil, 1, e
	}
	logs, e := openRunLogs(s.env["DEV_MGMT_LOG_DIR"])
	if e != nil {
		return nil, 1, e
	}
	result, code, e := w.executeChild(ctx, cmd, r.timeout, logs)
	data := result.(Object)
	record.At = now()
	record.ElapsedMS = data["elapsed_ms"].(int64)
	record.Exit = code
	record.Status = "failed"
	if code == 0 && e == nil {
		record.Status = "unverified"
		if err == nil {
			if after, err := w.checkInputs(cmd, r, s); err == nil && before == after {
				record.Status = "passed"
			}
		}
	}
	data["check"], data["reused"], data["evidence"], data["inputs"] = r.check, false, record.Status, record.Inputs
	if saveErr := w.save(s.checkFile, record); saveErr != nil {
		data["evidence"] = "not_saved"
		return data, max(code, 1), errors.Join(e, errors.New("子进程已结束，验证证据保存失败"))
	}
	return data, code, e
}
