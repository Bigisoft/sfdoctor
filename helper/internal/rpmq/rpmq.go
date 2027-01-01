// Package rpmq asks the phone's package database and builds the four kinds of
// install call the doctor makes.
package rpmq

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sfdoctor/internal/run"
)

// Pkg is an installed package as the database has it.
type Pkg struct {
	Name, Version, Release, Arch, SourceRPM string
	HeaderSHA256, HeaderSHA1                string
	InstallTime                             int64
}

// FileName is the name its package file has in a release.
func (p Pkg) FileName() string { return p.Name + "-" + p.VerRel() + "." + p.Arch + ".rpm" }

// VerRel is the version and release in one.
func (p Pkg) VerRel() string { return p.Version + "-" + p.Release }

// TestBuild says whether this is a build that was never released.
func (p Pkg) TestBuild() bool { return p.Version == "0.0.0" || strings.HasPrefix(p.Version, "0.0.0.") }

// Q asks the package database.
type Q struct{ R run.Runner }

// the format is fixed: no text from outside ever gets into it
const format = `%{NAME}|%{VERSION}|%{RELEASE}|%{ARCH}|%{SOURCERPM}|%{SHA256HEADER}|%{SHA1HEADER}|%{INSTALLTIME}\n`

const (
	listMax = 8 << 20
	limit   = 2 * time.Minute
)

var nameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]*$`)

func checkNames(names ...string) error {
	for _, n := range names {
		if !nameRe.MatchString(n) {
			return fmt.Errorf("%q is not a package name", n)
		}
	}
	return nil
}

func (q Q) ask(ctx context.Context, args ...string) (run.Result, error) {
	r, err := q.R.Run(ctx, run.Cmd{Argv: append([]string{"rpm"}, args...), Timeout: limit, MaxOut: listMax})
	if err != nil {
		return r, err
	}
	if r.TimedOut {
		return r, fmt.Errorf("rpm %s: no answer", args[0])
	}
	for _, l := range strings.Split(r.Out, "\n") {
		if strings.HasPrefix(l, "error:") {
			return r, fmt.Errorf("rpm %s: %s", args[0], l)
		}
	}
	return r, nil
}

func parse(out string) []Pkg {
	var l []Pkg
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "|")
		if len(f) != 8 || !nameRe.MatchString(f[0]) {
			continue
		}
		for i := range f {
			if f[i] == "(none)" {
				f[i] = ""
			}
		}
		t, _ := strconv.ParseInt(f[7], 10, 64)
		l = append(l, Pkg{f[0], f[1], f[2], f[3], f[4], f[5], f[6], t})
	}
	return l
}

// Installed looks these packages up. One that is not installed is not in the
// answer; one the database has twice, after a broken transaction, has two
// entries.
func (q Q) Installed(ctx context.Context, names ...string) (map[string][]Pkg, error) {
	m := map[string][]Pkg{}
	if err := checkNames(names...); err != nil || len(names) == 0 {
		return m, err
	}
	r, err := q.ask(ctx, append([]string{"-q", "--qf", format}, names...)...)
	if err != nil {
		return nil, err
	}
	for _, p := range parse(r.Out) {
		m[p.Name] = append(m[p.Name], p)
	}
	return m, nil
}

// All lists every installed package.
func (q Q) All(ctx context.Context) ([]Pkg, error) {
	r, err := q.ask(ctx, "-qa", "--qf", format)
	if err != nil {
		return nil, err
	}
	l := parse(r.Out)
	if r.Exit != 0 || len(l) == 0 { // one that broke off would make the rest look uninstalled
		return nil, fmt.Errorf("the package database gave no whole list (status %d)", r.Exit)
	}
	return l, nil
}

// Group picks the packages built from the same source package, in the order
// they are listed.
func Group(all []Pkg, main Pkg) []Pkg {
	var l []Pkg
	for _, p := range all {
		if p == main || (main.SourceRPM != "" && p.SourceRPM == main.SourceRPM) {
			l = append(l, p)
		}
	}
	return l
}

// Owner names the package a file belongs to, "" when none does.
func (q Q) Owner(ctx context.Context, path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", fmt.Errorf("%q is not a plain absolute path", path)
	}
	r, err := q.ask(ctx, "-qf", "--qf", `%{NAME}\n`, path)
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(strings.TrimSpace(r.Out), "\n")
	switch {
	case r.Exit == 0 && nameRe.MatchString(first):
		return first, nil
	case strings.Contains(r.Out, "is not owned by any package"):
		return "", nil
	}
	return "", fmt.Errorf("rpm -qf %s: status %d", path, r.Exit)
}

// Files lists what a package brought.
func (q Q) Files(ctx context.Context, name string) ([]string, error) {
	if err := checkNames(name); err != nil {
		return nil, err
	}
	r, err := q.ask(ctx, "-ql", name)
	if err != nil {
		return nil, err
	}
	if r.Exit != 0 {
		return nil, fmt.Errorf("rpm -ql %s: status %d", name, r.Exit)
	}
	var l []string
	for _, f := range strings.Split(r.Out, "\n") {
		if strings.HasPrefix(f, "/") {
			l = append(l, f)
		}
	}
	return l, nil
}

// Verify compares a package's files and dependencies with the phone.
func (q Q) Verify(ctx context.Context, name string) (Verify, error) {
	if err := checkNames(name); err != nil {
		return Verify{}, err
	}
	r, err := q.ask(ctx, "-V", name)
	if err != nil {
		return Verify{}, err
	}
	if strings.Contains(r.Out, "package "+name+" is not installed") {
		return Verify{}, fmt.Errorf("%s is not installed", name)
	}
	return ParseVerify(r.Out), nil
}

// Mode is the kind of install.
type Mode int

const (
	Reinstall Mode = iota // the version that is there, once more
	GoBack                // an older version over a newer one
	Fresh                 // a package that is not there
	Settle                // the version that counts, when the database has two
)

// Install gives package files to rpm in one transaction. Nothing is forced:
// what rpm refuses stays refused. Only the trial run has a time limit.
func (q Q) Install(ctx context.Context, files []string, m Mode, testOnly bool) (run.Result, error) {
	if len(files) == 0 {
		return run.Result{}, fmt.Errorf("no package files")
	}
	for _, f := range files {
		if !filepath.IsAbs(f) || filepath.Clean(f) != f || !strings.HasSuffix(f, ".rpm") {
			return run.Result{}, fmt.Errorf("%q is not a package file", f)
		}
	}
	c := run.Cmd{Argv: []string{"rpm", "-U"}, Timeout: run.NoLimit}
	switch m {
	case Reinstall:
		c.Argv = append(c.Argv, "--replacepkgs")
	case GoBack:
		c.Argv = append(c.Argv, "--oldpackage")
	case Settle:
		// the other entry can be a newer one, which rpm would not replace
		c.Argv = append(c.Argv, "--replacepkgs", "--oldpackage")
	}
	if testOnly {
		c.Argv, c.Timeout = append(c.Argv, "--test"), limit
	}
	c.Argv = append(c.Argv, files...)
	return q.R.Run(ctx, c)
}
