package rpmq

import (
	"regexp"
	"strings"
)

// Finding is one file that is not as its package brought it.
type Finding struct {
	Path                   string
	Missing, Content, Link bool
}

// Verify is what rpm -V found wrong, without what does not matter.
type Verify struct {
	Files     []Finding
	UnmetDeps []string
}

// "S.5....T.  c /etc/x.conf" or "missing   g /var/lib/x"
var (
	verifyLine = regexp.MustCompile(`^(missing|[.?A-Z0-9]{8,9}) +(?:([a-z]) )? *(/.*)$`)
	needLine   = regexp.MustCompile(`^\s+(.+) is needed by (?:\(installed\) )?\S+$`)
)

// ParseVerify reads the output of rpm -V. A file counts only when it is
// missing, has other content or is a link to elsewhere: time, size alone,
// owner and mode change on purpose in many places. Config files and files the
// package only names (ghosts) are expected to differ.
func ParseVerify(out string) Verify {
	var v Verify
	for _, l := range strings.Split(out, "\n") {
		if m := needLine.FindStringSubmatch(l); m != nil {
			v.UnmetDeps = append(v.UnmetDeps, m[1])
			continue
		}
		m := verifyLine.FindStringSubmatch(l)
		if m == nil || m[2] == "c" || m[2] == "g" {
			continue
		}
		f := Finding{Path: m[3]}
		if m[1] == "missing" {
			f.Missing = true
		} else {
			f.Content = m[1][2] == '5'
			f.Link = m[1][4] == 'L'
		}
		if f.Missing || f.Content || f.Link {
			v.Files = append(v.Files, f)
		}
	}
	return v
}
