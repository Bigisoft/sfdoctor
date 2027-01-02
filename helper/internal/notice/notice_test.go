package notice

import (
	"encoding/base64"
	"strings"
	"sync"
	"testing"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/testbus"
)

// home answers in its own goroutine, so the test reads it under the lock too.
type home struct {
	sync.Mutex
	replaces []uint32
	title    string
	body     string
	actions  []string
	hints    map[string]dbus.Variant
	closed   []uint32
}

func (h *home) Notify(app string, replaces uint32, icon, title, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
	h.Lock()
	defer h.Unlock()
	h.replaces, h.title, h.body, h.actions, h.hints = append(h.replaces, replaces), title, body, actions, hints
	return 7, nil
}

func (h *home) CloseNotification(id uint32) *dbus.Error {
	h.Lock()
	defer h.Unlock()
	h.closed = append(h.closed, id)
	return nil
}

func TestSend(t *testing.T) {
	join := testbus.Start(t)
	h, srv, c := &home{}, join(), join()
	if err := srv.Export(h, "/org/freedesktop/Notifications", "org.freedesktop.Notifications"); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.RequestName("org.freedesktop.Notifications", 0); err != nil {
		t.Fatal(err)
	}
	id, err := Send(c, 3, "T", "B", "sfbar")
	h.Lock()
	if err != nil || id != 7 || h.replaces[0] != 3 || h.title != "T" || h.body != "B" || h.actions[0] != "default" {
		t.Errorf("%d %v %+v", id, err, h)
	}
	a, _ := h.hints["x-nemo-remote-action-default"].Value().(string)
	f := strings.Fields(a)
	if len(f) != 5 || strings.Join(f[:4], " ") != "org.sfdoctor.app / org.sfdoctor.app openPage" {
		t.Fatalf("%q", a)
	}
	if b, err := base64.StdEncoding.DecodeString(f[4]); err != nil || string(b) != "\x00\x00\x00\x0a\x00\x00\x00\x00\x0a\x00s\x00f\x00b\x00a\x00r" {
		t.Errorf("%q %v", b, err)
	}
	h.Unlock()
	err = Close(c, 7)
	h.Lock()
	defer h.Unlock()
	if err != nil || len(h.closed) != 1 || h.closed[0] != 7 {
		t.Errorf("%v %v", err, h.closed)
	}
}
