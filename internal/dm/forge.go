package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Prefer the user's authenticated platform connector when available. This
// adapter uses the existing gh/glab session without handling its access token.
type platformClient interface {
	call(method, path string, payload any, dst any) error
}
type platformCLI struct{ kind, host, dir string }

func (c platformCLI) call(method, path string, payload any, dst any) error {
	tool := "gh"
	if c.kind == "gitlab" {
		tool = "glab"
	}
	args := []string{"api", "--hostname", c.host, "--method", method, path}
	var body []byte
	if payload != nil {
		var e error
		body, e = json.Marshal(payload)
		if e != nil {
			return e
		}
		args = append(args, "--input", "-")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = c.dir
	cmd.Stdin = bytes.NewReader(body)
	cmd.Env = append(gitEnv(), "GH_PROMPT_DISABLED=1", "NO_COLOR=1")
	var response bytes.Buffer
	cmd.Stdout = &response
	if e := cmd.Run(); e != nil {
		return fmt.Errorf("%s API 调用失败，请核实账号、主机和平台实际结果", tool)
	}
	if e := json.Unmarshal(response.Bytes(), dst); e != nil {
		return errors.New("未识别平台回执，请核对平台实际状态")
	}
	return nil
}

type forgeArgs struct {
	Draft        bool   `json:"draft"`
	ReviewTarget string `json:"review_target"`
	Repo         string `json:"repo"`
	ID           string `json:"id"`
	Host         string `json:"host"`
	Platform     string `json:"platform"`
	Project      string `json:"project"`
	Account      string `json:"account"`
	Action       string `json:"action"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	Verification string `json:"verification"`
	Confirm      bool   `json:"confirm"`
	Plan         string `json:"plan"`
}
type forge struct {
	api     platformClient
	root    string
	request forgeArgs
}

var hostPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]+)?$`)
var projectPiece = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

func platformRoot(a forgeArgs) (string, error) {
	if valid(a.ID, a.Repo) != nil || a.Account == "" || !hostPattern.MatchString(a.Host) || a.Number < 0 || !slices.Contains([]string{"github", "gitlab"}, a.Platform) {
		return "", errors.New("请明确任务或问题、仓库、平台、主机、项目和已授权账号")
	}
	parts := strings.Split(a.Project, "/")
	if len(parts) < 2 || a.Platform == "github" && len(parts) != 2 {
		return "", errors.New("请核实项目路径")
	}
	for _, x := range parts {
		if !projectPiece.MatchString(x) {
			return "", errors.New("无效的项目路径")
		}
	}
	if a.Platform == "gitlab" {
		return "projects/" + url.PathEscape(a.Project), nil
	}
	return "repos/" + a.Project, nil
}
func remoteMatches(raw string, a forgeArgs) bool {
	host, project := "", ""
	if strings.Contains(raw, "://") {
		u, e := url.Parse(raw)
		if e != nil || !slices.Contains([]string{"ssh", "https"}, u.Scheme) || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
		host = u.Host
		project = strings.TrimPrefix(u.Path, "/")
		if u.Scheme == "ssh" {
			host = u.Hostname()
		}
	} else {
		_, raw, ok := strings.Cut(raw, "@")
		if !ok {
			return false
		}
		host, project, _ = strings.Cut(raw, ":")
	}
	return strings.EqualFold(host, a.Host) && strings.TrimSuffix(strings.TrimSuffix(project, "/"), ".git") == a.Project
}
func (w *workspace) forge(a forgeArgs, g git, d delivery, review bool) (forge, error) {
	root, e := platformRoot(a)
	if e != nil {
		return forge{}, e
	}
	if e = safeObject(a); e != nil {
		return forge{}, e
	}
	if d.Platform != "" && a.Platform != d.Platform {
		return forge{}, errors.New("托管平台与登记不符")
	}
	if _, e = g.remoteHash(d.TargetRemote, false); e != nil {
		return forge{}, e
	}
	raw, e := g.run("remote", "get-url", d.TargetRemote)
	if e != nil || !remoteMatches(raw, a) {
		return forge{}, errors.New("目标远端与指定主机或项目不匹配")
	}
	if review {
		push, e := g.run("remote", "get-url", "--push", d.PushRemote)
		if e != nil || !remoteMatches(push, a) {
			return forge{}, errors.New("跨项目请求请使用已有平台连接器核实来源和目标")
		}
	}
	f := forge{platformCLI{a.Platform, a.Host, w.Root}, root, a}
	if w.external != nil {
		f.api = outsideClient{f.api, w.external}
	}
	if e = f.account(); e != nil {
		return forge{}, e
	}
	return f, nil
}
func (f forge) account() error {
	var user struct {
		Login    string
		Username string
	}
	if e := f.api.call("GET", "user", nil, &user); e != nil {
		return e
	}
	login := user.Login
	if f.request.Platform == "gitlab" {
		login = user.Username
	}
	if login != f.request.Account {
		return errors.New("平台实际登录身份与预期不符")
	}
	return nil
}
func (f forge) urlMatches(link, kind string, number int) bool {
	if number < 1 || !publicLink(link) {
		return false
	}
	u, e := url.Parse(link)
	if e != nil || !strings.EqualFold(u.Host, f.request.Host) {
		return false
	}
	seg := "issues"
	if kind == "review" {
		seg = "pull"
	}
	if f.request.Platform == "gitlab" {
		if kind == "review" {
			seg = "merge_requests"
		}
		seg = "-/" + seg
	}
	return strings.TrimSuffix(u.Path, "/") == "/"+f.request.Project+"/"+seg+"/"+strconv.Itoa(number)
}

// A separate local intention survives timeouts. A second write requires
// reconciliation first, including when the receipt was lost on the network.
func (f forge) authorize(w *workspace, kind string, scope Object) (Object, string, error) {
	a := f.request
	a.Plan = ""
	a.Confirm = false
	key := fingerprint([]any{a, scope, kind})
	plan := Object{"plan": key, "operation": a.Action, "account": a.Account, "host": a.Host, "project": a.Project, "scope": scope}
	file := "local/forge/" + fingerprint([]string{kind, a.ID, a.Repo, a.Host, a.Project, a.Action}) + ".yaml"
	var old struct{ State string }
	if e := optional(w.read(file, &old)); e != nil {
		return nil, file, e
	}
	if old.State == "unknown" {
		return plan, file, errors.New("UNKNOWN_RECEIPT 上次写入结果未知，请用 read 和实际编号查证，禁止重发")
	}
	if !f.request.Confirm {
		return plan, file, nil
	}
	if f.request.Plan != key {
		return plan, file, errors.New("PLAN_CHANGED 平台或交付输入已变化")
	}
	return plan, file, w.save(file, Object{"state": "unknown", "plan": key, "number": scope["number"], "at": now()})
}
func (f forge) receipt(w *workspace, kind, link string) error {
	a := f.request
	for _, action := range []string{"create", "update", "merge", "close"} {
		file := "local/forge/" + fingerprint([]string{kind, a.ID, a.Repo, a.Host, a.Project, action}) + ".yaml"
		var old struct {
			State  string
			Number int
		}
		if e := optional(w.read(file, &old)); e != nil {
			return e
		}
		if old.State == "unknown" {
			if old.Number > 0 && !f.urlMatches(link, kind, old.Number) {
				return errors.New("待核实写入的编号与回执不一致")
			}
			if e := w.save(file, Object{"state": "observed", "url": link, "at": now()}); e != nil {
				return e
			}
		}
	}
	return nil
}
