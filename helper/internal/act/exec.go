package act

import (
	"context"
	"slices"
	"strings"
	"time"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/check"
	"sfdoctor/internal/run"
	"sfdoctor/internal/state"
	"sfdoctor/internal/store"
)

// Exec runs steps on this phone.
type Exec struct {
	check.Env
	S    *store.Store // nil: no saved packages
	Dir  string       // where the job file goes
	All  []addon.Addon
	Fit  string                   // this system and version, for "does not fit"
	Mark func(part string) string // how the home screen or the sound service is now
	Save func() error             // writes the state file
}

// Outcome is how it ended. Code is "" when fine, else "rpm", "unfit", "slow",
// "unit" (a service does not start), "unchecked" (done, but nobody knows whether
// it works), "partly", "nocopy", "installing" (something else is), "disk" (nothing was
// changed) or "stopped" (the helper has to end; the job file stays and tells
// the next one).
type Outcome struct {
	OK    bool
	Code  string
	After string
}

const unitLimit = 2 * time.Minute

// Do runs the steps in order and stops at the first that fails. Before each
// one it notes in the job file where it is.
func (e Exec) Do(ctx context.Context, i Intent, a addon.Addon, steps []Step, st *state.AddonState) Outcome {
	before := *st
	if i == Off || i == On {
		// from here on a power loss finds "partly", with the units as they were
		st.OffPartly = true
		if i == Off {
			st.UnitsWere = merge(st.UnitsWere, steps)
		} else if st.UnitsWere == nil { // the state did not know it
			for _, s := range steps {
				if s.Kind == "unit-on" {
					st.UnitsWere = append(st.UnitsWere, s.Unit)
				}
			}
		}
	}
	job := state.Job{Addon: a.ID, Action: string(i), Started: time.Now().Unix(), Units: st.UnitsWere}
	for _, s := range steps {
		job.Steps = append(job.Steps, s.Kind)
	}
	if err := state.WriteJob(e.Dir, job); err != nil {
		*st = before
		return Outcome{Code: "disk"}
	}
	if err := e.Save(); err != nil {
		*st = before
		_ = state.ClearJob(e.Dir)
		return Outcome{Code: "disk"}
	}
	out := Outcome{}
	for n, s := range steps {
		if n > 0 {
			job.Step = n
			if err := state.WriteJob(e.Dir, job); err != nil {
				out.Code = "disk"
			}
		}
		if ctx.Err() != nil {
			return Outcome{Code: "stopped"}
		}
		if out.Code == "" {
			out.Code = e.step(context.WithoutCancel(ctx), i, a, s) // a step always ends by itself
		}
		if out.Code != "" {
			break
		}
		if s.After != "" {
			out.After = s.After
		}
	}
	st.Interrupted = false
	if out.Code != "" {
		e.failed(i, steps, job.Step, st, &out)
	} else {
		out.OK = true
		e.worked(i, st)
	}
	if out.After != "" {
		st.Step, st.StepMark = out.After, e.Mark(out.After)
	}
	_ = e.Save() // what is on the disk says "partly" then, which is safe
	_ = state.ClearJob(e.Dir)
	return out
}

func (e Exec) worked(i Intent, st *state.AddonState) {
	switch i {
	case Repair:
		st.Unfit = ""
	case Off:
		st.Off, st.OffPartly = true, false
	case On:
		st.Off, st.OffPartly, st.UnitsWere = false, false, nil
	case Back:
		st.Current, st.Previous = st.Previous, st.Current
		st.Unfit = ""
	}
}

// failed notes what a change left that ended with step at.
func (e Exec) failed(i Intent, steps []Step, at int, st *state.AddonState, out *Outcome) {
	if out.Code != "unchecked" {
		out.After = ""
	}
	switch i {
	case Off, On:
		if i == On && steps[at].Kind == "recheck" { // all was put back, but it does not work
			if st.Off, st.OffPartly, st.UnitsWere = false, false, nil; out.Code == "unfit" {
				st.Unfit = e.Fit
			}
			return
		}
		out.Code = "partly"
	case Repair:
		ran := slices.ContainsFunc(steps, func(s Step) bool { return s.Kind == "run" })
		if out.Code == "rpm" || (out.Code == "unfit" && ran) {
			st.Unfit = e.Fit
		}
	}
}

// merge keeps what was known about the units and adds what is new: the second
// time, after an update, some are off already because of the first time.
func merge(were []state.UnitWas, steps []Step) []state.UnitWas {
	l := slices.Clone(were)
	for _, s := range steps {
		if s.Kind != "unit-off" {
			continue
		}
		n := slices.IndexFunc(l, func(u state.UnitWas) bool { return u.Name == s.Unit.Name && u.User == s.Unit.User })
		if n < 0 {
			l = append(l, s.Unit)
			continue
		}
		l[n].Enabled = l[n].Enabled || s.Unit.Enabled
		l[n].Active = l[n].Active || s.Unit.Active
	}
	return l
}

func (e Exec) step(ctx context.Context, i Intent, a addon.Addon, s Step) string {
	switch s.Kind {
	case "test-install", "install":
		files, err := e.S.Paths(a.ID, s.Copies) // read once more, right before rpm gets them
		if err != nil {
			return "nocopy"
		}
		r, err := e.Q.Install(ctx, files, s.Mode, s.Kind == "test-install")
		if err == nil && r.Exit != 0 && strings.Contains(r.Out, "create transaction lock") {
			return "installing" // rpm does not wait for another one, and this one never began
		}
		return code(r, err, "rpm")
	case "run":
		if err := check.CommandOK(ctx, s.Argv, a, e.Env); err != nil {
			return "unfit"
		}
		r, err := e.R.Run(ctx, run.Cmd{Argv: s.Argv})
		return code(r, err, "unfit")
	case "unit-off":
		return e.systemctl(ctx, s.Unit, map[string]bool{"disable": s.Unit.Enabled, "stop": true}, "disable", "stop")
	case "unit-on":
		return e.systemctl(ctx, s.Unit, map[string]bool{"enable": s.Unit.Enabled, "start": s.Unit.Active}, "enable", "start")
	case "unit-start":
		return e.systemctl(ctx, s.Unit, map[string]bool{"reset-failed": true, "start": true}, "reset-failed", "start")
	case "aside":
		if e.S == nil || check.OwnFile(ctx, s.Path, a, e.Q) != nil || e.S.Aside(a.ID, s.Path) != nil {
			return "partly"
		}
	case "return":
		if e.S.Return(a.ID, s.Path) != nil {
			return "partly"
		}
	case "recheck":
		return e.recheck(ctx, i, a)
	}
	return ""
}

func code(r run.Result, err error, failed string) string {
	switch {
	case err != nil:
		return failed
	case r.TimedOut:
		return "slow"
	case r.Exit != 0:
		return failed
	}
	return ""
}

// systemctl runs these verbs on a unit, in this order. Units of the session
// are enabled for every user, as the packages do it, and started by the user.
func (e Exec) systemctl(ctx context.Context, u state.UnitWas, wanted map[string]bool, verbs ...string) string {
	for _, v := range verbs {
		if !wanted[v] {
			continue
		}
		c := run.Cmd{Argv: []string{"systemctl", v, u.Name}, Timeout: unitLimit}
		if u.User && strings.HasSuffix(v, "able") {
			c.Argv = []string{"systemctl", "--global", v, u.Name}
		} else if u.User {
			if e.Session == nil {
				continue // it comes up with the next session
			}
			c.Argv, c.As = []string{"systemctl", "--user", v, u.Name}, e.Session
		}
		r, err := e.R.Run(ctx, c)
		if v == "reset-failed" {
			continue // one that has not failed may say no
		}
		if s := code(r, err, "unit"); s != "" {
			return s
		}
	}
	return ""
}

// recheck looks whether the change has worked.
func (e Exec) recheck(ctx context.Context, i Intent, a addon.Addon) string {
	if a.Twice { // as it was when the change began
		var names []string
		for _, p := range a.Members {
			names = append(names, p.Name)
		}
		now, err := e.Q.Installed(ctx, names...)
		if err != nil {
			return "unchecked"
		}
		a.Twice = slices.ContainsFunc(names, func(n string) bool { return len(now[n]) > 1 })
	}
	r := check.Evaluate(ctx, a, e.All, e.Env)
	if i == Back {
		return "" // the older version may have other faults; the next look tells them
	}
	if r.Failed {
		return "unchecked"
	}
	if i == Off {
		// an undo that leaves things as they are says nothing about it
		if r.Passed > 0 || slices.ContainsFunc(working(a, r), func(u check.Unit) bool { return u.Stays && u.Running() }) {
			return "partly"
		}
		return ""
	}
	switch {
	case slices.ContainsFunc(r.Problems, func(p check.Problem) bool { return p.Code != "unit" }):
		return "unfit"
	case len(r.Problems) > 0:
		return "unit"
	case len(r.Unknown) > 0:
		return "unchecked"
	}
	return ""
}

// Recover looks for a job that did not finish, after a power loss for example,
// and names its add-on. An interrupted Switch off or on is shown as partly
// done, and either button completes one direction. Only the files that are set
// aside are brought together: all stay aside when that part was over, else all
// go back.
func (e Exec) Recover(st *state.State) string {
	j, ok := state.ReadJob(e.Dir)
	if !ok {
		return ""
	}
	if e.S != nil {
		e.S.CleanTemp()
	}
	if addon.ValidID(j.Addon) {
		a := st.Of(j.Addon)
		a.Known, a.Interrupted = true, true
		if j.Action == string(Off) || j.Action == string(On) {
			a.OffPartly = true
			if a.UnitsWere == nil {
				a.UnitsWere = j.Units
			}
			over := j.Action == string(Off) && j.Step < len(j.Steps) && !slices.Contains(j.Steps[j.Step:], "aside")
			if e.S != nil && !over {
				for _, p := range e.S.AsideList(j.Addon) {
					_ = e.S.Return(j.Addon, p) // what cannot go back now does with Switch on
				}
			}
		}
	}
	if e.Save() == nil {
		_ = state.ClearJob(e.Dir)
	}
	return j.Addon
}
