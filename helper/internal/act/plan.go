// Package act turns a tap on a button into steps and runs them. The steps come
// only from what is known about the add-on, never from the caller.
package act

import (
	"context"
	"errors"
	"os"
	"slices"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/check"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/state"
	"sfdoctor/internal/store"
)

// Intent is the button.
type Intent string

const (
	Repair Intent = "repair"
	Off    Intent = "off"
	On     Intent = "on"
	Back   Intent = "back"
	Again  Intent = "again" // install one that is gone
)

// Step is one thing to do. Kind is "test-install", "install", "run",
// "unit-off", "unit-on", "unit-start", "aside", "return" or "recheck".
type Step struct {
	Kind   string
	Argv   []string
	After  string // what must restart before it shows
	Unit   state.UnitWas
	Copies []state.Copy
	Files  []string // the copies' files, when the plan was made
	Mode   rpmq.Mode
	Path   string
}

var (
	// ErrNoCopy: it takes the package file, and there is no usable one.
	ErrNoCopy = errors.New("no copy of the installed version")
	// ErrNotOffered: this add-on has no such button.
	ErrNotOffered = errors.New("not offered for this add-on")
)

// Plan works out the steps. It changes nothing.
func (e Exec) Plan(ctx context.Context, i Intent, a addon.Addon, res check.Result, st *state.AddonState) ([]Step, error) {
	switch i {
	case Repair:
		return e.planRepair(a, res, st)
	case Off:
		return e.planOff(ctx, a, res)
	case On:
		return e.planOn(a, res, st), nil
	case Back:
		if !store.Complete(a.Members, st.Previous) {
			return nil, ErrNotOffered
		}
		l, err := e.install(a, rpmq.GoBack, st.Previous)
		if err != nil {
			return nil, ErrNotOffered
		}
		return append(l, Step{Kind: "recheck"}), nil
	case Again:
		return e.install(a, rpmq.Fresh, st.Current)
	}
	return nil, ErrNotOffered
}

// install is the trial run and the real one, with all packages of the set.
func (e Exec) install(a addon.Addon, m rpmq.Mode, set []state.Copy) ([]Step, error) {
	if e.S == nil {
		return nil, ErrNoCopy
	}
	files, err := e.S.Paths(a.ID, set)
	if err != nil {
		return nil, ErrNoCopy
	}
	s := Step{Kind: "test-install", Copies: set, Files: files, Mode: m, After: a.Desc.Reinstall.After}
	t := s
	t.Kind = "install"
	return []Step{s, t}, nil
}

// NeedsCopy says whether a repair has to install the package once more.
func NeedsCopy(problems []check.Problem) bool {
	return slices.ContainsFunc(problems, func(p check.Problem) bool { return p.Code == "files" || p.Code == "twice" })
}

func (e Exec) planRepair(a addon.Addon, res check.Result, st *state.AddonState) ([]Step, error) {
	var l []Step
	if NeedsCopy(res.Problems) {
		if !store.Installed(a.Members, st.Current) {
			return nil, ErrNoCopy
		}
		mode := rpmq.Reinstall
		if slices.ContainsFunc(res.Problems, func(p check.Problem) bool { return p.Code == "twice" }) {
			mode = rpmq.Settle
		}
		var err error
		if l, err = e.install(a, mode, st.Current); err != nil {
			return nil, err
		}
	}
	done := map[string]bool{}
	for _, p := range res.Problems {
		if len(p.Repair) > 0 && !done[p.Code] { // one check can name several files
			done[p.Code] = true
			for _, argv := range p.Repair {
				l = append(l, Step{Kind: "run", Argv: argv, After: p.After})
			}
		}
	}
	for _, p := range res.Problems {
		if p.Code == "unit" {
			l = append(l, Step{Kind: "unit-start", Unit: state.UnitWas{Name: p.File, User: p.User}})
		}
	}
	return append(l, Step{Kind: "recheck"}), nil
}

func (e Exec) planOff(ctx context.Context, a addon.Addon, res check.Result) ([]Step, error) {
	if !CanSwitchOff(a, res) {
		return nil, ErrNotOffered
	}
	var l []Step
	for _, u := range working(a, res) {
		if u.Enabled || (u.Stays && u.Running()) {
			l = append(l, Step{Kind: "unit-off", Unit: state.UnitWas{Name: u.Name, User: u.User, Enabled: u.Enabled,
				Active: u.Running() || (u.Enabled && u.Stays)}})
		}
	}
	if off := a.Desc.Off; off != nil {
		for _, argv := range off.Run {
			l = append(l, Step{Kind: "run", Argv: argv, After: off.After})
		}
		for _, p := range off.Aside {
			if err := check.OwnFile(ctx, p, a, e.Q); err != nil {
				return nil, err
			}
			if _, err := os.Lstat(p); err != nil {
				continue // aside already, or not there at all
			}
			l = append(l, Step{Kind: "aside", Path: p, After: off.After})
		}
	}
	return append(l, Step{Kind: "recheck"}), nil
}

// working leaves out the two units that look for a newer version of the
// add-on. Packages in the update registry name them after themselves. That
// version may be just what somebody waits for who has switched the add-on off,
// and every update of the package starts the timer again.
func working(a addon.Addon, res check.Result) []check.Unit {
	return slices.DeleteFunc(slices.Clone(res.Units), func(u check.Unit) bool {
		return u.User && (u.Name == a.ID+"-update.timer" || u.Name == a.ID+"-update.service")
	})
}

// CanSwitchOff says whether an add-on can be switched off from here: when its
// description says how, or when there is none and its units are all there is.
func CanSwitchOff(a addon.Addon, res check.Result) bool {
	units := working(a, res)
	if slices.ContainsFunc(units, func(u check.Unit) bool { return !u.Judged }) {
		return false // how they are now could not be put back later
	}
	if a.Desc.Off != nil {
		return true
	}
	return a.Source == desc.None && a.DescError == "" && len(units) > 0
}

// SwitchedOff lists the units to start again when the state does not say that
// this add-on is switched off, but all its units are: the state was lost, or
// somebody has done it by hand. One unit that is on or that nobody can judge,
// or one described check that is fine, and there is no such list.
func SwitchedOff(a addon.Addon, res check.Result) []state.UnitWas {
	if !CanSwitchOff(a, res) || res.Passed > 0 {
		return nil
	}
	var l []state.UnitWas
	for _, u := range working(a, res) {
		if u.Enabled || u.Running() {
			return nil
		}
		if u.Disabled && u.Stays {
			l = append(l, state.UnitWas{Name: u.Name, User: u.User, Enabled: true, Active: true})
		}
	}
	return l
}

func (e Exec) planOn(a addon.Addon, res check.Result, st *state.AddonState) []Step {
	var l []Step
	if e.S != nil {
		for _, p := range e.S.AsideList(a.ID) {
			l = append(l, Step{Kind: "return", Path: p})
		}
	}
	units := st.UnitsWere
	if !st.Off && !st.OffPartly {
		units = SwitchedOff(a, res)
	}
	for _, u := range units {
		// one that an update took away is not missed
		if slices.ContainsFunc(res.Units, func(x check.Unit) bool { return x.Name == u.Name && x.User == u.User }) {
			l = append(l, Step{Kind: "unit-on", Unit: u})
		}
	}
	if on := a.Desc.On; on != nil {
		for _, argv := range on.Run {
			l = append(l, Step{Kind: "run", Argv: argv, After: on.After})
		}
	}
	return append(l, Step{Kind: "recheck"})
}
