package dm

import "strings"

func repoLease(id string) string { return "repo-" + fingerprint(strings.ToLower(id)) }
func taskLease(id string) string { return "task-" + fingerprint(strings.ToLower(id)) }

// An arbitrary command may write beyond its current checkout. Share the
// command barrier only for explicitly isolated checks with a named repo.
func (w *workspace) claimRun(r runOptions, owner func()) (func(), error) {
	gate, e := w.readerLease("mutation")
	if e != nil {
		owner()
		return nil, e
	}
	release := func() { gate(); owner() }
	if !r.isolated {
		cmd, e := w.lock("commands")
		if e != nil {
			release()
			return nil, e
		}
		return func() { cmd(); release() }, nil
	}
	cmd, e := w.readerLease("commands")
	if e != nil {
		release()
		return nil, e
	}
	repo, e := w.lock(repoLease(r.repo))
	if e != nil {
		cmd()
		release()
		return nil, e
	}
	return func() { repo(); cmd(); release() }, nil
}
