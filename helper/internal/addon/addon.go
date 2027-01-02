// Package addon finds the add-ons on the phone. Nothing is listed in the code:
// an add-on is an installed package with a line in the update registry or with
// a description file.
package addon

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"sfdoctor/internal/desc"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
)

// Dirs says where to look.
type Dirs struct {
	Registry    string
	Desc        desc.Dirs
	SelfPackage string // the doctor is not one of its own patients
}

// Addon is one add-on with all packages that belong to it.
type Addon struct {
	ID, Name, Repo string
	Main           rpmq.Pkg
	Members        []rpmq.Pkg // installed packages from the same source, Main included
	Desc           desc.Description
	Source         desc.Source
	DescError      string // why its description does not count
	Twice          bool   // the package database has a member twice
}

var (
	idRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9+._-]{0,63}$`)
	repoRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	maxLine = int64(4096)
)

// ValidID says whether a text can be the name of an add-on at all.
func ValidID(s string) bool { return idRe.MatchString(s) && !strings.HasSuffix(s, "\n") }

// Discover lists the add-ons among the installed packages, sorted by ID.
func Discover(ctx context.Context, q rpmq.Q, d Dirs, all []rpmq.Pkg) ([]Addon, error) {
	type entry struct{ repo, name string }
	found := map[string]entry{}
	for _, f := range names(d.Registry, "") {
		if b, err := run.ReadFile(filepath.Join(d.Registry, f), maxLine, d.Desc.Trust); err == nil {
			if repo, name, ok := registryLine(string(b), f); ok {
				found[f] = entry{repo, name}
			}
		}
	}
	for _, dir := range []string{d.Desc.Own, d.Desc.Local} {
		for _, f := range names(dir, ".json") {
			if _, ok := found[f]; !ok {
				found[f] = entry{name: f}
			}
		}
	}
	newest := map[string]rpmq.Pkg{}
	twice := map[string]bool{}
	for _, p := range all {
		have, ok := newest[p.Name]
		twice[p.Name] = twice[p.Name] || ok
		if !ok || p.InstallTime > have.InstallTime {
			newest[p.Name] = p
		}
	}
	once := make([]rpmq.Pkg, 0, len(newest))
	for _, p := range newest {
		once = append(once, p)
	}
	slices.SortFunc(once, func(a, b rpmq.Pkg) int { return strings.Compare(a.Name, b.Name) })

	// of several names from one source package the one the source is named
	// after is the add-on, else the shortest
	order := make([]string, 0, len(found))
	for id := range found {
		if _, ok := newest[id]; ok && id != d.SelfPackage && ValidID(id) {
			order = append(order, id)
		}
	}
	rank := func(id string) int {
		if strings.HasPrefix(newest[id].SourceRPM, id+"-"+newest[id].VerRel()+".") {
			return 0
		}
		return len(id)
	}
	slices.SortFunc(order, func(a, b string) int {
		if r := rank(a) - rank(b); r != 0 {
			return r
		}
		return strings.Compare(a, b)
	})
	taken := map[string]bool{}
	var l []Addon
	for _, id := range order {
		if taken[id] {
			continue
		}
		a := Addon{ID: id, Name: safeName(found[id].name), Repo: found[id].repo, Main: newest[id],
			Members: rpmq.Group(once, newest[id])}
		for _, m := range a.Members {
			taken[m.Name] = true
			a.Twice = a.Twice || twice[m.Name]
		}
		var err error
		a.Desc, a.Source, err = desc.Load(d.Desc, id, func(path string) (string, error) { return q.Owner(ctx, path) })
		if err != nil {
			a.DescError = err.Error()
		}
		if a.Desc.Name != "" {
			a.Name = a.Desc.Name
		}
		if a.Name == "" {
			a.Name = id
		}
		l = append(l, a)
	}
	slices.SortFunc(l, func(a, b Addon) int { return strings.Compare(a.ID, b.ID) })
	return l, nil
}

// names lists the files of a folder, without the ending they must have.
func names(dir, ending string) []string {
	es, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var l []string
	for _, e := range es {
		if n, ok := strings.CutSuffix(e.Name(), ending); ok && n != "" {
			l = append(l, n)
		}
	}
	return l
}

// registryLine reads "<package> <owner>/<repo> <shown name>".
func registryLine(text, file string) (repo, name string, ok bool) {
	for _, l := range strings.Split(text, "\n") {
		f := strings.SplitN(l, " ", 3)
		if len(f) == 3 && f[0] == file && repoRe.MatchString(f[1]) && strings.TrimSpace(f[2]) != "" {
			return f[1], f[2], true
		}
	}
	return "", "", false
}

func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s)
	r := []rune(strings.TrimSpace(s))
	return string(r[:min(len(r), 40)])
}

// Watched picks the installed packages whose update can undo one of the
// add-ons. They are part of the answer to "did the system change".
func Watched(l []Addon, all []rpmq.Pkg) []rpmq.Pkg {
	named := map[string]bool{}
	for _, a := range l {
		for _, w := range a.Desc.Watch {
			named[w] = true
		}
	}
	var got []rpmq.Pkg
	for _, p := range all {
		if named[p.Name] {
			got = append(got, p)
		}
	}
	return got
}
