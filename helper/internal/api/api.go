// Package api is the doctor itself: it looks at the add-ons, decides which
// buttons they have, runs one change at a time, and answers the app on the
// system bus. What a caller can pass is the name of an add-on that was found,
// one of two parts and one of two options, and nothing else.
package api

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/act"
	"sfdoctor/internal/addon"
	"sfdoctor/internal/busy"
	"sfdoctor/internal/check"
	"sfdoctor/internal/desc"
	"sfdoctor/internal/fetch"
	"sfdoctor/internal/platform"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
	"sfdoctor/internal/state"
	"sfdoctor/internal/store"
)

// Fetcher gets package files from where they were released.
type Fetcher interface {
	Find(ctx context.Context, repo, version, file string) (fetch.Asset, error)
	Download(ctx context.Context, a fetch.Asset, dst *os.File) error
}

// Deps is the phone.
type Deps struct {
	R          run.Runner
	System     platform.Bus                        // nil in Serve: the bus it serves on
	UIDOf      func(sender string) (uint32, error) // the same
	Session    func() *run.User                    // who is at the phone now
	SessionBus func(*run.User) (platform.Bus, func(), error)
	Cgroup     func(pid uint32) (string, error)
	Holders    func(socket string) ([]uint32, error)
	Fetch      Fetcher
	Withdraw   func(*run.User) // takes the notification away, nil: there is none
	Platform   platform.Platform
	Dirs       addon.Dirs
	StateDir   string
	StoreRoot  string
	LookOnly   string // while this file exists nothing is changed
	UID        uint32 // who the store has to belong to
	Now        func() time.Time
	BootID     string
}

const (
	spare      = 100 << 20 // a download leaves this much free
	retryAfter = time.Hour
	stepLimit  = 2 * time.Minute
)

// look is what the last look found.
type look struct {
	addons  []addon.Addon
	results map[string]check.Result
	all     []rpmq.Pkg
	session *run.User
	os      string
	print   string
	units   map[string]string // part -> service
	marks   map[string]string
	doctor  string
	stored  int64
	gone    []string
}

// Doctor holds everything between two calls.
type Doctor struct {
	d     Deps
	q     rpmq.Q
	ctx   context.Context // ends when the helper has to
	emit  func()
	free  func(path string) (int64, error)
	mu    sync.Mutex
	idle  *sync.Cond
	st    state.State
	ready bool
	store *store.Store
	bare  bool // the store was opened only to look: folders may be missing
	seen  *look
	views []AddonView // as they were when the job started
	job   *JobView
	last  *ResultView
	auto  context.CancelFunc // ends the fetching that nobody asked for
}

// New returns a Doctor that has not looked at anything yet.
func New(d Deps) *Doctor {
	o := &Doctor{d: d, q: rpmq.Q{R: d.R}, ctx: context.Background(), emit: func() {}}
	o.idle = sync.NewCond(&o.mu)
	return o
}

// Wait returns when nothing runs any more.
func (o *Doctor) Wait() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for o.job != nil || o.auto != nil {
		o.idle.Wait()
	}
}

func (o *Doctor) working() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.job != nil || o.auto != nil
}

// callerAllowed: root, and whoever is at the phone.
func callerAllowed(uid uint32, session *run.User) bool {
	return uid == 0 || (session != nil && uid == session.UID)
}

type refusal struct {
	OK    bool     `json:"ok"`
	Error string   `json:"error"`
	Job   *JobView `json:"job"`
}

func (o *Doctor) no(why string) string { return text(refusal{Error: why, Job: o.job}) }
func (o *Doctor) started() string      { return text(refusal{OK: true, Job: o.job}) }
func (o *Doctor) lookOnly() bool {
	_, err := os.Lstat(o.d.LookOnly)
	return !errors.Is(err, os.ErrNotExist)
}
func (o *Doctor) exists(p string) bool { _, err := os.Lstat(p); return err == nil }
func (o *Doctor) save() error          { return o.st.Save(o.d.StateDir) }
func (o *Doctor) now() int64           { return o.d.Now().Unix() }
func (o *Doctor) busyNow(u *run.User) map[busy.Reason]bool {
	return busy.Probe{R: o.d.R, Session: u, System: o.d.System, P: o.d.Platform, Exists: o.exists}.Now(o.ctx)
}

// Ask answers one call. uid is the caller's, as the bus says.
func (o *Doctor) Ask(uid uint32, sender, method string, args ...interface{}) string {
	if !callerAllowed(uid, o.d.Session()) {
		return text(refusal{Error: "denied"})
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	change := method != "Status" && method != "Check"
	if change && o.lookOnly() {
		return o.no("look-only")
	}
	if change && o.ctx.Err() != nil {
		return o.no("busy") // it is about to end
	}
	o.begin()
	name, on := "", false
	if len(args) > 0 {
		name, _ = args[0].(string)
	}
	if len(args) > 1 {
		on, _ = args[1].(bool)
	}
	switch method {
	case "Status":
		if o.seen == nil && o.job == nil {
			if err := o.look(false); err != nil {
				return o.no("check")
			}
		}
		return o.status()
	case "Check":
		if o.job != nil {
			return o.no("busy")
		}
		if err := o.look(true); err != nil {
			return o.no("check")
		}
		o.fetchMissing(sender)
		return o.status()
	case "SetOption":
		if name != "check_after_updates" && name != "fetch_copies" {
			return o.no("unknown")
		}
		if o.job != nil {
			return o.no("busy")
		}
		before := o.st.Options
		if name == "fetch_copies" {
			if o.st.Options.FetchCopies = on; !on {
				o.stopFetching()
			}
		} else {
			o.st.Options.CheckAfterUpdates = on
		}
		if o.save() != nil {
			o.st.Options = before
			return o.no("disk")
		}
		go o.emit()
		return o.started()
	case "Restart":
		return o.restart(name)
	}
	return o.change(method, name)
}

// begin reads what is remembered and picks up a job that did not finish.
func (o *Doctor) begin() {
	if o.ready {
		return
	}
	o.ready = true
	o.st = state.Load(o.d.StateDir)
	_, _ = o.openStore()
	files := o.store
	if o.lookOnly() {
		files = nil // nothing is moved then
	}
	act.Exec{S: files, Dir: o.d.StateDir, Save: o.save}.Recover(&o.st)
}

func (o *Doctor) openStore() (string, error) {
	look := o.lookOnly()
	if o.store == nil || (o.bare && !look) {
		s, err := store.Open(o.d.StoreRoot, !look, o.d.UID)
		if err != nil {
			if look {
				return "", err // there is none yet, and none is made
			}
			return "store:" + err.Error(), err
		}
		o.store, o.bare = s, look
	}
	return "", nil
}

func (o *Doctor) env(u *run.User) check.Env {
	return check.Env{R: o.d.R, Q: o.q, Session: u, Trust: o.d.Dirs.Desc.Trust, SwitchedOn: func(id string) bool {
		a := o.st.Addons[id]
		return a == nil || (!a.Off && !a.OffPartly)
	}}
}

// look looks at everything. full is a real check: it is remembered, and the
// saved copies are brought in line with what is installed.
func (o *Doctor) look(full bool) error {
	l := &look{results: map[string]check.Result{}, units: map[string]string{}, marks: map[string]string{}}
	l.session = o.d.Session()
	if err := o.discover(l); err != nil {
		return err
	}
	for _, a := range l.addons {
		r := check.Evaluate(o.ctx, a, l.addons, o.env(l.session))
		if r.Failed {
			return errors.New("the package database gives no answer")
		}
		l.results[a.ID] = r
	}
	own, err := o.q.Verify(o.ctx, o.d.Dirs.SelfPackage)
	if err != nil {
		return err
	}
	l.doctor, _ = o.openStore()
	if len(own.Files) > 0 {
		l.doctor = "damaged"
	}
	o.findParts(l)
	for _, st := range o.st.Addons {
		if st.Step != "" && restarted(st.StepMark, o.mark(l, st.Step), o.d.BootID) {
			st.Step, st.StepMark = "", ""
		}
	}
	if full {
		o.remember(l)
	}
	if o.store != nil {
		if o.lookOnly() {
			l.stored = 0
		} else {
			l.stored = o.store.Trim(o.st.Addons)
		}
	}
	installed := map[string]bool{}
	for _, p := range l.all {
		installed[p.Name] = true
	}
	for id, st := range o.st.Addons {
		if st.Known && !installed[id] {
			l.gone = append(l.gone, id)
		}
	}
	slices.Sort(l.gone)
	o.seen = l
	if full {
		if o.d.Withdraw != nil && l.session != nil && !slices.ContainsFunc(o.view(nil), func(v AddonView) bool {
			return v.State == "problem" || v.State == "gone"
		}) {
			go o.d.Withdraw(l.session)
		}
		return o.save()
	}
	return nil
}

func (o *Doctor) discover(l *look) (err error) {
	if l.all, err = o.q.All(o.ctx); err != nil {
		return err
	}
	if l.addons, err = addon.Discover(o.ctx, o.q, o.d.Dirs, l.all); err != nil {
		return err
	}
	b, _ := os.ReadFile(o.d.Platform.OSRelease)
	l.os = platform.OSVersion(string(b))
	l.print = platform.Fingerprint(l.os, addon.Watched(l.addons, l.all))
	return nil
}

// remember notes the check, follows changed versions and takes in files the
// phone's owner has put there.
func (o *Doctor) remember(l *look) {
	o.st.Checked, o.st.Why = o.now(), "opened"
	if o.st.Fingerprint != "" && o.st.Fingerprint != l.print {
		o.st.Why = "update"
	}
	useStore := o.store != nil && !o.lookOnly()
	want := map[string]rpmq.Pkg{}
	for _, a := range l.addons {
		st := o.st.Of(a.ID)
		st.Known, st.Name, st.Packages = true, a.Name, nil
		for _, p := range a.Members {
			st.Packages = append(st.Packages, p.Name)
			want[a.ID+"/"+p.Name] = p
		}
		if useStore {
			o.store.Rotate(a.ID, st, a.Members)
		}
		r := l.results[a.ID]
		if len(r.Problems) == 0 && len(r.Unknown) == 0 && !st.Off && !st.OffPartly && !st.Interrupted {
			st.LastFine, st.LastFineOn, st.Unfit = a.Main.VerRel(), l.print, ""
		}
	}
	if useStore {
		for key, c := range o.store.ScanIncoming(want) {
			for _, a := range l.addons {
				if key == a.ID+"/"+c.Name {
					o.keep(a.ID, c)
				}
			}
		}
	}
	o.st.Fingerprint = l.print
	_ = state.WriteFingerprint(o.d.StateDir, l.print) // without it the next start checks once more
}

// keep puts a copy in the place of an older one of the same package.
func (o *Doctor) keep(id string, c state.Copy) {
	st := o.st.Of(id)
	st.Current = append(slices.DeleteFunc(slices.Clone(st.Current), func(x state.Copy) bool { return x.Name == c.Name }), c)
	st.NoCopy = ""
}

// findParts finds the services of the home screen and the sound. What is not
// found has no restart button.
func (o *Doctor) findParts(l *look) {
	if l.session == nil {
		return
	}
	if b, done, err := o.d.SessionBus(l.session); err == nil {
		if u, err := o.d.Platform.HomeUnit(b, o.d.Cgroup); err == nil {
			l.units["home"] = u
		}
		done()
	}
	if u, err := o.d.Platform.SoundUnit(l.session, o.d.Holders, o.d.Cgroup); err == nil {
		l.units["sound"] = u
	}
	for part, u := range l.units {
		if m, err := platform.StartMark(o.ctx, o.d.R, l.session, u); err == nil {
			l.marks[part] = m
		}
	}
}

func (o *Doctor) mark(l *look, part string) string { return o.d.BootID + "/" + l.marks[part] }

// restarted compares two marks. When one of them does not say when the service
// started, only a new start of the phone counts.
func restarted(was, is, boot string) bool {
	w, ok := cut(was, boot)
	if !ok {
		return true
	}
	i, _ := cut(is, boot)
	return w != "" && i != "" && w != i
}

// stuck says whether nobody would notice that a step is done, or whether it
// cannot be done from here: then it can be dismissed.
func (o *Doctor) stuck(st *state.AddonState) bool {
	was, _ := cut(st.StepMark, o.d.BootID)
	return o.seen.units[st.Step] == "" || o.seen.marks[st.Step] == "" || was == ""
}

func cut(mark, boot string) (string, bool) {
	if len(mark) > len(boot) && mark[:len(boot)] == boot && mark[len(boot)] == '/' {
		return mark[len(boot)+1:], true
	}
	return "", false
}

func (o *Doctor) place(now map[busy.Reason]bool) place {
	return place{store: o.store, now: now, print: o.seen.print, lookOnly: o.lookOnly(), stuck: o.stuck}
}

func (o *Doctor) view(now map[busy.Reason]bool) []AddonView {
	p := o.place(now)
	var l []AddonView
	for _, a := range o.seen.addons {
		st := o.st.Addons[a.ID]
		if st == nil {
			st = &state.AddonState{}
		}
		l = append(l, p.view(a, o.seen.results[a.ID], st))
	}
	for _, id := range o.seen.gone {
		if st := o.st.Addons[id]; st != nil {
			l = append(l, p.goneView(id, st))
		}
	}
	return l
}

func (o *Doctor) status() string {
	s := Status{Job: o.job, Checked: o.st.Checked, Why: o.st.Why, Result: o.last, LookOnly: o.lookOnly(),
		Options: map[string]bool{"check_after_updates": o.st.Options.CheckAfterUpdates, "fetch_copies": o.st.Options.FetchCopies}}
	for _, e := range o.st.History {
		s.History = append(s.History, Done{When: e.When, Action: e.Action, Addon: e.Addon, Failed: e.Failed})
	}
	if u := o.d.Platform.UtilitiesEntry; u != "" {
		s.Utilities = o.exists(u)
	}
	if o.seen != nil {
		s.OS, s.Doctor, s.Stored = o.seen.os, o.seen.doctor, o.seen.stored
		for _, part := range []string{"home", "sound"} {
			if o.seen.units[part] != "" {
				s.Restart = append(s.Restart, part)
			}
		}
		// the job writes to what the views are made of
		if s.Addons = o.views; o.job == nil {
			s.Addons = o.view(o.busyNow(o.seen.session))
		}
	}
	return StatusJSON(s)
}

var intents = map[string]act.Intent{"Repair": act.Repair, "SwitchOff": act.Off, "SwitchOn": act.On, "GoBack": act.Back,
	"InstallAgain": act.Again}

func find(l []AddonView, id string) *AddonView {
	for i := range l {
		if l[i].ID == id {
			return &l[i]
		}
	}
	return nil
}

// change starts one of the changes of an add-on.
func (o *Doctor) change(method, id string) string {
	intent, ok := intents[method]
	if (!ok && method != "FetchCopy" && method != "Forget" && method != "Dismiss") || !addon.ValidID(id) {
		return o.no("unknown")
	}
	if o.job != nil {
		return o.no("busy")
	}
	o.stopFetching()
	// the buttons may be minutes old: look again at what they stand for
	if err := o.look(false); err != nil {
		return o.no("check")
	}
	now := o.busyNow(o.seen.session)
	v := find(o.view(now), id)
	if v == nil {
		return o.no("unknown")
	}
	n := slices.IndexFunc(o.seen.addons, func(a addon.Addon) bool { return a.ID == id })
	a := addon.Addon{ID: id, Name: v.Name}
	if n >= 0 {
		a = o.seen.addons[n]
	}
	switch method {
	case "Forget":
		if v.State != "gone" {
			return o.no("notoffered")
		}
		if o.store != nil {
			_ = o.store.Forget(id)
		}
		delete(o.st.Addons, id)
		o.st.Log(state.Entry{When: o.now(), Action: "forget", Addon: v.Name})
		o.seen.gone = slices.DeleteFunc(o.seen.gone, func(s string) bool { return s == id })
		if o.save() != nil {
			return o.no("disk")
		}
		go o.emit()
		return o.started()
	case "Dismiss": // changes nothing on the phone
		if !v.Can.Dismiss {
			return o.no("notoffered")
		}
		st := o.st.Of(id)
		st.Step, st.StepMark = "", ""
		o.st.Log(state.Entry{When: o.now(), Action: "dismiss", Addon: v.Name})
		if o.save() != nil {
			return o.no("disk")
		}
		go o.emit()
		return o.started()
	case "FetchCopy":
		if !v.Can.Fetch {
			return o.no("notoffered")
		}
		o.start(id, "fetch", "", func(ctx context.Context) ResultView {
			code, size := o.fetch(ctx, a, false)
			return ResultView{OK: code == "", Code: code, Size: size}
		})
		return o.started()
	}

	if n < 0 { // what it does to the sound is only known to descriptions that outlive it
		var err error
		a.Desc, a.Source, err = desc.Load(o.d.Dirs.Desc, id, func(p string) (string, error) { return o.q.Owner(o.ctx, p) })
		if err != nil {
			a.DescError = err.Error()
		}
	}
	if why := blocked(now, rules(intent, a)); len(why) > 0 {
		return o.no(why[0])
	}
	r := o.seen.results[id]
	can := map[act.Intent]bool{act.Repair: v.Can.Repair, act.Off: v.Can.Off, act.On: v.Can.On, act.Back: v.Can.Back, act.Again: v.Can.Again}
	if intent == act.Repair && v.State == "problem" && !can[act.Repair] && act.NeedsCopy(r.Problems) {
		return o.no("nocopy")
	}
	if !can[intent] {
		return o.no("notoffered")
	}
	l, st := o.seen, o.st.Of(id)
	e := act.Exec{Env: o.env(l.session), S: o.store, Dir: o.d.StateDir, All: l.addons, Fit: fit(l.print, a),
		Mark: func(part string) string { return o.mark(l, part) }, Save: o.save}
	steps, err := e.Plan(o.ctx, intent, a, r, st)
	if errors.Is(err, act.ErrNoCopy) {
		return o.no("nocopy")
	} else if err != nil {
		return o.no("notoffered")
	}
	o.start(id, string(intent), a.Name, func(ctx context.Context) ResultView {
		out := e.Do(ctx, intent, a, steps, st)
		return ResultView{OK: out.OK, Code: out.Code}
	})
	return o.started()
}

// start runs a change beside the calls. name is how "What was done" calls it,
// "" when it is not listed there.
func (o *Doctor) start(id, action, name string, do func(context.Context) ResultView) {
	o.views = o.view(o.busyNow(o.seen.session))
	o.job, o.last = &JobView{Addon: id, Action: action}, nil
	go func() {
		o.emit()
		r := do(o.ctx)
		r.Addon, r.Action = id, action
		o.mu.Lock()
		if r.Code != "stopped" {
			if name != "" && r.Code != "disk" {
				o.st.Log(state.Entry{When: o.now(), Action: action, Addon: name, Failed: !r.OK && r.Code != "unchecked"})
			}
			_ = o.look(true) // also saves; when it fails the old view stays
			_ = o.save()
		}
		o.last, o.job, o.views = &r, nil, nil
		o.idle.Broadcast()
		o.mu.Unlock()
		o.emit()
	}()
}

// restart restarts the home screen or the sound service, only ever because of
// a tap on the button that says so.
func (o *Doctor) restart(part string) string {
	if part != "home" && part != "sound" {
		return o.no("unknown")
	}
	if o.job != nil {
		return o.no("busy")
	}
	o.stopFetching()
	if err := o.look(false); err != nil {
		return o.no("check")
	}
	l := o.seen
	var moments []string
	if part == "sound" {
		moments = []string{string(busy.Playback), string(busy.Recording)}
	}
	if why := blocked(o.busyNow(l.session), moments); len(why) > 0 {
		return o.no(why[0])
	}
	if l.units[part] == "" {
		return o.no("notoffered")
	}
	units := []string{l.units[part]}
	if part == "sound" {
		units = append(units, o.followers(l)...)
	}
	o.start(part, "restart", part, func(ctx context.Context) ResultView {
		code := ""
		for n, u := range units {
			r, err := o.d.R.Run(context.WithoutCancel(ctx), run.Cmd{Argv: []string{"systemctl", "--user", "restart", u},
				As: l.session, Timeout: stepLimit})
			if err != nil || r.Exit != 0 || r.TimedOut {
				if code = "restart"; n == 0 {
					break // the others follow only a restart that happened
				}
			} else if n == 0 { // no need to look for signs of it
				for _, st := range o.st.Addons {
					if st.Step == part {
						st.Step, st.StepMark = "", ""
					}
				}
			}
		}
		return ResultView{OK: code == "", Code: code}
	})
	return o.started()
}

// followers are the services that have to be started again after the sound
// service: those of add-ons that say so, then the system's own.
func (o *Doctor) followers(l *look) []string {
	var units []string
	for _, a := range l.addons {
		if st := o.st.Addons[a.ID]; a.Desc.Follows != "sound" || (st != nil && (st.Off || st.OffPartly)) {
			continue
		}
		for _, u := range l.results[a.ID].Units {
			if u.User && u.Enabled && u.Stays && u.Name != l.units["sound"] && len(u.Name) > 8 && u.Name[len(u.Name)-8:] == ".service" {
				units = append(units, u.Name)
			}
		}
	}
	for _, u := range o.d.Platform.SoundFollowers {
		r, err := o.d.R.Run(o.ctx, run.Cmd{Argv: []string{"systemctl", "--user", "is-active", u}, As: l.session, Timeout: 10 * time.Second})
		if err == nil && r.Exit == 0 && !slices.Contains(units, u) {
			units = append(units, u)
		}
	}
	return units
}

// fetch gets the missing copies of one add-on. It returns "" or why not:
// "offline", "wrong", "absent" or "space" with the bytes it takes.
func (o *Doctor) fetch(ctx context.Context, a addon.Addon, auto bool) (string, int64) {
	// while it runs as a job nothing else touches the state; else the lock does
	with := func(f func()) bool {
		if auto {
			o.mu.Lock()
			defer o.mu.Unlock()
			if ctx.Err() != nil {
				return false
			}
		}
		f()
		return true
	}
	var have []state.Copy
	var s *store.Store
	if !with(func() {
		st := o.st.Of(a.ID)
		st.LastFetchTry = o.now()
		have, s = slices.Clone(st.Current), o.store
	}) {
		return "offline", 0
	}
	fail := func(code string, size int64) (string, int64) {
		with(func() {
			if code != "offline" {
				o.st.Of(a.ID).NoCopy = code
			}
			_ = o.save()
		})
		return code, size
	}
	for _, p := range a.Members {
		if slices.ContainsFunc(have, func(c state.Copy) bool {
			return store.Installed([]rpmq.Pkg{p}, []state.Copy{c}) && s.Have(a.ID, []state.Copy{c})
		}) {
			continue
		}
		as, err := o.d.Fetch.Find(ctx, a.Repo, a.Main.Version, p.FileName())
		if err != nil {
			return fail(reason(err), 0)
		}
		free := s.Free
		if o.free != nil {
			free = o.free
		}
		if n, err := free(s.Root); err != nil || n < as.Size+spare {
			return fail("space", as.Size)
		}
		tmp, err := s.Temp()
		if err != nil {
			return fail("space", as.Size)
		}
		err = o.d.Fetch.Download(ctx, as, tmp)
		if e := tmp.Close(); err == nil {
			err = e
		}
		if err != nil {
			_ = os.Remove(tmp.Name())
			return fail(reason(err), 0)
		}
		c, err := s.Adopt(tmp.Name(), a.ID, p)
		if err != nil {
			return fail("wrong", 0)
		}
		if !with(func() { o.keep(a.ID, c); _ = o.save() }) {
			return "offline", 0
		}
	}
	return "", 0
}

func reason(err error) string {
	if errors.Is(err, fetch.ErrNotThere) {
		return "absent" // nothing with this name can be seen there
	}
	for _, e := range []error{fetch.ErrNoDigest, fetch.ErrDigest, fetch.ErrTooBig} {
		if errors.Is(err, e) {
			return "wrong"
		}
	}
	return "offline"
}

func (o *Doctor) stopFetching() {
	if o.auto != nil {
		o.auto()
	}
}

// fetchMissing gets copies of what is installed while the app is open: only on
// Wi-Fi, once an hour for each add-on, and not right after a system update.
func (o *Doctor) fetchMissing(sender string) {
	if o.auto != nil || !o.st.Options.FetchCopies || o.store == nil || o.lookOnly() || o.st.Why == "update" {
		return
	}
	p := o.place(nil)
	var l []addon.Addon
	for _, a := range o.seen.addons {
		st := o.st.Of(a.ID)
		if p.view(a, o.seen.results[a.ID], st).Can.Fetch && o.d.Now().Sub(time.Unix(st.LastFetchTry, 0)) > retryAfter {
			l = append(l, a)
		}
	}
	if len(l) == 0 || !o.onWifi() {
		return
	}
	ctx, cancel := context.WithCancel(o.ctx)
	o.auto = cancel
	go func() {
		got := false
		for _, a := range l {
			if here, err := o.d.System.HasOwner(sender); err != nil || !here || ctx.Err() != nil {
				break // the app is closed
			}
			code, _ := o.fetch(ctx, a, true)
			got = got || code != "offline"
		}
		o.mu.Lock()
		if o.job == nil && o.store != nil && o.seen != nil && !o.lookOnly() {
			o.seen.stored = o.store.Trim(o.st.Addons)
		}
		cancel()
		o.auto = nil
		o.idle.Broadcast()
		o.mu.Unlock()
		if got {
			o.emit()
		}
	}()
}

// onWifi asks for the connection in use, which the network service lists first.
func (o *Doctor) onWifi() bool {
	n := o.d.Platform.Network
	var l []struct {
		Path  dbus.ObjectPath
		Props map[string]dbus.Variant
	}
	if n.Bus == "" || o.d.System == nil || o.d.System.Call(n.Bus, n.Path, n.Method, &l) != nil {
		return false
	}
	for _, s := range l {
		if state, _ := s.Props["State"].Value().(string); slices.Contains(n.UpStates, state) {
			typ, _ := s.Props["Type"].Value().(string)
			return typ == n.FreeType
		}
	}
	return false
}
