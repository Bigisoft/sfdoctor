// Package check looks at one add-on and says what is wrong with it. It changes
// nothing.
package check

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
)

// Problem is one thing that is wrong.
type Problem struct {
	Code    string // "files", "deps", "unit", "check:<id>", "twice"
	Text    string // the description's own sentence, if it has one
	After   string // what must restart before its repair shows
	File    string // the file, the unit or the missing part
	User    bool   // the unit is one of the user's session
	Repair  [][]string
	Fixable bool
}

// Result is what a look at one add-on found.
type Result struct {
	ID       string
	Problems []Problem
	Unfit    bool     // it needs parts this system does not have
	Failed   bool     // the package database gave no answer: nothing is known
	Unknown  []string // what could not be judged, in words
	Units    []Unit
	Passed   int // described checks that are fine
}

// Env is what a look needs from the phone.
type Env struct {
	R          run.Runner
	Q          rpmq.Q
	Session    *run.User
	SwitchedOn func(id string) bool
	Trust      func(string) error // nil: run.Trusted
}

// Evaluate looks at one add-on. all are the add-ons of this phone: one may
// change files of another on purpose.
func Evaluate(ctx context.Context, a addon.Addon, all []addon.Addon, e Env) Result {
	r := Result{ID: a.ID}
	add := func(p Problem) { r.Problems = append(r.Problems, p) }
	if a.Twice {
		add(Problem{Code: "twice", Fixable: true, After: a.Desc.Reinstall.After})
	}
	var files []string
	for _, m := range a.Members {
		v, err := e.Q.Verify(ctx, m.Name)
		if err != nil {
			r.Failed = true
			r.Unknown = append(r.Unknown, err.Error())
			return r
		}
		for _, f := range v.Files {
			if f.Content && !f.Missing && !f.Link && claimed(f.Path, a.ID, all, e.SwitchedOn) {
				continue
			}
			add(Problem{Code: "files", File: f.Path, Fixable: true, After: a.Desc.Reinstall.After})
		}
		for _, d := range v.UnmetDeps {
			r.Unfit = true
			add(Problem{Code: "deps", File: d})
		}
		l, err := e.Q.Files(ctx, m.Name)
		if err != nil {
			r.Failed = true
			r.Unknown = append(r.Unknown, err.Error())
			return r
		}
		files = append(files, l...)
	}
	r.Units = Units(ctx, e.R, files, e.Session)
	unjudged := 0
	for _, u := range r.Units {
		if !u.Judged {
			unjudged++
		}
		if u.Down() {
			add(Problem{Code: "unit", File: u.Name, User: u.User, Fixable: true})
		}
	}
	if unjudged > 0 {
		r.Unknown = append(r.Unknown, fmt.Sprintf("%d services could not be asked", unjudged))
	}
	for _, c := range a.Desc.Checks {
		p := Problem{Code: "check:" + c.ID, Text: c.Problem, After: c.After, Repair: c.Repair, Fixable: len(c.Repair) > 0}
		if c.Kind == "text" {
			bad, unread := textCheck(c)
			r.Unknown = append(r.Unknown, unread...)
			if len(bad) == 0 && len(unread) == 0 {
				r.Passed++
			}
			for _, f := range bad {
				p.File = f
				add(p)
			}
			continue
		}
		if err := CommandOK(ctx, c.Run, a, e); err != nil {
			r.Unknown = append(r.Unknown, err.Error())
			continue
		}
		res, err := e.R.Run(ctx, run.Cmd{Argv: c.Run})
		switch {
		case err != nil:
			r.Unknown = append(r.Unknown, err.Error())
		case res.TimedOut:
			r.Unknown = append(r.Unknown, c.Run[0]+" takes too long")
		case res.Exit != 0:
			add(p)
		default:
			r.Passed++
		}
	}
	return r
}

// CommandOK says whether a description may have this program run as root: only
// a file of the add-on's own packages that nobody but root can change.
func CommandOK(ctx context.Context, argv []string, a addon.Addon, e Env) error {
	trust := e.Trust
	if trust == nil {
		trust = run.Trusted
	}
	if err := trust(argv[0]); err != nil {
		if !strings.Contains(err.Error(), argv[0]) { // it can be about a folder above it
			err = fmt.Errorf("%s: %w", argv[0], err)
		}
		return err
	}
	return OwnFile(ctx, argv[0], a, e.Q)
}

// OwnFile says whether a file belongs to one of the add-on's packages.
func OwnFile(ctx context.Context, path string, a addon.Addon, q rpmq.Q) error {
	o, err := q.Owner(ctx, path)
	if err != nil {
		return err
	}
	if o == "" || !slices.ContainsFunc(a.Members, func(p rpmq.Pkg) bool { return p.Name == o }) {
		return fmt.Errorf("%s does not belong to %s", path, a.ID)
	}
	return nil
}

func claimed(path, owner string, all []addon.Addon, on func(string) bool) bool {
	return slices.ContainsFunc(all, func(o addon.Addon) bool {
		return o.ID != owner && slices.Contains(o.Desc.Claims, path) && on(o.ID)
	})
}

const (
	maxFiles = 256
	maxSize  = 1 << 20
)

// textCheck returns the files that contain the one expression but not the
// other. Both are read line by line. unread says what could not be judged: a
// file, or the whole check when no file contains the first expression.
func textCheck(c desc.Check) (bad, unread []string) {
	sel, err1 := regexp.Compile("(?m)" + c.Select)
	req, err2 := regexp.Compile("(?m)" + c.Require)
	files, err3 := filepath.Glob(c.Files)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, []string{"the check " + c.ID + " cannot be used"}
	}
	if len(files) > maxFiles {
		files, unread = files[:maxFiles], append(unread, c.Files+": too many files")
	}
	judged := 0
	for _, f := range files {
		if skip, _ := filepath.Match(c.Skip, filepath.Base(f)); skip {
			continue
		}
		if st, err := os.Stat(f); err != nil || !st.Mode().IsRegular() {
			continue
		}
		b, err := readHead(f)
		if err != nil {
			unread = append(unread, f+" cannot be read")
			continue
		}
		if !sel.Match(b) {
			continue
		}
		judged++
		if !req.Match(b) {
			bad = append(bad, f)
		}
	}
	if judged == 0 && len(unread) == 0 {
		unread = append(unread, c.Files+": nothing to look at")
	}
	return bad, unread
}

func readHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err == nil && len(b) > maxSize {
		err = fmt.Errorf("%s is too large", path)
	}
	return b, err
}
