// Package run starts other programs: with fixed arguments, a clean
// environment, a time limit and a limit on what is kept of their output. There
// is no shell anywhere.
package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// User is the person whose session is on the phone's screen.
type User struct {
	UID, GID uint32
	Name     string
	Runtime  string // /run/user/<uid>
}

// Bus is the address of the user's session bus.
func (u *User) Bus() string { return "unix:path=" + u.Runtime + "/dbus/user_bus_socket" }

// Cmd is one program to start.
type Cmd struct {
	Argv    []string
	As      *User         // nil: as we are
	Timeout time.Duration // 0: one minute; NoLimit: never stopped from here
	MaxOut  int           // 0: 8 KiB
}

// NoLimit is for a package transaction: killing one in the middle would leave
// a half-installed package.
const NoLimit time.Duration = -1

const (
	defaultTimeout = time.Minute
	defaultMaxOut  = 8192
)

// grace is how long a program that is told to end may take for it.
var grace = 10 * time.Second

// Result is what a program left. Out holds its output and its errors.
type Result struct {
	Exit     int
	Out      string
	TimedOut bool
}

// Runner starts programs. The error says only that one could not be started.
type Runner interface {
	Run(ctx context.Context, c Cmd) (Result, error)
}

// New returns the Runner that starts real programs.
func New() Runner { return system{} }

type system struct{}

// head keeps the first bytes and drops the rest.
type head struct {
	mu   sync.Mutex
	b    []byte
	left int
}

func (h *head) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := min(len(p), h.left)
	h.b = append(h.b, p[:n]...)
	h.left -= n
	return len(p), nil
}

func (h *head) String() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return string(h.b)
}

func (system) Run(ctx context.Context, c Cmd) (Result, error) {
	if len(c.Argv) == 0 {
		return Result{}, errors.New("no program")
	}
	if c.Timeout == 0 {
		c.Timeout = defaultTimeout
	}
	if c.MaxOut == 0 {
		c.MaxOut = defaultMaxOut
	}
	path, err := lookUp(c.Argv[0])
	if err != nil {
		return Result{}, err
	}
	out := &head{left: c.MaxOut}
	cmd := &exec.Cmd{Path: path, Args: c.Argv, Dir: "/", Stdout: out, Stderr: out,
		Env:         []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C"},
		SysProcAttr: &syscall.SysProcAttr{Setpgid: true},
		// a program that leaves something running with our pipe is not waited for
		WaitDelay: time.Second}
	if u := c.As; u != nil {
		cmd.Env = append(cmd.Env, "XDG_RUNTIME_DIR="+u.Runtime, "DBUS_SESSION_BUS_ADDRESS="+u.Bus(),
			"PULSE_SERVER=unix:"+u.Runtime+"/pulse/native")
		if int(u.UID) != os.Geteuid() {
			cmd.SysProcAttr.Credential = &syscall.Credential{Uid: u.UID, Gid: u.GID}
		}
	}
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	r := Result{}
	if c.Timeout == NoLimit {
		<-done
	} else {
		limit := time.NewTimer(c.Timeout)
		defer limit.Stop()
		select {
		case <-done:
		case <-limit.C:
			r.TimedOut = true
		case <-ctx.Done():
			r.TimedOut = true
		}
		if r.TimedOut {
			// rpm frees the locks of its database when it is asked to end
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			more := time.NewTimer(grace)
			defer more.Stop()
			select {
			case <-done:
			case <-more.C:
			}
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // also what it has started
			<-done
		}
	}
	r.Exit, r.Out = cmd.ProcessState.ExitCode(), out.String()
	return r, nil
}

// lookUp finds a system program by name in the same folders its own search
// path has; a path is taken as it is.
func lookUp(name string) (string, error) {
	if strings.HasPrefix(name, "/") {
		return name, nil
	}
	if !strings.Contains(name, "/") {
		for _, d := range []string{"/usr/sbin", "/usr/bin", "/sbin", "/bin"} {
			p := filepath.Join(d, name)
			if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0111 != 0 {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("%s: no such program", name)
}

// Trusted says whether only root could have put this file there: a regular
// file of root that nobody else can write, and the same for every folder above
// it. Links are refused wherever they are in the path.
func Trusted(path string) error { return trusted(path, "/", 0) }

func trusted(path, top string, uid uint32) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("%s: not a plain absolute path", path)
	}
	rel, err := filepath.Rel(top, path)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s: not below %s", path, top)
	}
	parts := append([]string{""}, strings.Split(rel, "/")...)
	at := top
	for i, p := range parts {
		at = filepath.Join(at, p)
		st, err := os.Lstat(at)
		if err != nil {
			return err
		}
		last := i == len(parts)-1
		switch {
		case last && !st.Mode().IsRegular():
			return fmt.Errorf("%s: not a regular file", at)
		case !last && !st.IsDir():
			return fmt.Errorf("%s: not a folder", at)
		case st.Sys().(*syscall.Stat_t).Uid != uid:
			return fmt.Errorf("%s: does not belong to root", at)
		case st.Mode().Perm()&0022 != 0:
			return fmt.Errorf("%s: others can write it", at)
		}
	}
	return nil
}

// ReadFile reads a small data file that steers what root does. trust is the
// test its path has to pass, nil for Trusted.
func ReadFile(path string, max int64, trust func(string) error) ([]byte, error) {
	if trust == nil {
		trust = Trusted
	}
	if err := trust(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, max)
	}
	return b, nil
}
