package store

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"sfdoctor/internal/rpmfile"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/state"
)

const fixtures = "../../testdata/rpm/"

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "store"), true, uint32(os.Getuid()))
	must(t, err)
	return s
}

// fixture is one of the built packages and what the database would say of it.
func fixture(t *testing.T, file string) (data []byte, p rpmq.Pkg) {
	t.Helper()
	b, err := os.ReadFile(fixtures + file + ".rpm")
	must(t, err)
	i, err := rpmfile.Read(fixtures + file + ".rpm")
	must(t, err)
	return b, rpmq.Pkg{Name: i.Name, Version: i.Version, Release: i.Release, Arch: i.Arch, HeaderSHA256: i.HeaderSHA256}
}

func (s *Store) tempWith(t *testing.T, b []byte) string {
	t.Helper()
	f, err := s.Temp()
	must(t, err)
	_, err = f.Write(b)
	must(t, err)
	must(t, f.Close())
	return f.Name()
}

func (s *Store) take(t *testing.T, file string) (state.Copy, rpmq.Pkg) {
	t.Helper()
	b, p := fixture(t, file)
	c, err := s.Adopt(s.tempWith(t, b), "good", p)
	must(t, err)
	return c, p
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func (s *Store) files(t *testing.T) int {
	t.Helper()
	l, err := filepath.Glob(s.Root + "/packages/*/*")
	must(t, err)
	return len(l)
}

func TestOpenRefusesUnsafeFolder(t *testing.T) {
	top, uid := t.TempDir(), uint32(os.Getuid())
	try := func(name string, prepare func(p string), want string) {
		t.Helper()
		p := filepath.Join(top, strings.ReplaceAll(name, " ", "-"))
		prepare(p)
		if s, err := Open(p, true, uid); err == nil || s != nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	try("a link", func(p string) { must(t, os.Mkdir(p+"x", 0700)); must(t, os.Symlink(p+"x", p)) }, "folder")
	try("open mode", func(p string) { must(t, os.Mkdir(p, 0700)); must(t, os.Chmod(p, 0755)) }, "others")
	try("a file", func(p string) { must(t, os.WriteFile(p, nil, 0600)) }, "folder")
	try("a link inside", func(p string) {
		must(t, os.Mkdir(p, 0700))
		must(t, os.Symlink(top, p+"/packages"))
	}, "folder")
	p := filepath.Join(top, "fine")
	if _, err := Open(p, false, uid); err == nil || exists(p) {
		t.Error("looking only must not make it")
	}
	must(t, os.Mkdir(p, 0700))
	half, err := Open(p, false, uid)
	if l, _ := os.ReadDir(p); err != nil || len(l) != 0 || half.AsideList("good") != nil {
		t.Errorf("looking only must not make anything in it: %v %v", l, err)
	}
	must(t, os.Remove(p))
	s, err := Open(p, true, uid)
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(p); st.Mode().Perm() != 0700 || s.Cap != 500<<20 {
		t.Errorf("%v %d", st.Mode(), s.Cap)
	}
	if _, err = Open(p, false, uid); err != nil {
		t.Errorf("again: %v", err)
	}
	if _, err = Open(p, true, uid+1); err == nil {
		t.Error("somebody else's folder")
	}
}

func TestAdoptVerifies(t *testing.T) {
	s := open(t)
	_, p := fixture(t, "good-1-1.noarch")
	for _, f := range []string{"flipped-payload", "flipped-header", "good-2-1.noarch", "stranger-1-1.noarch"} {
		b, err := os.ReadFile(fixtures + f + ".rpm")
		must(t, err)
		tmp := s.tempWith(t, b)
		if c, err := s.Adopt(tmp, "good", p); err == nil || exists(tmp) {
			t.Errorf("%s: %+v %v, still there %v", f, c, err, exists(tmp))
		}
	}
	if s.files(t) != 0 {
		t.Error("something was kept")
	}
	b, _ := fixture(t, "good-1-1.noarch")
	tmp := s.tempWith(t, b)
	c, err := s.Adopt(tmp, "good", p)
	must(t, err)
	sum := sha256.Sum256(b)
	at := filepath.Join(s.Root, "packages", "good", c.File)
	got, err := os.ReadFile(at)
	must(t, err)
	if c.SHA256 != hex.EncodeToString(sum[:]) || string(got) != string(b) || c.Header != p.HeaderSHA256 ||
		c.Name != "good" || c.VerRel() != "1-1" || c.Saved == 0 || exists(tmp) || !strings.HasSuffix(c.File, "-good-1-1.noarch.rpm") {
		t.Errorf("%+v", c)
	}
	if st, _ := os.Stat(at); st.Mode().Perm() != 0600 {
		t.Errorf("%v", st.Mode())
	}
}

func TestHalfSetIsNotComplete(t *testing.T) {
	s := open(t)
	c, p := s.take(t, "good-1-1.noarch")
	_, x := fixture(t, "good-extra-1-1.noarch")
	members := []rpmq.Pkg{p, x}
	if Complete(members, []state.Copy{c}) || Installed(members, []state.Copy{c}) {
		t.Error("one of two")
	}
	e, _ := s.take(t, "good-extra-1-1.noarch")
	both := []state.Copy{c, e}
	if !Complete(members, both) || !Installed(members, both) || !s.Have("good", both) {
		t.Error("both")
	}
	paths, err := s.Paths("good", both)
	if err != nil || len(paths) != 2 || !strings.HasPrefix(paths[0], s.Root+"/packages/good/") {
		t.Errorf("%v %v", paths, err)
	}
	// another build with the same version is another package
	members[1].HeaderSHA256 = "other"
	if !Complete(members, both) || Installed(members, both) {
		t.Error("another build")
	}
	must(t, os.WriteFile(paths[1], []byte("changed"), 0600))
	if _, err := s.Paths("good", both); err == nil {
		t.Error("a changed file")
	}
	must(t, os.Remove(paths[1]))
	if _, err := s.Paths("good", both); err == nil || s.Have("good", both) {
		t.Error("a missing file")
	}
	if s.Have("good", nil) || Complete(nil, nil) {
		t.Error("nothing is not a set")
	}
	c.File = "../../state"
	if _, err := s.Paths("good", []state.Copy{c}); err == nil || s.Have("good", []state.Copy{c}) {
		t.Error("a path out of the folder")
	}
}

func TestRotateKeepsOnlyProvenVersions(t *testing.T) {
	_, two := fixture(t, "good-2-1.noarch")
	// never seen fine: not worth going back to
	s := open(t)
	c, one := s.take(t, "good-1-1.noarch")
	st := &state.AddonState{Current: []state.Copy{c}, NoCopy: "wrong", LastFetchTry: 9}
	s.Rotate("good", st, []rpmq.Pkg{one})
	if len(st.Current) != 1 || st.NoCopy != "wrong" {
		t.Errorf("nothing changed: %+v", st)
	}
	s.Rotate("good", st, []rpmq.Pkg{two})
	if st.Current != nil || st.Previous != nil || s.files(t) != 0 || st.NoCopy != "" || st.LastFetchTry != 0 {
		t.Errorf("not proven: %+v, %d files", st, s.files(t))
	}
	// seen fine: becomes the previous one
	c, _ = s.take(t, "good-1-1.noarch")
	st = &state.AddonState{Current: []state.Copy{c}, LastFine: "1-1"}
	s.Rotate("good", st, []rpmq.Pkg{two})
	if st.Current != nil || !reflect.DeepEqual(st.Previous, []state.Copy{c}) || s.files(t) != 1 {
		t.Errorf("proven: %+v", st)
	}
	// and the older previous one goes when the next version comes
	c2, _ := s.take(t, "good-2-1.noarch")
	st.Current, st.LastFine = []state.Copy{c2}, "2-1"
	three := two
	three.Version, three.HeaderSHA256 = "3", "33"
	s.Rotate("good", st, []rpmq.Pkg{three})
	if !reflect.DeepEqual(st.Previous, []state.Copy{c2}) || s.files(t) != 1 {
		t.Errorf("third version: %+v, %d files", st, s.files(t))
	}
	// half a set is no version to go back to
	_, x := fixture(t, "good-extra-1-1.noarch")
	c, _ = s.take(t, "good-1-1.noarch")
	st = &state.AddonState{Current: []state.Copy{c}, LastFine: "1-1"}
	s.Rotate("good", st, []rpmq.Pkg{two, x})
	if st.Previous != nil {
		t.Errorf("half a set: %+v", st)
	}
}

func TestRotateSwapsWhenThePreviousVersionIsInstalled(t *testing.T) {
	s := open(t)
	c1, one := s.take(t, "good-1-1.noarch")
	c2, _ := s.take(t, "good-2-1.noarch")
	st := &state.AddonState{Current: []state.Copy{c2}, Previous: []state.Copy{c1}}
	s.Rotate("good", st, []rpmq.Pkg{one})
	if !reflect.DeepEqual(st.Current, []state.Copy{c1}) || !reflect.DeepEqual(st.Previous, []state.Copy{c2}) || s.files(t) != 2 {
		t.Errorf("%+v", st)
	}
}

func TestRotateForgetsAPackageThatIsGone(t *testing.T) {
	s := open(t)
	c, one := s.take(t, "good-1-1.noarch")
	e, _ := s.take(t, "good-extra-1-1.noarch")
	st := &state.AddonState{Current: []state.Copy{c, e}}
	s.Rotate("good", st, []rpmq.Pkg{one})
	if !reflect.DeepEqual(st.Current, []state.Copy{c}) || s.files(t) != 1 {
		t.Errorf("%+v", st)
	}
}

func TestTrimDropsOldestPreviousFirst(t *testing.T) {
	s := open(t)
	put := func(id string, saved int64) []state.Copy {
		must(t, os.MkdirAll(s.Root+"/packages/"+id, 0700))
		f := "f" + string(rune('0'+saved))
		must(t, os.WriteFile(filepath.Join(s.Root, "packages", id, f), make([]byte, 100), 0600))
		return []state.Copy{{Name: id, File: f, Saved: saved}}
	}
	all := map[string]*state.AddonState{
		"a": {Current: put("a", 1), Previous: put("a", 3)},
		"b": {Current: put("b", 1), Previous: put("b", 2)},
	}
	s.Cap = 400
	if n := s.Trim(all); n != 400 || all["a"].Previous == nil || all["b"].Previous == nil {
		t.Errorf("under the cap: %d", n)
	}
	s.Cap = 350
	if n := s.Trim(all); n != 300 || all["a"].Previous == nil || all["b"].Previous != nil || s.files(t) != 3 {
		t.Errorf("oldest first: %d %+v %+v", n, all["a"], all["b"])
	}
	s.Cap = 10
	if n := s.Trim(all); n != 200 || all["a"].Current == nil || all["b"].Current == nil || s.files(t) != 2 {
		t.Errorf("never an installed version: %d", n)
	}
}

func TestAsideAndReturnRoundTrip(t *testing.T) {
	s, d := open(t), t.TempDir()
	f := filepath.Join(d, "50%2F x.conf")
	must(t, os.WriteFile(f, []byte("hello"), 0600))
	must(t, os.Chmod(f, 0640))
	must(t, s.Aside("a", f))
	if exists(f) || !reflect.DeepEqual(s.AsideList("a"), []string{f}) || len(s.AsideList("b")) != 0 {
		t.Errorf("aside: %v", s.AsideList("a"))
	}
	must(t, s.Return("a", f))
	b, err := os.ReadFile(f)
	must(t, err)
	if st, _ := os.Stat(f); string(b) != "hello" || st.Mode().Perm() != 0640 || len(s.AsideList("a")) != 0 {
		t.Errorf("%q %v %v", b, st.Mode(), s.AsideList("a"))
	}
	// an update brought a new one meanwhile: that one stays
	must(t, s.Aside("a", f))
	must(t, os.WriteFile(f, []byte("newer"), 0644))
	must(t, s.Return("a", f))
	if b, _ := os.ReadFile(f); string(b) != "newer" || len(s.AsideList("a")) != 0 {
		t.Errorf("%q", b)
	}
	must(t, os.Symlink(f, f+"l"))
	if s.Aside("a", f+"l") == nil || s.Aside("a", d) == nil || s.Aside("a", "rel") == nil || s.Aside("a", f+"none") == nil {
		t.Error("only plain files are moved")
	}
}

func TestAsideAcrossFileSystems(t *testing.T) {
	if st, err := os.Stat("/dev/shm"); err != nil || !st.IsDir() {
		t.Skip("no second file system")
	}
	d, err := os.MkdirTemp("/dev/shm", "aside")
	must(t, err)
	defer os.RemoveAll(d)
	s, f := open(t), filepath.Join(d, "x")
	must(t, os.WriteFile(f, []byte("hello"), 0600))
	must(t, os.Chmod(f, 0644))
	must(t, s.Aside("a", f))
	if exists(f) {
		t.Error("still there")
	}
	must(t, s.Return("a", f))
	if st, err := os.Stat(f); err != nil || st.Mode().Perm() != 0644 || st.Size() != 5 {
		t.Error(st, err)
	}
}

func TestScanIncomingAdoptsOnlyMatches(t *testing.T) {
	s := open(t)
	_, one := fixture(t, "good-1-1.noarch")
	_, extra := fixture(t, "good-extra-1-1.noarch")
	in := s.Root + "/incoming/"
	drop := func(file, as string) {
		b, err := os.ReadFile(fixtures + file + ".rpm")
		must(t, err)
		must(t, os.WriteFile(in+as, b, 0644))
	}
	drop("good-1-1.noarch", "any name")
	drop("stranger-1-1.noarch", "stranger.rpm")
	drop("good-2-1.noarch", "good-2.rpm")
	must(t, os.WriteFile(in+"half", []byte("being copied"), 0644))
	must(t, os.WriteFile(in+"old", []byte("rubbish"), 0644))
	past := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(in+"old", past, past))
	must(t, os.Symlink("/etc/passwd", in+"link"))
	must(t, os.Mkdir(in+"folder", 0755))
	got := s.ScanIncoming(map[string]rpmq.Pkg{"good/good": one, "good/good-extra": extra})
	if len(got) != 1 || got["good/good"].Header != one.HeaderSHA256 || !s.Have("good", []state.Copy{got["good/good"]}) {
		t.Errorf("%+v", got)
	}
	left, _ := filepath.Glob(in + "*")
	if !reflect.DeepEqual(left, []string{in + "folder", in + "half"}) || !exists("/etc/passwd") {
		t.Errorf("left: %v", left)
	}
}

func TestForgetAndCleanTemp(t *testing.T) {
	s := open(t)
	s.take(t, "good-1-1.noarch")
	s.tempWith(t, []byte("x"))
	s.CleanTemp()
	if l, _ := filepath.Glob(s.Root + "/tmp/*"); len(l) != 0 || s.files(t) != 1 {
		t.Errorf("%v", l)
	}
	must(t, s.Forget("good"))
	if s.files(t) != 0 {
		t.Error("still there")
	}
	if s.Forget("../tmp") == nil || s.Forget("") == nil {
		t.Error("an odd name")
	}
}

func TestFreeSpace(t *testing.T) {
	s := open(t)
	if n, err := s.Free(s.Root); err != nil || n <= 0 {
		t.Error(n, err)
	}
}
