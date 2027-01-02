package run

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestRunCleanEnvironment(t *testing.T) {
	t.Setenv("SECRET", "x")
	lines := func(c Cmd) []string {
		t.Helper()
		r, err := New().Run(context.Background(), c)
		if err != nil || r.Exit != 0 {
			t.Fatalf("env: %+v, %v", r, err)
		}
		l := strings.Split(strings.TrimSpace(r.Out), "\n")
		sort.Strings(l)
		return l
	}
	got := lines(Cmd{Argv: []string{"/usr/bin/env"}})
	want := []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("as root: %q", got)
	}
	me := &User{UID: uint32(os.Getuid()), GID: uint32(os.Getgid()), Name: "me", Runtime: "/run/user/7"}
	got = lines(Cmd{Argv: []string{"/usr/bin/env"}, As: me})
	want = []string{"DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/7/dbus/user_bus_socket", "LC_ALL=C",
		"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "PULSE_SERVER=unix:/run/user/7/pulse/native", "XDG_RUNTIME_DIR=/run/user/7"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("as the user: %q", got)
	}
}

func TestRunAsAnotherUserDropsEverything(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("only root can become another user")
	}
	r, err := New().Run(context.Background(), Cmd{Argv: []string{"/usr/bin/id"}, As: &User{UID: 100000, GID: 100000}})
	if err != nil || !strings.HasPrefix(r.Out, "uid=100000 gid=100000 groups=100000") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestRunCapsOutput(t *testing.T) {
	r, err := New().Run(context.Background(), Cmd{Argv: []string{"/bin/sh", "-c", "head -c 102400 /dev/zero"}})
	if err != nil || r.Exit != 0 || len(r.Out) != 8192 {
		t.Fatalf("exit %d, %d bytes, %v", r.Exit, len(r.Out), err)
	}
}

func TestRunExitStatusAndMissingProgram(t *testing.T) {
	r, err := New().Run(context.Background(), Cmd{Argv: []string{"/bin/sh", "-c", "echo no >&2; exit 3"}})
	if err != nil || r.Exit != 3 || r.Out != "no\n" || r.TimedOut {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err = New().Run(context.Background(), Cmd{Argv: []string{"/no/such/program"}}); err == nil {
		t.Fatal("a program that is not there is an error")
	}
	if _, err = New().Run(context.Background(), Cmd{}); err == nil {
		t.Fatal("no program is an error")
	}
}

func alive(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	return !strings.Contains(string(b), ") Z ") // a zombie is dead
}

func TestRunKillsGroupOnTimeout(t *testing.T) {
	pids := filepath.Join(t.TempDir(), "pids")
	start := time.Now()
	r, err := New().Run(context.Background(), Cmd{
		Argv:    []string{"/bin/sh", "-c", `sleep 30 & echo $! > "$1"; echo $$ >> "$1"; sleep 30`, "sh", pids},
		Timeout: 200 * time.Millisecond})
	if err != nil || !r.TimedOut || time.Since(start) > 2*time.Second {
		t.Fatalf("%+v %v after %v", r, err, time.Since(start))
	}
	b, _ := os.ReadFile(pids)
	all := strings.Fields(string(b))
	if len(all) != 2 {
		t.Fatalf("pids: %q", b)
	}
	for _, s := range all {
		pid, _ := strconv.Atoi(s)
		for i := 0; i < 50 && alive(pid); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if alive(pid) {
			t.Errorf("%d is still there: %v", pid, syscall.Kill(pid, 0))
		}
	}
}

// A program that is stopped may put its things in order first: rpm frees the
// locks of its database.
func TestRunAsksBeforeItKills(t *testing.T) {
	dir := t.TempDir()
	r, err := New().Run(context.Background(), Cmd{
		Argv:    []string{"/bin/sh", "-c", `trap 'echo clean > "$1"; exit 0' TERM; sleep 30 & wait`, "sh", dir + "/mark"},
		Timeout: 200 * time.Millisecond})
	if b, _ := os.ReadFile(dir + "/mark"); err != nil || !r.TimedOut || string(b) != "clean\n" {
		t.Errorf("%+v %v %q", r, err, b)
	}
	old := grace
	defer func() { grace = old }()
	grace = 300 * time.Millisecond
	start := time.Now()
	r, err = New().Run(context.Background(), Cmd{Argv: []string{"/bin/sh", "-c", `trap '' TERM; echo on; sleep 30; sleep 30`},
		Timeout: 200 * time.Millisecond})
	if took := time.Since(start); err != nil || !r.TimedOut || took < 450*time.Millisecond || took > 3*time.Second {
		t.Errorf("one that does not listen: %+v %v after %v", r, err, took)
	}
}

func TestRunWithoutLimitIsNeverKilled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := New().Run(ctx, Cmd{Argv: []string{"/bin/sh", "-c", "sleep 0.3; echo done"}, Timeout: NoLimit})
	if err != nil || r.Exit != 0 || r.Out != "done\n" || r.TimedOut {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestTrusted(t *testing.T) {
	top := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	mk := func(rel string, dir, file os.FileMode) string {
		t.Helper()
		p := filepath.Join(top, rel)
		must(os.MkdirAll(filepath.Dir(p), 0755))
		must(os.WriteFile(p, []byte("x"), 0600))
		must(os.Chmod(p, file))
		must(os.Chmod(filepath.Dir(p), dir))
		return p
	}
	must(os.Chmod(top, 0755))
	good := mk("good/a", 0755, 0755)
	must(os.Symlink(good, filepath.Join(top, "good/link")))
	must(os.Symlink(filepath.Join(top, "good"), filepath.Join(top, "short")))
	uid := uint32(os.Getuid())
	for _, c := range []struct {
		name, path string
		uid        uint32
		ok         bool
	}{
		{"a file of root", good, uid, true},
		{"a file of somebody else", good, uid + 1, false},
		{"group can write", mk("group/a", 0755, 0775), uid, false},
		{"everyone can write", mk("world/a", 0755, 0757), uid, false},
		{"folder everyone can write", mk("open/a", 0777, 0755), uid, false},
		{"link at the end", filepath.Join(top, "good/link"), uid, false},
		{"link in the middle", filepath.Join(top, "short/a"), uid, false},
		{"relative", "good/a", uid, false},
		{"not clean", top + "/good/../good/a", uid, false},
		{"a folder", filepath.Join(top, "good"), uid, false},
		{"not there", filepath.Join(top, "good/b"), uid, false},
	} {
		if err := trusted(c.path, top, c.uid); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// the real one looks at every folder from the root on
	if err := Trusted(good); err == nil && top != "/" {
		t.Error("a file below the temporary folder is never trusted")
	}
	if err := Trusted("/usr/bin/env"); err != nil {
		t.Errorf("a program of the system: %v", err)
	}
}

func TestReadFileRules(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "a")
	if err := os.WriteFile(p, []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	fine := func(string) error { return nil }
	if b, err := ReadFile(p, 5, fine); err != nil || string(b) != "hello" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := ReadFile(p, 4, fine); err == nil {
		t.Error("too large")
	}
	if _, err := ReadFile(p, 5, nil); err == nil {
		t.Error("without a test of its own the real one counts")
	}
	_ = os.Symlink(p, p+"l")
	if _, err := ReadFile(p+"l", 5, fine); err == nil {
		t.Error("a link")
	}
	_ = syscall.Mkfifo(p+"f", 0644)
	if _, err := ReadFile(p+"f", 5, fine); err == nil {
		t.Error("a pipe")
	}
}

func TestFakeAnswersByLongestPrefix(t *testing.T) {
	f := &Fake{}
	f.On([]string{"rpm"}, Result{Exit: 1})
	f.On([]string{"rpm", "-q"}, Result{Out: "x"})
	a, _ := f.Run(context.Background(), Cmd{Argv: []string{"rpm", "-q", "a"}})
	b, _ := f.Run(context.Background(), Cmd{Argv: []string{"rpm", "-U"}})
	c, _ := f.Run(context.Background(), Cmd{Argv: []string{"other"}})
	if a.Out != "x" || b.Exit != 1 || c.Exit != 127 || len(f.Seen("rpm")) != 2 || len(f.Seen()) != 3 {
		t.Fatalf("%+v %+v %+v %v", a, b, c, f.Calls)
	}
	f.On([]string{"rpm", "-q"}, Result{Out: "y"}) // a later answer replaces the earlier one
	if a, _ = f.Run(context.Background(), Cmd{Argv: []string{"rpm", "-q", "a"}}); a.Out != "y" {
		t.Fatal(a)
	}
}
