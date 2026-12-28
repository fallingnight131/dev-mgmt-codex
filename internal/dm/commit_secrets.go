package dm

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Only the location, classification and a scope-bound ID leave the scanner.
// Match text and the per-line comparison keys never enter a receipt.
type secretFinding struct {
	ID     string `json:"id"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

type secretDecision struct {
	ID        string `json:"id"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
	Confirmed bool   `json:"confirmed,omitempty"`
}

type commitScan struct {
	head, group string
	findings    []secretFinding
	seen        map[string]bool
	reuse       map[string]string
	known       map[string]bool
}

func newCommitScan(head string, in commitArgs, files []string) *commitScan {
	group := fingerprint([]any{in.Review.Scope, in.Staged, in.Executor, files})
	return &commitScan{head: head, group: group, seen: map[string]bool{}}
}

var strongCredential = regexp.MustCompile("(?i)" + keyMaterial)

type matchLine struct {
	hash   string
	column int
}

// Compare complete matching lines within a path, including all lines of a
// multi-line match. Inserting unrelated lines is harmless. A copied line
// consumes a separate occurrence and cannot inherit the original's review.
func matchingLines(data []byte, visit func(matchLine, int, []byte)) {
	if bytes.Contains(data, []byte("\r\n")) {
		data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	}
	line, pos, left, right := 1, 0, 0, 0
	var hash string
	for _, span := range secret.FindAllIndex(data, -1) {
		start, end := span[0], span[1]
		if last := bytes.LastIndexByte(data[pos:start], '\n'); last >= 0 {
			line += bytes.Count(data[pos:start], []byte("\n"))
			left = pos + last + 1
			hash = ""
		}
		pos = start
		// Minified files can have many matches on a single long line.
		if hash == "" || end > right {
			right = len(data)
			if n := bytes.IndexByte(data[end:], '\n'); n >= 0 {
				right = end + n
			}
			hash = digest(data[left:right])
		}
		visit(matchLine{hash, start - left}, line, data[start:end])
	}
}

func (s *commitScan) inspect(g git, name string, data []byte) error {
	if !secret.Match(data) {
		return nil
	}
	before := map[matchLine]int{}
	if s.head != "" {
		entry, e := g.run("ls-tree", "-z", s.head, "--", name)
		if e != nil {
			return e
		}
		if strings.HasPrefix(entry, "100644 blob ") || strings.HasPrefix(entry, "100755 blob ") {
			old, _, e := g.exec(nil, "cat-file", "blob", s.head+":"+name)
			if e != nil {
				return e
			}
			matchingLines(old, func(key matchLine, _ int, _ []byte) { before[key]++ })
		}
	}
	if s.reuse == nil {
		s.reuse = map[string]string{}
		s.known = map[string]bool{}
	}
	known, e := g.reviews.load()
	if e != nil {
		return e
	}
	counts := map[matchLine]int{}
	matchingLines(data, func(key matchLine, _ int, _ []byte) { counts[key]++ })
	ordinal := map[matchLine]int{}
	blobHash := ""
	binary := bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
	matchingLines(data, func(key matchLine, line int, matched []byte) {
		f := secretFinding{File: name, Line: line, Kind: "assignment", Status: "added"}
		if before[key] > 0 {
			before[key]--
			f.Status = "historical"
		}
		switch {
		case strongCredential.Match(matched):
			f.Kind, f.Status = "key_material", "blocked"
		case binary:
			f.Kind, f.Status = "binary", "blocked"
		case bytes.HasPrefix(bytes.ToLower(matched), []byte("authorization:")):
			f.Kind = "authorization"
		}
		f.ID = fingerprint([]any{s.group, name, line, key.hash, key.column, f.Status})
		// Raw worktree bytes and Git's clean-filtered blob usually agree.
		if !s.seen[f.ID] {
			s.seen[f.ID] = true
			ordinal[key]++
			if f.Status != "blocked" {
				// Approval follows the exact pattern and occurrence, not a line
				// number, filename glob or a token-shaped substring alone.
				scope := []any{secret.String(), name, key.hash, key.column, counts[key], ordinal[key], f.Status}
				if f.Status == "added" {
					if blobHash == "" {
						blobHash = digest(data)
					}
					scope = append(scope, s.head, blobHash)
				}
				k := fingerprint(scope)
				s.reuse[f.ID] = k
				s.known[f.ID] = known[k]
			}
			s.findings = append(s.findings, f)
		}
	})
	return nil
}

// Check raw inputs before git add can write them to the object database.
// The final check also covers material introduced by clean filters.
func (s *commitScan) inspectFile(g git, name, path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if !st.Mode().IsRegular() {
		return errors.New("提交范围仅允许普通文件")
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	return s.inspect(g, name, data)
}

func (s *commitScan) check(decisions []secretDecision, final bool) error {
	reviews := map[string]secretDecision{}
	for _, d := range decisions {
		if _, ok := reviews[d.ID]; ok || !reviewDetail(d.Reason) {
			return errors.New("SECRET_REVIEW_INVALID 每个命中只复核一次，填写脱敏依据")
		}
		reviews[d.ID] = d
	}
	if slices.ContainsFunc(s.findings, func(f secretFinding) bool { return f.Status == "blocked" }) {
		return errors.New("SECRET_BLOCKED 疑似秘密涉及私钥、令牌或二进制内容，不能放行，请排除并安全处理")
	}
	for _, f := range s.findings {
		d, ok := reviews[f.ID]
		if !ok && s.known[f.ID] {
			continue
		}
		if !ok {
			return errors.New("SECRET_REVIEW_REQUIRED 请逐项核对疑似秘密的来源与基线，不得改写夹具规避检查")
		}
		if f.Status == "historical" && d.Decision != "unchanged" ||
			f.Status == "added" && (d.Decision != "false_positive" || !d.Confirmed) {
			return errors.New("SECRET_REVIEW_INVALID 历史项须复核未变且非真实凭据，新增误报须逐项取得用户明确确认")
		}
		delete(reviews, f.ID)
	}
	if final && len(reviews) > 0 {
		return errors.New("SECRET_REVIEW_CHANGED 存在无关或过期的复核，请按当前命中重新核对")
	}
	return nil
}
