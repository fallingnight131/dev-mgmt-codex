package dm

import (
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
)

func forgeIssue(w *workspace, a forgeArgs) (any, error) {
	if e := member(w); e != nil {
		return nil, e
	}
	item, e := w.issue(a.ID)
	if e != nil {
		return nil, e
	}
	r, g, e := w.repo(a.Repo)
	if e != nil {
		return nil, e
	}
	d := r.Delivery
	if d.TargetRemote == "" {
		d.TargetRemote = r.Remote
	}
	f, e := w.forge(a, g, d, false)
	if e != nil {
		return nil, e
	}
	return f.issue(w, item)
}
func (f forge) issueRead(path string, num int) (apiRecord, error) {
	var r apiRecord
	if e := f.api.call("GET", path+"/"+strconv.Itoa(num), nil, &r); e != nil {
		return r, e
	}
	n, link := r.link()
	if r.IsPR != nil || r.State == "" || !f.urlMatches(link, "issue", n) || n != num {
		return r, errors.New("无法核实工单项目、类型或编号")
	}
	return r, nil
}
func (f forge) issue(w *workspace, item issue) (any, error) {
	a := f.request
	num := a.Number
	if !slices.Contains([]string{"create", "update", "read", "close"}, a.Action) {
		return nil, errors.New("未知工单动作")
	}
	path := f.root + "/issues"
	gitlab := a.Platform == "gitlab"
	if known := item.Ticket; known != nil {
		if known.Platform != a.Platform || known.Project != a.Project {
			return nil, errors.New("已有其他工单绑定，请先核对")
		}
		n, e := strconv.Atoi(known.Number)
		if e != nil || num > 0 && n != num || !f.urlMatches(known.URL, "issue", n) {
			return nil, errors.New("工单编号或主机不匹配")
		}
		num = n
	}
	if num == 0 && a.Action != "create" {
		return nil, errors.New("请提供现有工单编号")
	}
	if num != 0 && a.Action == "create" && item.Ticket == nil {
		return nil, errors.New("已有编号请改用 read 核实")
	}
	var current apiRecord
	if num > 0 {
		var e error
		current, e = f.issueRead(path, num)
		if e != nil {
			return nil, e
		}
		if a.Action == "read" || a.Action == "create" || a.Action == "close" && current.State == "closed" {
			return f.saveIssue(w, item, current)
		}
		if item.Ticket == nil {
			return nil, errors.New("先用 read 对应当前问题与工单")
		}
	}
	endpoint := path
	method := "POST"
	if num > 0 {
		method = "PATCH"
		if gitlab {
			method = "PUT"
		}
		endpoint += "/" + strconv.Itoa(num)
	}
	payload := Object{}
	if a.Action == "close" {
		if gitlab {
			payload["state_event"] = "close"
		} else {
			payload["state"] = "closed"
		}
	} else {
		title := a.Title
		if title == "" {
			title = item.Title
		}
		text := a.Body
		if text == "" {
			p, e := w.db("issues", item.ID, "draft.md")
			if e != nil {
				return nil, e
			}
			draft, e := os.ReadFile(p)
			if e != nil {
				return nil, errors.New("先创建并复核工单草稿")
			}
			text = string(draft)
		}
		if strings.TrimSpace(text) == "" || len(text) > 1<<20 || safeText(title, text) != nil {
			return nil, errors.New("请检查标题、正文及脱敏范围")
		}
		payload["title"] = title
		if gitlab {
			payload["description"] = text
		} else {
			payload["body"] = text
		}
	}
	scope := Object{"id": item.ID, "number": num, "revision": item.Revision, "updated": current.Updated, "state": current.State, "payload": payload}
	plan, _, e := f.authorize(w, "issue", scope)
	if e != nil || !a.Confirm {
		return plan, e
	}
	var reply apiRecord
	if e = f.api.call(method, endpoint, payload, &reply); e != nil {
		return plan, e
	}
	if num == 0 {
		num, _ = reply.link()
	}
	if num < 1 {
		return plan, errors.New("平台未返回工单编号，请查询实际结果")
	}
	observed, e := f.issueRead(path, num)
	if e != nil {
		return plan, e
	}
	if a.Action == "close" && observed.State != "closed" {
		return plan, errors.New("尚未核实工单已关闭")
	}
	return f.saveIssue(w, item, observed)
}
func (f forge) saveIssue(w *workspace, item issue, record apiRecord) (any, error) {
	number, link := record.link()
	item.Ticket = &ticket{Platform: f.request.Platform, Project: f.request.Project, Number: strconv.Itoa(number), URL: link, Status: record.State}
	if _, e := putIssue(w, item); e != nil {
		return nil, e
	}
	return item.Ticket, f.receipt(w, "issue", link)
}
