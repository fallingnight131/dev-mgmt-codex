package dm

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const captureFile = "local/figure-inbox.yaml"

type capture struct {
	ID       string `json:"id" yaml:"id"`
	Session  string `json:"session" yaml:"session"`
	Turn     string `json:"turn" yaml:"turn"`
	At       string `json:"created_at" yaml:"created_at"`
	Kind     string `json:"kind" yaml:"kind"`
	Original string `json:"original_path,omitempty" yaml:"original_path,omitempty"`
	Path     string `json:"path,omitempty" yaml:"path,omitempty"`
	SHA      string `json:"sha256,omitempty" yaml:"sha256,omitempty"`
	State    string `json:"state" yaml:"state"`
	Note     string `json:"note,omitempty" yaml:"note,omitempty"`
}
type captures map[string]capture
type historyInput struct {
	cwd     string
	Session string `json:"session" yaml:"session"`
	Turn    string `json:"turn" yaml:"turn"`
	At      string `json:"created_at" yaml:"created_at"`
	Message string `json:"message" yaml:"message"`
	Confirm bool   `json:"confirm" yaml:"confirm"`
}

func (w *workspace) captures() (captures, error) {
	m := captures{}
	if e := optional(w.read(captureFile, &m)); e != nil {
		return nil, e
	}
	if m == nil || safeObject(m) != nil {
		return nil, errors.New("请核对图册收件箱")
	}
	for id, c := range m {
		if c.ID != id || valid(id, c.Session, c.Turn) != nil || (c.Kind != "link" && c.Kind != "mmd" && c.Kind != "svg") || !slices.Contains([]string{"waiting", "saved", "dismissed"}, c.State) {
			return nil, errors.New("图册收件记录损坏")
		}
	}
	return m, nil
}
func (c capture) staged() string {
	ext := "." + c.Kind
	if c.Kind == "link" && (figureImage(c.Original) || figureSource(c.Original)) {
		ext = strings.ToLower(filepath.Ext(c.Original))
	}
	return meta + "/local/figure-inbox/" + c.ID + ext
}

var pictureLink = regexp.MustCompile(`!\[[^\]\r\n]*\]\((<[^>\r\n]+>|(?:[^()\r\n]|\([^()\r\n]*\))+?)\)`)
var pictureFence = regexp.MustCompile("(?ms)^[ \\t]*(\x60\x60\x60|~~~)[ \\t]*([a-zA-Z0-9_-]*)[^\\n]*\\n(.*?)^[ \\t]*(\x60\x60\x60|~~~)[ \\t]*\\r?$")

// Reject remote locations and protected paths before any file access.
// A link outside this workspace stays a gap until reviewed by the user.
func (w *workspace) capturePath(s string) string {
	path, e := url.PathUnescape(strings.Trim(strings.TrimSpace(s), "<>"))
	if e != nil || strings.Contains(path, "://") || strings.HasPrefix(path, "//") || strings.HasPrefix(path, "\\\\") {
		return ""
	}
	path = strings.TrimPrefix(filepath.ToSlash(path), "./")
	if len(path) > 3 && path[0] == '/' && filepath.VolumeName(path[1:]) != "" {
		path = path[1:]
	}
	if filepath.IsAbs(path) {
		path, e = filepath.Rel(w.Root, path)
		if e != nil {
			return ""
		}
	}
	path = filepath.ToSlash(path)
	if !figureImage(path) && !figureSource(path) || protectedPicture(path) || !filepath.IsLocal(path) || safeText(path) != nil {
		return ""
	}
	for _, part := range strings.Split(path, "/") {
		if !portable(part) {
			return ""
		}
	}
	return path
}

func (w *workspace) resolvePicture(body, cwd string) string {
	path := w.capturePath(body)
	if path == "" || cwd == "" || samePath(cwd, w.Root) || filepath.IsAbs(strings.Trim(body, "<>")) {
		return path
	}
	// Relative links in an active task resolve at its actual working
	// directory. Historical snippets use the workspace as their base.
	candidate := w.capturePath(filepath.Join(cwd, filepath.FromSlash(path)))
	if p, e := w.path(candidate); e == nil && exists(p) {
		return candidate
	}
	return path
}

type inlinePicture struct{ kind, body string }

// Count what appeared in the reply, independently of inbox deduplication,
// file availability and the user's decision to allow saving originals.
func replyPictures(message string) []inlinePicture {
	if !strings.Contains(message, "![") && !strings.Contains(message, "\x60\x60\x60") && !strings.Contains(message, "~~~") {
		return nil
	}
	var out []inlinePicture
	for _, block := range pictureFence.FindAllStringSubmatch(message, -1) {
		if block[1] != block[4] || strings.TrimSpace(block[3]) == "" {
			continue
		}
		switch strings.ToLower(block[2]) {
		case "mermaid", "mmd":
			out = append(out, inlinePicture{"mmd", block[3]})
		case "svg", "xml", "":
			if strings.HasPrefix(strings.TrimSpace(block[3]), "<svg") {
				out = append(out, inlinePicture{"svg", block[3]})
			}
		}
	}
	for _, item := range pictureLink.FindAllStringSubmatch(pictureFence.ReplaceAllString(message, ""), -1) {
		out = append(out, inlinePicture{"link", item[1]})
	}
	return out
}

func (w *workspace) captureMessage(in historyInput) ([]capture, error) {
	return w.capturePictures(in, replyPictures(in.Message))
}

// The same validation and byte limits apply to immediate delivery and
// lock contention. A deferred image must not depend on a transient source.
type preparedPicture struct {
	Item capture
	Data []byte
}

func (w *workspace) preparePictures(in historyInput, pictures []inlinePicture) ([]preparedPicture, error) {
	var batch []preparedPicture
	remaining := int64(16 << 20)
	seen := map[string]bool{}
	for _, pic := range pictures {
		kind, body := pic.kind, pic.body
		id := "cap-" + fingerprint([]string{in.Session, in.Turn, kind, body})[:24]
		if seen[id] {
			continue
		}
		if len(batch) >= 64 {
			return batch, errors.New("请分批补录，每次最多 64 项")
		}
		seen[id] = true
		c := capture{ID: id, Session: in.Session, Turn: in.Turn, At: in.At, Kind: kind, State: "waiting"}
		if kind == "link" {
			c.Path = w.resolvePicture(body, in.cwd)
			if c.Path == "" {
				c.Note = "仅有外部或无法解析的链接，请向原会话核实"
			} else {
				c.Original = c.Path
				body = ""
				p, err := w.path(c.Path)
				if err == nil {
					if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() && st.Size() <= remaining {
						remaining -= st.Size()
						if data, err := os.ReadFile(p); err == nil && len(data) > 0 && int64(len(data)) == st.Size() && !secret.Match(data) {
							body = string(data)
						}
					}
				}
				if body == "" {
					c.Note = "未复制，链接文件不可用、超限或需脱敏核实"
				}
			}
		} else if len(body) > 512<<10 || safeText(body) != nil || strings.ContainsRune(body, 0) {
			c.Note = "未收录过大或可能含敏感信息的内容，请人工核对"
		}
		if c.Note == "" {
			c.SHA = digest([]byte(body))
			c.Path = c.staged()
		} else {
			body = ""
		}
		batch = append(batch, preparedPicture{c, []byte(body)})
	}
	return batch, nil
}

func (w *workspace) capturePictures(in historyInput, pictures []inlinePicture) ([]capture, error) {
	batch, e := w.preparePictures(in, pictures)
	if e != nil {
		return nil, e
	}
	return w.receivePictures(batch)
}

func (w *workspace) receivePictures(batch []preparedPicture) ([]capture, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	m, e := w.captures()
	if e != nil {
		return nil, e
	}
	a, e := w.figures()
	if e != nil {
		return nil, e
	}
	known := map[string][]storedFile{}
	for _, f := range a.Figures {
		for _, v := range f.Versions {
			files := v.Links
			if v.Asset != "" {
				x, err := a.find(v.Asset)
				if err != nil || x.Removed != "" {
					continue
				}
				files = x.Files
			}
			for _, b := range files {
				known[b.SHA] = append(known[b.SHA], b)
			}
		}
	}
	hasOriginal := func(hash string) bool {
		for _, b := range known[hash] {
			if w.verifiedLinks([]storedFile{b}) == nil {
				return true
			}
		}
		return false
	}
	var added []capture
	staged := map[string][]byte{}
	for _, pic := range batch {
		c := pic.Item
		if _, ok := m[c.ID]; ok {
			continue
		}
		if c.Note == "" {
			if hasOriginal(c.SHA) {
				continue
			}
			staged[c.staged()] = pic.Data
		}
		added = append(added, c)
		m[c.ID] = c
	}
	for _, path := range keys(staged) {
		dst, err := w.path(path)
		if err != nil {
			return nil, err
		}
		data := staged[path]
		if err = seed(dst, data); err != nil {
			return nil, err
		}
		if h, err := sumFile(dst); err != nil || h != digest(data) {
			return nil, errors.New("收件文件已变化")
		}
	}
	if len(added) > 0 {
		e = w.save(captureFile, m)
	}
	return added, e
}
func collectFigures(w *workspace, in historyInput) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	if !in.Confirm || valid(in.Session, in.Turn) != nil || in.Message == "" {
		return nil, errors.New("请指定获准补录的会话、轮次和图片片段")
	}
	if in.Session != w.Actor {
		if e := w.require("primary"); e != nil {
			return nil, e
		}
	}
	if in.At == "" {
		in.At = now()
	}
	if _, e := time.Parse(time.RFC3339Nano, in.At); e != nil {
		return nil, e
	}
	added, e := w.captureMessage(in)
	return Object{"added": added, "count": len(added)}, e
}

func (m captures) waiting(session string) []capture {
	var items []capture
	for _, id := range keys(m) {
		c := m[id]
		if c.State == "waiting" && (session == "" || c.Session == session) {
			items = append(items, c)
		}
	}
	return items
}
func figureInbox(w *workspace, _ empty) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	m, e := w.captures()
	if e != nil {
		return nil, e
	}
	session := w.Actor
	if w.require("primary") == nil {
		session = ""
	}
	items := w.waitingFor(m, session)
	return Object{"items": items, "count": len(items)}, nil
}

func (w *workspace) openCapture(id string) (captures, capture, error) {
	m, e := w.captures()
	if e != nil {
		return nil, capture{}, e
	}
	c := m[id]
	if c.State != "waiting" || (w.Actor != c.Session && w.require("primary") != nil && !w.previousActors(w.Actor)[c.Session]) {
		return nil, c, errors.New("无权处理或收件项已完成")
	}
	return m, c, nil
}
func (w *workspace) captureSource(in *figureInput) (string, error) {
	_, c, e := w.openCapture(in.Capture)
	if e != nil {
		return "", e
	}
	in.Session, in.Turn, in.At = c.Session, c.Turn, c.At
	if (in.Origin == "missing" || c.Path == "" && len(in.Files) > 0) && c.SHA == "" {
		return "", nil
	}
	if c.Path == "" {
		return "", errors.New("缺少可读取的原件，请核实或仅登记缺失线索")
	}
	if c.Kind == "link" && c.SHA == "" {
		if w.capturePath(c.Path) != c.Path {
			return "", errors.New("链接范围无效")
		}
	} else {
		p, e := w.path(c.staged())
		if e != nil || c.Path != c.staged() {
			return "", errors.New("临时原件路径不符")
		}
		if h, e := sumFile(p); e != nil || h != c.SHA {
			return "", errors.New("临时原件已变化")
		}
	}
	return c.Path, nil
}

func (w *workspace) finishCapture(id, state, note string) error {
	m, c, e := w.openCapture(id)
	if e != nil {
		return e
	}
	c.State, c.Note = state, note
	m[id] = c
	if e = w.save(captureFile, m); e != nil {
		return e
	}
	// Only discard our temporary copy after import or explicit dismissal.
	if c.SHA != "" && c.Path == c.staged() {
		p, e := w.path(c.Path)
		if e != nil {
			return e
		}
		if h, e := sumFile(p); e == nil && h == c.SHA {
			return os.Remove(p)
		}
	}
	return nil
}

type discardCapture struct {
	ID      string `json:"id" yaml:"id"`
	Reason  string `json:"reason" yaml:"reason"`
	Confirm bool   `json:"confirm" yaml:"confirm"`
}

func dismissFigure(w *workspace, in discardCapture) (any, error) {
	if err := member(w); err != nil {
		return nil, err
	}
	if !in.Confirm || !allPresent(in.Reason) || safeObject(in) != nil {
		return nil, errors.New("需确认不纳入图册的原因")
	}
	e := w.finishCapture(in.ID, "dismissed", in.Reason)
	return Object{"id": in.ID, "dismissed": e == nil}, e
}

func (w *workspace) pictureHint(a lifecycleEvent) string {
	if a.Event != "UserPromptSubmit" {
		return ""
	}
	prompt := strings.ToLower(a.Prompt)
	for _, word := range []string{"图册", "图表", "图像", "图片", "画图", "张图", "流程图", "架构图", "时序图", "示意图", "设计图", "截图", "重绘", "mermaid", "svg", "diagram", "image", "draw "} {
		if strings.Contains(prompt, word) {
			return " 使用 dev-mgmt:workspace 图册指引，先 figure find 找原版，明确重绘才生成；新图在展示前核对脱敏并 figure save 保存原件与源码，展示用 figure show。"
		}
	}
	// A long-lived inbox contains historical records. Read it when resuming
	// work or reviewing pending items, not on each unrelated user message.
	switch strings.TrimSpace(prompt) {
	case "", "继续", "继续工作", "查看待办", "continue", "resume":
	default:
		return ""
	}
	if m, e := w.captures(); e == nil && len(w.waitingFor(m, a.Session)) > 0 {
		return " 有未登记图片，使用 dev-mgmt:workspace 的 figure inbox 核实原件，未保全的原件应在归档前处理。"
	}
	return ""
}

func (w *workspace) waitingFor(m captures, id string) []capture {
	if id == "" || len(m) == 0 {
		return m.waiting(id)
	}
	allowed := w.previousActors(id)
	var results []capture
	for _, c := range m.waiting("") {
		if allowed[c.Session] {
			results = append(results, c)
		}
	}
	return results
}
