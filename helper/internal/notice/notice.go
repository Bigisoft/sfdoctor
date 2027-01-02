// Package notice shows the one notification the doctor has.
package notice

import (
	"encoding/base64"
	"encoding/binary"
	"unicode/utf16"

	"github.com/godbus/dbus/v5"
)

// App is the name of the app on the session bus; a call to it starts it.
const App = "org.sfdoctor.app"

func server(c *dbus.Conn) dbus.BusObject {
	return c.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
}

// Send shows a notification in the place of the one with the number replaces
// (0: a new one). A tap opens the app at the page openArg, "" for the first.
func Send(session *dbus.Conn, replaces uint32, title, body, openArg string) (uint32, error) {
	hints := map[string]dbus.Variant{"x-nemo-remote-action-default": dbus.MakeVariant(
		App + " / " + App + " openPage " + qvariant(openArg))}
	var id uint32
	err := server(session).Call("org.freedesktop.Notifications.Notify", 0, "Add-on doctor", replaces, "icon-lock-warning",
		title, body, []string{"default", ""}, hints, int32(-1)).Store(&id)
	return id, err
}

// Close takes a notification away.
func Close(session *dbus.Conn, id uint32) error {
	return server(session).Call("org.freedesktop.Notifications.CloseNotification", 0, id).Err
}

// qvariant is a QVariant with a QString as Qt's QDataStream writes it, the
// form in which the home screen keeps the argument of a tap.
func qvariant(s string) string {
	u := utf16.Encode([]rune(s))
	b := binary.BigEndian.AppendUint32([]byte{0, 0, 0, 10, 0}, uint32(2*len(u)))
	for _, c := range u {
		b = binary.BigEndian.AppendUint16(b, c)
	}
	return base64.StdEncoding.EncodeToString(b)
}
