package dm

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const runLineSize = 64 << 10
const runSegmentSize = 4 << 20
const runSegments = 3

// Never reopen or delete a previous run based on a file name. Rewind only
// handles created exclusively by this invocation, keeping the newest segments.
type runLog struct {
	prefix      string
	files       []*os.File
	current     int
	rotations   int
	limit, used int
	pending     []byte
	long, key   bool
	err         error
}

func logNames(dir string) (string, string) {
	prefix := filepath.Join(dir, "run-"+time.Now().UTC().Format("20060102T150405.000Z")+"-"+rand.Text()[:12])
	return prefix + ".out", prefix + ".err"
}

func openRunLogs(dir string) ([2]*runLog, error) {
	out, errOut := logNames(dir)
	return createLogPair(out, errOut)
}

func createLogPair(out, errOut string) ([2]*runLog, error) {
	logs := [2]*runLog{{prefix: out, limit: runSegmentSize}, {prefix: errOut, limit: runSegmentSize}}
	for i, l := range logs {
		if e := l.segment(); e != nil {
			for _, prev := range logs[:i] {
				_ = prev.finish()
			}
			return logs, e
		}
	}
	return logs, nil
}

func (l *runLog) segment() error {
	if len(l.files) < runSegments {
		next := len(l.files)
		p := fmt.Sprintf("%s.%d.log", l.prefix, next+1)
		f, e := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if e != nil {
			return e
		}
		if e = privateAccess(p, false); e != nil {
			_ = f.Close()
			return e
		}
		l.files = append(l.files, f)
		l.current = next
	} else {
		next := (l.current + 1) % len(l.files)
		f := l.files[next]
		if _, e := f.Seek(0, 0); e != nil {
			return e
		}
		if e := f.Truncate(0); e != nil {
			return e
		}
		l.current = next
	}
	if l.used > 0 {
		l.rotations++
	}
	l.used = 0
	return nil
}

var runSensitive = regexp.MustCompile(`(?i)(?:password|passwd|authorization|api[-_]?key|cookie|token|credential|secret|private[-_]?key|pwd)["']?\s*[:=]|\bbearer\s+\S+|[a-z0-9+.\-]+://[^/\s]+:[^/\s]+@`)
var runANSI = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")

// Buffer complete lines across pipe reads. Drop an oversized line as a
// whole, so a suffix of a token never becomes a separate visible line.
func (l *runLog) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 && l.err == nil {
		var line []byte
		var end bool
		line, p, end = bytes.Cut(p, []byte{'\n'})
		if len(line)+len(l.pending) > runLineSize {
			l.long = true
		}
		if !l.long {
			l.pending = append(l.pending, line...)
		}
		if end {
			l.emit()
		}
	}
	// Keep draining both pipes on a disk fault. finish reports the saved error.
	return n, nil
}

func (l *runLog) emit() {
	b := bytes.TrimSuffix(l.pending, []byte{'\r'})
	if bytes.Contains(b, []byte{27}) {
		b = runANSI.ReplaceAll(b, nil)
	}
	if bytes.Contains(b, []byte("-----BEGIN ")) {
		l.key = true
	}
	line := b
	switch {
	case l.long:
		line = []byte("[已省略过长行]")
	case l.key || bytes.IndexByte(b, 0) >= 0 || secret.Match(b) || runSensitive.Match(b):
		line = []byte("[已隐藏敏感输出]")
	}
	if bytes.Contains(b, []byte("-----END ")) {
		l.key = false
	}
	line = append(line, '\n')
	if l.used > 0 && l.used+len(line) > l.limit {
		l.err = l.segment()
	}
	if l.err == nil {
		_, l.err = l.files[l.current].Write(line)
		l.used += len(line)
	}
	l.pending = l.pending[:0]
	l.long = false
}

func (l *runLog) finish() error {
	if l.err == nil && (l.long || len(l.pending) > 0) {
		l.emit()
	}
	for _, f := range l.files {
		if e := f.Close(); l.err == nil {
			l.err = e
		}
	}
	return l.err
}

func (l *runLog) paths(w *workspace) []string {
	var paths []string
	for i := 1; i <= len(l.files); i++ {
		paths = append(paths, w.rel(l.files[(l.current+i)%len(l.files)].Name()))
	}
	return paths
}
