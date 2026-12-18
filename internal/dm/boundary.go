package dm

import "strings"

// Compute independent fingerprints of index changes, remaining work and new
// files. Ignore diff hunk offsets that can change during a clean rebase.
func (g git) boundary() (string, error) {
	var parts []string
	for _, cached := range []bool{false, true} {
		args := []string{"diff", "--no-color", "--no-ext-diff", "--no-renames", "--binary", "--unified=0"}
		if cached {
			args = append(args, "--cached")
		}
		d, e := g.run(args...)
		if e != nil {
			return "", e
		}
		for _, line := range strings.Split(d, "\n") {
			if strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "@@ ") {
				continue
			}
			parts = append(parts, line)
		}
		parts = append(parts, "\x00")
	}
	extra, e := g.run("ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return "", e
	}
	for _, name := range paths(extra) {
		p, e := within(g.dir, name)
		if e != nil {
			return "", e
		}
		sha, e := sumFile(p)
		if e != nil {
			return "", e
		}
		parts = append(parts, name, sha)
	}
	return fingerprint(parts), nil
}
