package api

import (
	"encoding/json"
	"slices"
	"strings"

	"sfdoctor/internal/act"
	"sfdoctor/internal/addon"
	"sfdoctor/internal/busy"
	"sfdoctor/internal/check"
	"sfdoctor/internal/state"
	"sfdoctor/internal/store"
)

// JobView is the change that is running.
type JobView struct {
	Addon  string `json:"addon"`
	Action string `json:"action"`
}

// ResultView is how the last change ended.
type ResultView struct {
	Addon  string `json:"addon"`
	Action string `json:"action"`
	OK     bool   `json:"ok"`
	Code   string `json:"code"`
	Size   int64  `json:"size"` // bytes needed, when there is not enough space
}

// Done is one line of "What was done".
type Done struct {
	When   int64  `json:"when"`
	Action string `json:"action"`
	Addon  string `json:"addon"`
	Failed bool   `json:"failed"`
}

// Can says which buttons an add-on has.
type Can struct {
	Repair  bool `json:"repair"`
	Off     bool `json:"off"`
	On      bool `json:"on"`
	Back    bool `json:"back"`
	Fetch   bool `json:"fetch"`
	Again   bool `json:"again"`
	Dismiss bool `json:"dismiss"` // the step that is left
}

// After says what must restart before each button's change shows.
type After struct {
	Repair string `json:"repair"`
	Off    string `json:"off"`
	On     string `json:"on"`
	Back   string `json:"back"`
}

// AddonView is one add-on as the app shows it. State, Reason, Copy and Why are
// codes; the sentences are the app's.
type AddonView struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	State     string   `json:"state"`  // problem, gone, step, unknown, off or fine
	Reason    string   `json:"reason"` // files, update, part, unit, unfit, again, interrupted or gone
	Partly    bool     `json:"partly"` // switching off or on stopped halfway
	Text      string   `json:"text"`   // the description's own sentence
	Files     []string `json:"files"`
	Installed string   `json:"installed"`
	Previous  string   `json:"previous"`
	TestBuild bool     `json:"test_build"`
	Copy      string   `json:"copy"` // saved, none, wrong, absent or space
	Step      string   `json:"step"` // home or sound
	DescError string   `json:"desc_error"`
	Unchecked string   `json:"unchecked"` // what could not be looked at
	OffHint   string   `json:"off_hint"`  // the description's own sentence about Switch off
	OffUnits  bool     `json:"off_units"` // there is nothing but units to switch off
	Can       Can      `json:"can"`
	After     After    `json:"after"`
	Why       []string `json:"why"` // what forbids its changes right now
}

// Status is everything the app shows.
type Status struct {
	OK        bool            `json:"ok"`
	Error     string          `json:"error"`
	Job       *JobView        `json:"job"`
	Checked   int64           `json:"checked"`
	Why       string          `json:"why"` // opened or update
	OS        string          `json:"os"`
	Count     int             `json:"count"`
	Problems  int             `json:"problems"`
	Steps     int             `json:"steps"`
	Unknown   int             `json:"unknown"` // add-ons that could not be checked
	Doctor    string          `json:"doctor"`  // damaged, store:<why> or ""
	Stored    int64           `json:"stored"`
	Options   map[string]bool `json:"options"`
	History   []Done          `json:"history"`
	Result    *ResultView     `json:"result"`
	Restart   []string        `json:"restart"`   // parts that can be restarted from here
	Utilities bool            `json:"utilities"` // Settings has its own button for the home screen
	LookOnly  bool            `json:"look_only"`
	Addons    []AddonView     `json:"addons"`
}

var groups = []string{"problem", "gone", "step", "unknown", "off", "fine"}

// StatusJSON puts the add-ons in order, counts them and writes the text.
func StatusJSON(s Status) string {
	s.OK = true
	s.Addons = slices.Clone(s.Addons)
	slices.SortStableFunc(s.Addons, func(a, b AddonView) int {
		// "gone" is a problem like the others, listed after them
		if n := slices.Index(groups, a.State) - slices.Index(groups, b.State); n != 0 {
			return n
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	s.Count = len(s.Addons)
	for i, a := range s.Addons {
		switch a.State {
		case "problem", "gone":
			s.Problems++
		case "step":
			s.Steps++
		case "unknown":
			s.Unknown++
		}
		s.Addons[i].Files = list(a.Files)
		s.Addons[i].Why = list(a.Why)
	}
	s.Addons, s.History, s.Restart = list(s.Addons), list(s.History), list(s.Restart)
	return text(s)
}

// list makes an empty list out of none, so that the app always gets one.
func list[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func text(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `{"ok":false,"error":"check"}`
	}
	return string(b)
}

// place is what a view needs to know besides the add-on itself.
type place struct {
	store    *store.Store
	now      map[busy.Reason]bool
	print    string // the fingerprint of the system as it is
	lookOnly bool
	stuck    func(*state.AddonState) bool // a step whose end nobody would notice
}

func fit(print string, a addon.Addon) string { return print + "|" + a.Main.VerRel() }

func (p place) saved(a addon.Addon, st *state.AddonState) bool {
	return p.store != nil && store.Installed(a.Members, st.Current) && p.store.Have(a.ID, st.Current)
}

// rules lists the moments at which an action of this add-on is refused. One
// whose description cannot be read might touch the sound: all count.
func rules(i act.Intent, a addon.Addon) []string {
	if a.DescError != "" {
		return []string{string(busy.Recording), string(busy.Playback), string(busy.BluetoothAudio)}
	}
	l := slices.Clone(a.Desc.Reinstall.Busy)
	switch i {
	case act.Off:
		l = nil
		if a.Desc.Off != nil {
			l = a.Desc.Off.Busy
		}
	case act.On, act.Repair:
		if i == act.On {
			l = nil
		}
		if a.Desc.On != nil { // a repair does the same things
			l = append(l, a.Desc.On.Busy...)
		}
	}
	return l
}

func blocked(now map[busy.Reason]bool, rules []string) []string {
	var l []string
	for _, r := range busy.Blocked(now, rules, len(rules) > 0) {
		l = append(l, string(r))
	}
	return l
}

func (p place) view(a addon.Addon, r check.Result, st *state.AddonState) AddonView {
	v := AddonView{ID: a.ID, Name: a.Name, State: "problem", Installed: a.Main.Version, TestBuild: a.Main.TestBuild(),
		Step: st.Step, DescError: a.DescError, Copy: "none"}
	problems := r.Problems
	if len(r.Unknown) > 0 {
		v.Unchecked = r.Unknown[0]
	}
	// the state can be lost: what is switched off shows it
	known := st.Off || st.OffPartly
	aside := !known && p.store != nil && len(p.store.AsideList(a.ID)) > 0
	unitsOff := !known && !aside && act.SwitchedOff(a, r) != nil
	first := func(code string) *check.Problem {
		for i := range problems {
			if problems[i].Code == code || (code == "check" && strings.HasPrefix(problems[i].Code, "check:")) {
				return &problems[i]
			}
		}
		return nil
	}
	part := "part"
	if st.LastFineOn != "" && st.LastFineOn != p.print {
		part = "update"
	}
	switch {
	case st.Interrupted:
		v.Reason, v.Partly = "interrupted", st.OffPartly
	case st.OffPartly || aside:
		v.Reason, v.Partly = "part", true
	case st.Off && backOn(r, st):
		v.Reason = "again"
	case st.Off || unitsOff:
		v.State = "off"
	case len(problems) > 0 && (r.Unfit || st.Unfit == fit(p.print, a)):
		v.Reason = "unfit"
		for _, q := range a.Desc.Checks {
			if c := first("check:" + q.ID); c != nil && v.Text == "" {
				v.Text = q.Unfit
			}
		}
	case first("files") != nil || first("twice") != nil:
		v.Reason = "files"
	case first("check") != nil:
		v.Reason, v.Text = part, first("check").Text
	case first("unit") != nil:
		v.Reason = "unit"
	case len(problems) > 0:
		v.Reason = part
	case st.Step != "":
		v.State = "step"
	case len(r.Unknown) > 0 || a.DescError != "": // then none of its own checks could run
		v.State = "unknown"
	default:
		v.State = "fine"
	}
	if v.Reason == "files" || v.Reason == "unfit" {
		for _, q := range problems {
			if (q.Code == "files" && v.Reason == "files") || (q.Code == "deps" && v.Reason == "unfit") {
				v.Files = append(v.Files, q.File[strings.LastIndex(q.File, "/")+1:])
			}
		}
	}

	saved := p.saved(a, st)
	if saved {
		v.Copy = "saved"
	} else if st.NoCopy == "wrong" || st.NoCopy == "absent" || st.NoCopy == "space" {
		v.Copy = st.NoCopy
	}
	canBack := p.store != nil && store.Complete(a.Members, st.Previous) && p.store.Have(a.ID, st.Previous)
	if canBack {
		for _, c := range st.Previous {
			if c.Name == a.Main.Name {
				if v.Previous = c.Version; c.Version == a.Main.Version {
					v.Previous = c.VerRel()
				}
			}
		}
	}
	if !p.lookOnly {
		mixed := st.OffPartly || aside || v.Reason == "again"
		v.Can = Can{
			Repair:  v.State == "problem" && !mixed && (!act.NeedsCopy(r.Problems) || saved),
			Off:     v.State != "off" && act.CanSwitchOff(a, r),
			On:      known || aside || unitsOff,
			Back:    canBack,
			Fetch:   p.store != nil && !saved && a.Repo != "" && !a.Main.TestBuild() && st.NoCopy != "wrong" && st.NoCopy != "absent",
			Dismiss: st.Step != "" && p.stuck != nil && p.stuck(st),
		}
	}
	v.After.Back = a.Desc.Reinstall.After
	for _, q := range problems {
		if q.After != "" {
			v.After.Repair = q.After
		}
	}
	if act.NeedsCopy(r.Problems) && v.After.Repair == "" {
		v.After.Repair = a.Desc.Reinstall.After
	}
	v.OffUnits = true
	if off := a.Desc.Off; off != nil {
		v.After.Off, v.OffHint, v.OffUnits = off.After, off.Hint, len(off.Run)+len(off.Aside) == 0
	}
	if a.Desc.On != nil {
		v.After.On = a.Desc.On.After
	}
	for _, i := range []act.Intent{act.Off, act.On, act.Repair, act.Back} {
		for _, w := range blocked(p.now, rules(i, a)) {
			if !slices.Contains(v.Why, w) {
				v.Why = append(v.Why, w)
			}
		}
	}
	return v
}

// backOn says whether an add-on that was switched off works again: an update
// runs its install scripts, and those do not know that it should be off.
func backOn(r check.Result, st *state.AddonState) bool {
	if r.Passed > 0 && !slices.ContainsFunc(r.Problems, func(p check.Problem) bool { return strings.HasPrefix(p.Code, "check:") }) {
		return true
	}
	return slices.ContainsFunc(st.UnitsWere, func(w state.UnitWas) bool {
		return slices.ContainsFunc(r.Units, func(u check.Unit) bool {
			return u.Name == w.Name && u.User == w.User && u.Stays && ((w.Enabled && u.Enabled) || u.Running())
		})
	})
}

func (p place) goneView(id string, st *state.AddonState) AddonView {
	v := AddonView{ID: id, Name: st.Name, State: "gone", Reason: "gone", Copy: "none", Why: blocked(p.now, nil)}
	if v.Name == "" {
		v.Name = id
	}
	if p.store != nil && len(st.Packages) > 0 && p.store.Have(id, st.Current) &&
		!slices.ContainsFunc(st.Packages, func(n string) bool {
			return !slices.ContainsFunc(st.Current, func(c state.Copy) bool { return c.Name == n })
		}) {
		v.Copy, v.Can.Again = "saved", !p.lookOnly
	}
	return v
}
