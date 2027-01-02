package addon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sfdoctor/internal/desc"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/run"
)

type phone struct {
	t *testing.T
	d Dirs
	f *run.Fake
}

func newPhone(t *testing.T) phone {
	top := t.TempDir()
	p := phone{t, Dirs{Registry: top + "/reg", SelfPackage: "doctor",
		Desc: desc.Dirs{Own: top + "/own", Local: top + "/local", Builtin: top + "/builtin", Self: "doctor",
			Trust: func(path string) error { // what the real rule refuses, without the folders above
				st, err := os.Lstat(path)
				if err == nil && (!st.Mode().IsRegular() || st.Mode().Perm()&022 != 0) {
					err = os.ErrPermission
				}
				return err
			}}}, &run.Fake{}}
	for _, d := range []string{p.d.Registry, p.d.Desc.Own, p.d.Desc.Local, p.d.Desc.Builtin} {
		if err := os.Mkdir(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	p.f.On([]string{"rpm", "-qf"}, run.Result{Exit: 1, Out: "file x is not owned by any package"})
	return p
}

func (p phone) write(f, text string, mode os.FileMode) {
	p.t.Helper()
	if err := os.WriteFile(f, []byte(text), 0600); err != nil {
		p.t.Fatal(err)
	}
	if err := os.Chmod(f, mode); err != nil {
		p.t.Fatal(err)
	}
}

func (p phone) register(name, line string) {
	p.t.Helper()
	p.write(filepath.Join(p.d.Registry, name), line+"\n", 0644)
}

func pkg(name, source string) rpmq.Pkg {
	return rpmq.Pkg{Name: name, Version: "1", Release: "1", Arch: "noarch", SourceRPM: source, HeaderSHA256: "h" + name}
}

func (p phone) find(all ...rpmq.Pkg) []Addon {
	p.t.Helper()
	l, err := Discover(context.Background(), rpmq.Q{R: p.f}, p.d, all)
	if err != nil {
		p.t.Fatal(err)
	}
	return l
}

func ids(l []Addon) string {
	var s []string
	for _, a := range l {
		s = append(s, a.ID)
	}
	return strings.Join(s, " ")
}

func TestDiscoverFromRegistryAndDescriptions(t *testing.T) {
	p := newPhone(t)
	p.register("b", "b me/b Bee hive")
	p.register("a", "a me/a Ay")
	p.write(p.d.Desc.Local+"/c.json", `{"format":1,"package":"c","name":"Sea"}`, 0644)
	l := p.find(pkg("c", "c.src"), pkg("b", "b.src"), pkg("a", "a.src"), pkg("x", "x.src"))
	if ids(l) != "a b c" || l[1].Name != "Bee hive" || l[1].Repo != "me/b" || l[2].Repo != "" || l[2].Name != "Sea" ||
		l[2].Source != desc.Local || l[0].Main.Name != "a" || len(l[0].Members) != 1 {
		t.Fatalf("%+v", l)
	}
}

func TestDiscoverTakesTheDescribedName(t *testing.T) {
	p := newPhone(t)
	p.register("a", "a me/a a")
	p.write(p.d.Desc.Local+"/a.json", `{"format":1,"package":"a","name":"Ay"}`, 0644)
	if l := p.find(pkg("a", "a.src")); l[0].Name != "Ay" {
		t.Errorf("%+v", l)
	}
	p.write(p.d.Desc.Local+"/a.json", `{"format":1,"package":"a","nam":"Ay"}`, 0644)
	if l := p.find(pkg("a", "a.src")); l[0].Name != "a" || l[0].DescError == "" || l[0].Source != desc.None {
		t.Errorf("a broken description is told, and the rest goes on: %+v", l)
	}
}

func TestDiscoverSkipsNotInstalled(t *testing.T) {
	p := newPhone(t)
	p.register("a", "a me/a Ay")
	p.write(p.d.Desc.Builtin+"/c.json", `{"format":1,"package":"c","name":"Sea"}`, 0644)
	if l := p.find(pkg("x", "x.src"), pkg("c", "c.src")); len(l) != 0 {
		t.Errorf("a is not there, and a built-in description alone makes no add-on: %+v", l)
	}
}

func TestDiscoverLeavesSelfOut(t *testing.T) {
	p := newPhone(t)
	p.register("doctor", "doctor me/doctor Doctor")
	if l := p.find(pkg("doctor", "d.src")); len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

func TestDiscoverGroupsBySource(t *testing.T) {
	p := newPhone(t)
	p.register("kbd", "kbd me/kbd Keyboard")
	p.register("kbd-lang", "kbd-lang me/kbd Languages")
	p.register("a-first", "a-first me/kbd First")
	l := p.find(pkg("a-first", "kbd-1-1.src.rpm"), pkg("kbd-lang", "kbd-1-1.src.rpm"), pkg("kbd", "kbd-1-1.src.rpm"))
	if ids(l) != "kbd" || len(l[0].Members) != 3 || l[0].Main.Name != "kbd" {
		t.Fatalf("%+v", l)
	}
}

func TestDiscoverMarksAPackageListedTwice(t *testing.T) {
	p := newPhone(t)
	p.register("a", "a me/a Ay")
	old, now := pkg("a", "a-1.src"), pkg("a", "a-2.src")
	now.Version, now.InstallTime, old.InstallTime = "2", 5, 4
	l := p.find(now, old)
	if len(l) != 1 || !l[0].Twice || l[0].Main.Version != "2" || len(l[0].Members) != 1 {
		t.Fatalf("%+v", l)
	}
}

func TestRegistryLineRules(t *testing.T) {
	p := newPhone(t)
	all := []rpmq.Pkg{}
	for _, n := range []string{"link", "group", "repo", "other", "fields", "big", "Upper", "good"} {
		all = append(all, pkg(n, n+".src"))
	}
	p.write(filepath.Join(p.d.Registry, "..", "aside"), "link me/link Link\n", 0644)
	if err := os.Symlink(filepath.Join(p.d.Registry, "..", "aside"), filepath.Join(p.d.Registry, "link")); err != nil {
		t.Fatal(err)
	}
	p.write(filepath.Join(p.d.Registry, "group"), "group me/group Group\n", 0664)
	p.register("repo", "repo a/b/c Repo")
	p.register("other", "good me/good Good")
	p.register("fields", "fields me/fields")
	p.register("big", "big me/big "+strings.Repeat("x", 5000))
	p.register("Upper", "Upper me/upper Upper")
	p.register("good", "good me/good Good")
	p.register("absent-from-all", "absent-from-all me/good Good")
	if l := p.find(all...); ids(l) != "good" {
		t.Errorf("%s", ids(l))
	}
}

func TestNameIsMadeSafe(t *testing.T) {
	p := newPhone(t)
	p.register("a", "a me/a x\x07<b>"+strings.Repeat("\u00e9", 1800)+"\nsecond line")
	l := p.find(pkg("a", "a.src"))
	if n := []rune(l[0].Name); len(n) != 40 || strings.ContainsAny(l[0].Name, "\n\x07") || !strings.HasPrefix(l[0].Name, "x<b>") {
		t.Errorf("%q", l[0].Name)
	}
}

func TestValidID(t *testing.T) {
	for id, ok := range map[string]bool{"sfbar": true, "a+b.c_d-1": true, "": false, "../x": false, "a b": false,
		"A": false, "-a": false, strings.Repeat("a", 64): true, strings.Repeat("a", 65): false, "a\n": false} {
		if ValidID(id) != ok {
			t.Errorf("%q", id)
		}
	}
}
