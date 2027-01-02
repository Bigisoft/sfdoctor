package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"sfdoctor/internal/platform"
)

// Name is the doctor's name on the system bus and the name of its interface.
const Name = "org.sfdoctor"

// Path is where it answers.
const Path = dbus.ObjectPath("/org/sfdoctor")

// bus has the methods others can call, and only those.
type bus struct{ o *Doctor }

func (b bus) ask(s dbus.Sender, method string, args ...interface{}) (string, *dbus.Error) {
	uid, err := b.o.d.UIDOf(string(s))
	if err != nil {
		return text(refusal{Error: "denied"}), nil
	}
	return b.o.Ask(uid, string(s), method, args...), nil
}

func (b bus) Status(s dbus.Sender) (string, *dbus.Error)           { return b.ask(s, "Status") }
func (b bus) Check(s dbus.Sender) (string, *dbus.Error)            { return b.ask(s, "Check") }
func (b bus) Repair(s dbus.Sender, a string) (string, *dbus.Error) { return b.ask(s, "Repair", a) }
func (b bus) SwitchOff(s dbus.Sender, a string) (string, *dbus.Error) {
	return b.ask(s, "SwitchOff", a)
}
func (b bus) SwitchOn(s dbus.Sender, a string) (string, *dbus.Error) { return b.ask(s, "SwitchOn", a) }
func (b bus) GoBack(s dbus.Sender, a string) (string, *dbus.Error)   { return b.ask(s, "GoBack", a) }
func (b bus) FetchCopy(s dbus.Sender, a string) (string, *dbus.Error) {
	return b.ask(s, "FetchCopy", a)
}
func (b bus) InstallAgain(s dbus.Sender, a string) (string, *dbus.Error) {
	return b.ask(s, "InstallAgain", a)
}
func (b bus) Forget(s dbus.Sender, a string) (string, *dbus.Error)  { return b.ask(s, "Forget", a) }
func (b bus) Dismiss(s dbus.Sender, a string) (string, *dbus.Error) { return b.ask(s, "Dismiss", a) }
func (b bus) Restart(s dbus.Sender, p string) (string, *dbus.Error) { return b.ask(s, "Restart", p) }
func (b bus) SetOption(s dbus.Sender, name string, on bool) (string, *dbus.Error) {
	return b.ask(s, "SetOption", name, on)
}

// calls counts the calls, for the helper to know when nobody needs it.
type calls struct {
	mu   sync.Mutex
	open int
	last time.Time
}

func (c *calls) enter() {
	c.mu.Lock()
	c.open++
	c.mu.Unlock()
}

func (c *calls) leave() {
	c.mu.Lock()
	c.open--
	c.last = time.Now()
	c.mu.Unlock()
}

func (c *calls) quietFor() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.open > 0 {
		return 0
	}
	return time.Since(c.last)
}

// Serve answers on the bus until nobody has asked for a while, or until ctx
// ends. Either way a step that runs comes to its end first.
func Serve(ctx context.Context, conn *dbus.Conn, d Deps, idle time.Duration) error {
	if d.System == nil {
		d.System = platform.Conn{C: conn}
	}
	c := &calls{last: time.Now()}
	uidOf := d.UIDOf
	if uidOf == nil {
		uidOf = platform.Conn{C: conn}.UID
	}
	d.UIDOf = uidOf
	o := New(d)
	o.ctx = ctx
	o.emit = func() { _ = conn.Emit(Path, Name+".Changed") }
	b := bus{o}
	if err := conn.ExportMethodTable(table(b, c), Path, Name); err != nil {
		return err
	}
	node := &introspect.Node{Name: string(Path), Interfaces: []introspect.Interface{introspect.IntrospectData, {
		Name: Name, Methods: introspect.Methods(b), Signals: []introspect.Signal{{Name: "Changed"}}}}}
	if err := conn.Export(introspect.NewIntrospectable(node), Path, "org.freedesktop.DBus.Introspectable"); err != nil {
		return err
	}
	r, err := conn.RequestName(Name, dbus.NameFlagDoNotQueue)
	if err != nil {
		return err
	}
	if r != dbus.RequestNameReplyPrimaryOwner {
		return errors.New("another helper runs already")
	}
	every := time.NewTicker(min(idle/4, time.Second))
	defer every.Stop()
	for {
		select {
		case <-ctx.Done():
		case <-conn.Context().Done():
			o.Wait()
			return errors.New("the bus is gone")
		case <-every.C:
			if c.quietFor() < idle || o.working() {
				continue
			}
		}
		// from here on a new call starts a new helper
		_, _ = conn.ReleaseName(Name)
		for c.quietFor() == 0 {
			time.Sleep(10 * time.Millisecond)
		}
		o.Wait()
		return nil
	}
}

// table wraps each method so that its call is counted.
func table(b bus, c *calls) map[string]interface{} {
	plain := func(f func(dbus.Sender) (string, *dbus.Error)) interface{} {
		return func(s dbus.Sender) (string, *dbus.Error) { c.enter(); defer c.leave(); return f(s) }
	}
	named := func(f func(dbus.Sender, string) (string, *dbus.Error)) interface{} {
		return func(s dbus.Sender, a string) (string, *dbus.Error) { c.enter(); defer c.leave(); return f(s, a) }
	}
	return map[string]interface{}{"Status": plain(b.Status), "Check": plain(b.Check), "Repair": named(b.Repair),
		"SwitchOff": named(b.SwitchOff), "SwitchOn": named(b.SwitchOn), "GoBack": named(b.GoBack), "FetchCopy": named(b.FetchCopy),
		"InstallAgain": named(b.InstallAgain), "Forget": named(b.Forget), "Dismiss": named(b.Dismiss), "Restart": named(b.Restart),
		"SetOption": func(s dbus.Sender, n string, on bool) (string, *dbus.Error) {
			c.enter()
			defer c.leave()
			return b.SetOption(s, n, on)
		}}
}
