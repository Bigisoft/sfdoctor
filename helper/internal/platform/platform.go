// Package platform resolves the few things of Sailfish itself the doctor has
// to know. The names are in a data file, and each is looked up at the moment
// it is needed: what cannot be found is an error, never a guess.
package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
)

// Query is one question on the system bus.
type Query struct {
	Bus    string `json:"bus"`
	Path   string `json:"path"`
	Method string `json:"method"`
}

// Platform is the data file.
type Platform struct {
	HomeBusName    string   `json:"home_bus_name"` // its owner is the home screen
	SoundSocket    string   `json:"sound_socket"`  // below the user's runtime folder; its owner is the sound service
	SoundFollowers []string `json:"sound_followers"`
	UpdateMarker   string   `json:"update_marker"`
	OSRelease      string   `json:"os_release"`
	Call           struct {
		Query
		Idle string `json:"idle"`
	} `json:"call"`
	PackageManager Query `json:"package_manager"`
	Bluetooth      struct {
		Query
		AudioInterface string `json:"audio_interface"`
	} `json:"bluetooth"`
	Network struct {
		Query
		FreeType string   `json:"free_type"`
		UpStates []string `json:"up_states"`
	} `json:"network"`
	DownloadHosts  []string `json:"download_hosts"`
	UtilitiesEntry string   `json:"utilities_entry"`
}

var (
	unitRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*\.service$`)
	hostRe = regexp.MustCompile(`^[a-z0-9.-]+$`)
)

// Load reads the data file. trust is nil for run.Trusted.
func Load(path string, trust func(string) error) (Platform, error) {
	b, err := run.ReadFile(path, 64<<10, trust)
	if err != nil {
		return Platform{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p Platform
	if err := dec.Decode(&p); err != nil {
		return Platform{}, err
	}
	for _, u := range p.SoundFollowers {
		if !unitRe.MatchString(u) {
			return Platform{}, fmt.Errorf("%q is not a service", u)
		}
	}
	for _, h := range p.DownloadHosts {
		if !hostRe.MatchString(h) {
			return Platform{}, fmt.Errorf("%q is not a host", h)
		}
	}
	if p.SoundSocket != "" && !filepath.IsLocal(p.SoundSocket) {
		return Platform{}, fmt.Errorf("%q is not below the user's folder", p.SoundSocket)
	}
	return p, nil
}

// Bus is what the doctor asks a D-Bus daemon.
type Bus interface {
	PID(name string) (uint32, error)
	HasOwner(name string) (bool, error)
	Call(dest, path, method string, out ...interface{}) error
}

// Conn is a Bus on a real connection. It never starts a service by asking.
type Conn struct{ C *dbus.Conn }

const busLimit = 5 * time.Second

func (c Conn) ask(o dbus.BusObject, method string, args []interface{}, out ...interface{}) error {
	ctx, cancel := context.WithTimeout(context.Background(), busLimit)
	defer cancel()
	return o.CallWithContext(ctx, method, dbus.FlagNoAutoStart, args...).Store(out...)
}

// PID is the process that owns a name.
func (c Conn) PID(name string) (p uint32, err error) {
	err = c.ask(c.C.BusObject(), "org.freedesktop.DBus.GetConnectionUnixProcessID", []interface{}{name}, &p)
	return
}

// UID is the user that owns a name.
func (c Conn) UID(name string) (u uint32, err error) {
	err = c.ask(c.C.BusObject(), "org.freedesktop.DBus.GetConnectionUnixUser", []interface{}{name}, &u)
	return
}

// HasOwner says whether a name is taken right now.
func (c Conn) HasOwner(name string) (ok bool, err error) {
	err = c.ask(c.C.BusObject(), "org.freedesktop.DBus.NameHasOwner", []interface{}{name}, &ok)
	return
}

// Call asks a running service and stores its answer.
func (c Conn) Call(dest, path, method string, out ...interface{}) error {
	if !dbus.ObjectPath(path).IsValid() {
		return fmt.Errorf("%q is not a path", path)
	}
	return c.ask(c.C.Object(dest, dbus.ObjectPath(path)), method, nil, out...)
}

// usualFirst is where the ids of normal users start on the phones known so far.
const usualFirst = 100000

// FirstUser reads from the text of /etc/login.defs where the ids of normal
// users start. Without a usable line the usual value counts: at worst nobody
// is then at the phone, but never one of the system's own users.
func FirstUser(loginDefs string) uint32 {
	for _, l := range strings.Split(loginDefs, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || f[0] != "UID_MIN" {
			continue
		}
		if n, err := strconv.ParseUint(f[1], 10, 32); err == nil && n >= 1000 {
			return uint32(n)
		}
	}
	return usualFirst
}

// SessionUser finds the person in front of the phone in the output of
// "loginctl list-sessions --no-legend" and /etc/passwd. It has to be exactly
// one normal user, with an id from first on and a session on the phone's own
// screen.
func SessionUser(loginctlOut, passwd string, first uint32) (*run.User, error) {
	var u *run.User
	for _, l := range strings.Split(loginctlOut, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 || f[3] != "seat0" {
			continue
		}
		id, err := strconv.ParseUint(f[1], 10, 32)
		if err != nil || uint32(id) < first {
			continue
		}
		if u != nil && (u.UID != uint32(id) || u.Name != f[2]) {
			return nil, errors.New("two users on the screen")
		}
		u = &run.User{UID: uint32(id), Name: f[2], Runtime: fmt.Sprintf("/run/user/%d", id)}
	}
	if u == nil {
		return nil, errors.New("no user on the screen")
	}
	for _, l := range strings.Split(passwd, "\n") {
		f := strings.Split(l, ":")
		if len(f) >= 4 && f[0] == u.Name && f[2] == strconv.Itoa(int(u.UID)) {
			if g, err := strconv.ParseUint(f[3], 10, 32); err == nil {
				u.GID = uint32(g)
				return u, nil
			}
		}
	}
	return nil, errors.New("the user is not known")
}

// UnitOfPID reads the service a process runs in from the text of its
// /proc/<pid>/cgroup. Only services inside a user's manager count: the manager
// itself must never come out, because restarting it would end the session.
func UnitOfPID(cgroup string) (string, error) {
	for _, l := range strings.Split(cgroup, "\n") {
		f := strings.SplitN(l, ":", 3)
		if len(f) != 3 || (f[1] != "name=systemd" && f[1] != "") {
			continue
		}
		parts := strings.Split(f[2], "/")
		manager := slices.IndexFunc(parts, func(s string) bool {
			return strings.HasPrefix(s, "user@") && strings.HasSuffix(s, ".service")
		})
		last := parts[len(parts)-1]
		if manager >= 0 && manager < len(parts)-1 && unitRe.MatchString(last) {
			return last, nil
		}
	}
	return "", errors.New("it is not a service of the session")
}

// ReadCgroup reads /proc/<pid>/cgroup.
func ReadCgroup(pid uint32) (string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	return string(b), err
}

// HomeUnit finds the service the home screen runs in.
func (p Platform) HomeUnit(session Bus, readCgroup func(pid uint32) (string, error)) (string, error) {
	if p.HomeBusName == "" || session == nil {
		return "", errors.New("the home screen cannot be looked for")
	}
	pid, err := session.PID(p.HomeBusName)
	if err != nil {
		return "", err
	}
	g, err := readCgroup(pid)
	if err != nil {
		return "", err
	}
	return UnitOfPID(g)
}

// SoundUnit finds the service that answers on the sound socket. systemd may
// hold the socket too and does not count; more than one service is an error.
func (p Platform) SoundUnit(u *run.User, holders func(socket string) ([]uint32, error), readCgroup func(uint32) (string, error)) (string, error) {
	if p.SoundSocket == "" || u == nil {
		return "", errors.New("the sound service cannot be looked for")
	}
	pids, err := holders(filepath.Join(u.Runtime, p.SoundSocket))
	if err != nil {
		return "", err
	}
	unit := ""
	for _, pid := range pids {
		g, err := readCgroup(pid)
		if err != nil {
			continue
		}
		n, err := UnitOfPID(g)
		if err != nil {
			continue
		}
		if unit != "" && unit != n {
			return "", errors.New("two services have the sound socket")
		}
		unit = n
	}
	if unit == "" {
		return "", errors.New("no service has the sound socket")
	}
	return unit, nil
}

// SocketHolders lists the processes that have a Unix socket with this path
// open, without connecting to it.
func SocketHolders(path string) ([]uint32, error) {
	b, err := os.ReadFile("/proc/net/unix")
	if err != nil {
		return nil, err
	}
	nodes := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) == 8 && f[7] == path {
			nodes["socket:["+f[6]+"]"] = true
		}
	}
	var pids []uint32
	links, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, l := range links {
		to, err := os.Readlink(l)
		if err != nil || !nodes[to] {
			continue
		}
		pid, _ := strconv.ParseUint(strings.Split(l, "/")[2], 10, 32)
		if !slices.Contains(pids, uint32(pid)) {
			pids = append(pids, uint32(pid))
		}
	}
	if len(pids) == 0 {
		return nil, fmt.Errorf("nobody has %s", path)
	}
	return pids, nil
}

// StartMark returns a value that is another one after each start of a service
// of the session.
func StartMark(ctx context.Context, r run.Runner, u *run.User, unit string) (string, error) {
	res, err := r.Run(ctx, run.Cmd{Argv: []string{"systemctl", "--user", "show", unit, "-p", "InvocationID",
		"-p", "ActiveEnterTimestampMonotonic"}, As: u, Timeout: 10 * time.Second})
	if err != nil {
		return "", err
	}
	if res.Exit == 0 {
		for _, k := range []string{"InvocationID=", "ActiveEnterTimestampMonotonic="} {
			for _, l := range strings.Split(res.Out, "\n") {
				if v, ok := strings.CutPrefix(l, k); ok && v != "" && v != "0" {
					return v, nil
				}
			}
		}
	}
	return "", fmt.Errorf("%s does not say when it started", unit)
}

var versionRe = regexp.MustCompile(`^[A-Za-z0-9._+-]+$`)

// OSVersion reads VERSION_ID from the text of /etc/os-release.
func OSVersion(osRelease string) string {
	for _, l := range strings.Split(osRelease, "\n") {
		if v, ok := strings.CutPrefix(l, "VERSION_ID="); ok {
			if v = strings.Trim(v, `"`); versionRe.MatchString(v) {
				return v
			}
		}
	}
	return ""
}

// Fingerprint is a text that changes when the system or a watched package
// does. An installation of the same version counts as a change: it also puts
// the original files back.
func Fingerprint(osVersion string, watched []rpmq.Pkg) string {
	l := make([]string, 0, len(watched))
	for _, p := range watched {
		l = append(l, fmt.Sprintf("%s=%s@%d", p.Name, p.VerRel(), p.InstallTime))
	}
	slices.Sort(l)
	return strings.Join(append([]string{osVersion}, slices.Compact(l)...), "|")
}
