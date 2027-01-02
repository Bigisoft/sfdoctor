package api

import (
	"context"
	"os"
	"path/filepath"

	"sfdoctor/internal/act"
	"sfdoctor/internal/addon"
	"sfdoctor/internal/check"
)

// Leave switches on again whatever was switched off, because nobody can do it
// once the doctor is removed, and then deletes all it has kept. It returns
// false when something is left over; what belongs to an add-on is kept then.
// When ctx ends it returns at once, and a step that runs ends by itself.
func (o *Doctor) Leave(ctx context.Context) bool {
	done := make(chan bool, 1)
	go func() { done <- o.leave(ctx) }()
	select {
	case clean := <-done:
		return clean
	case <-ctx.Done():
		return false
	}
}

func (o *Doctor) leave(ctx context.Context) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.ctx = ctx
	o.begin()
	clean := true
	if err := o.look(false); err != nil {
		// the package database can be locked: at least the units and the files
		clean = len(o.st.Addons) == 0
		o.seen = &look{results: map[string]check.Result{}, session: o.d.Session()}
		for id, st := range o.st.Addons {
			r := check.Result{ID: id}
			for _, u := range st.UnitsWere {
				r.Units = append(r.Units, check.Unit{Name: u.Name, User: u.User})
			}
			o.seen.addons, o.seen.results[id] = append(o.seen.addons, addon.Addon{ID: id, Name: st.Name}), r
		}
	}
	for _, a := range o.seen.addons {
		st := o.st.Of(a.ID)
		aside := func() bool { return o.store != nil && len(o.store.AsideList(a.ID)) > 0 }
		if !st.Off && !st.OffPartly && !aside() {
			continue
		}
		e := act.Exec{Env: o.env(o.seen.session), S: o.store, Dir: o.d.StateDir, All: o.seen.addons, Fit: fit(o.seen.print, a),
			Mark: func(part string) string { return o.mark(o.seen, part) }, Save: o.save}
		steps, err := e.Plan(ctx, act.On, a, o.seen.results[a.ID], st)
		if err != nil {
			clean = false
			continue
		}
		e.Do(ctx, act.On, a, steps, st)
		if ctx.Err() != nil {
			return false
		}
		if aside() || st.Off || st.OffPartly {
			clean = false
		}
	}
	if !clean {
		return false
	}
	ok := os.RemoveAll(o.d.StoreRoot) == nil
	files, err := os.ReadDir(o.d.StateDir) // the folder itself is the package's
	for _, f := range files {
		ok = os.Remove(filepath.Join(o.d.StateDir, f.Name())) == nil && ok
	}
	return err == nil && ok
}
