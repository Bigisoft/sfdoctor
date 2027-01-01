package rpmq

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sfdoctor/internal/run"
)

var ctx = context.Background()

func TestParseVerifyRules(t *testing.T) {
	for _, c := range []struct {
		line string
		want []Finding
	}{
		{"missing     /usr/bin/x", []Finding{{Path: "/usr/bin/x", Missing: true}}},
		{"S.5....T.    /usr/bin/x", []Finding{{Path: "/usr/bin/x", Content: true}}},
		{"....L....    /usr/lib64/a.so", []Finding{{Path: "/usr/lib64/a.so", Link: true}}},
		{".......T.    /usr/bin/x", nil},
		{"S......T.    /usr/bin/x", nil},
		{".M.......    /var/lib/x", nil},
		{"S.5....T.  c /etc/x.conf", nil},
		{"S.5....T.  g /run/x", nil},
		{"missing   c /etc/x.conf", nil},
		{"missing   g /var/lib/x/y", nil},
		{".M...UG..    /var/lib/x", nil},
		{"some other words", nil},
	} {
		if got := ParseVerify(c.line + "\n"); !reflect.DeepEqual(got.Files, c.want) || got.UnmetDeps != nil {
			t.Errorf("%q: %+v", c.line, got)
		}
	}
	got := ParseVerify("Unsatisfied dependencies for a-1-1.aarch64:\n\tlibfoo.so.1()(64bit) is needed by (installed) a-1-1.aarch64\n")
	if !reflect.DeepEqual(got.UnmetDeps, []string{"libfoo.so.1()(64bit)"}) || got.Files != nil {
		t.Errorf("dependencies: %+v", got)
	}
}

func TestParseVerifyRealOutputs(t *testing.T) {
	files, _ := filepath.Glob("../../testdata/verify/*.txt")
	if len(files) < 3 {
		t.Fatalf("outputs: %v", files)
	}
	for _, f := range files {
		in, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(strings.TrimSuffix(f, ".txt") + ".want")
		if err != nil {
			t.Fatal(err)
		}
		v, got := ParseVerify(string(in)), ""
		for _, x := range v.Files {
			what := map[bool]string{x.Missing: "missing", x.Content: "content", x.Link: "link"}[true]
			got += x.Path + " " + what + "\n"
		}
		for _, d := range v.UnmetDeps {
			got += "needs " + d + "\n"
		}
		if got != string(want) {
			t.Errorf("%s:\n%swant:\n%s", f, got, want)
		}
	}
}

const (
	lineA1 = "a|1|1|aarch64|a-1-1.src.rpm|aa|bb|100\n"
	lineA2 = "a|2|1|aarch64|a-2-1.src.rpm|cc|dd|200\n"
	lineL  = "a-lang|2|1|noarch|a-2-1.src.rpm|(none)|(none)|200\n"
)

func TestInstalledTwice(t *testing.T) {
	f := &run.Fake{}
	f.On([]string{"rpm", "-q"}, run.Result{Out: lineA1 + lineA2 + "package b is not installed\n", Exit: 1})
	m, err := (Q{f}).Installed(ctx, "a", "b")
	if err != nil || len(m["a"]) != 2 || len(m["b"]) != 0 {
		t.Fatalf("%+v %v", m, err)
	}
	want := Pkg{Name: "a", Version: "1", Release: "1", Arch: "aarch64", SourceRPM: "a-1-1.src.rpm",
		HeaderSHA256: "aa", HeaderSHA1: "bb", InstallTime: 100}
	if m["a"][0] != want || m["a"][0].FileName() != "a-1-1.aarch64.rpm" || m["a"][0].VerRel() != "1-1" {
		t.Errorf("%+v", m["a"][0])
	}
	if m, err = (Q{f}).Installed(ctx); err != nil || len(m) != 0 || len(f.Calls) != 1 {
		t.Errorf("no names, no question: %v %v %v", m, err, f.Calls)
	}
}

func TestInstalledSaysWhenRpmDoesNotAnswer(t *testing.T) {
	f := &run.Fake{}
	f.On([]string{"rpm"}, run.Result{Out: "error: cannot open Packages database\n", Exit: 1})
	if _, err := (Q{f}).Installed(ctx, "a"); err == nil {
		t.Error("a broken database is not the same as not installed")
	}
	if _, err := (Q{f}).All(ctx); err == nil {
		t.Error("nothing installed at all cannot be")
	}
	if _, err := (Q{f}).Verify(ctx, "a"); err == nil {
		t.Error("verify")
	}
	if _, err := (Q{f}).Owner(ctx, "/a"); err == nil {
		t.Error("owner")
	}
	if _, err := (Q{f}).Files(ctx, "a"); err == nil {
		t.Error("files")
	}
	f.On([]string{"rpm"}, run.Result{TimedOut: true, Exit: -1})
	if _, err := (Q{f}).Verify(ctx, "a"); err == nil {
		t.Error("verify that hangs")
	}
}

func TestGroupIsTheSameSourcePackage(t *testing.T) {
	f := &run.Fake{}
	f.On([]string{"rpm", "-qa"}, run.Result{Out: lineA2 + lineL + "gpg-pubkey|1|1|(none)|(none)|x|y|1\nz|1|1|noarch|(none)|x|y|1\n"})
	all, err := (Q{f}).All(ctx)
	if err != nil || len(all) != 4 {
		t.Fatalf("%v %v", all, err)
	}
	if g := Group(all, all[0]); len(g) != 2 || g[0].Name != "a" || g[1].Name != "a-lang" {
		t.Errorf("group: %+v", g)
	}
	if g := Group(all, all[3]); len(g) != 1 || g[0].Name != "z" {
		t.Errorf("packages without a source package are not one group: %+v", g)
	}
	if all[1].HeaderSHA256 != "" {
		t.Error("(none) is no digest")
	}
}

func TestOwnerAndFiles(t *testing.T) {
	f := &run.Fake{}
	f.On([]string{"rpm", "-qf"}, run.Result{Out: "file /x is not owned by any package\n", Exit: 1})
	if o, err := (Q{f}).Owner(ctx, "/x"); err != nil || o != "" {
		t.Errorf("%q %v", o, err)
	}
	f.On([]string{"rpm", "-qf"}, run.Result{Out: "a\n"})
	if o, err := (Q{f}).Owner(ctx, "/x"); err != nil || o != "a" {
		t.Errorf("%q %v", o, err)
	}
	if _, err := (Q{f}).Owner(ctx, "x"); err == nil {
		t.Error("a relative path")
	}
	f.On([]string{"rpm", "-ql"}, run.Result{Out: "/a\n/b c\n"})
	if l, err := (Q{f}).Files(ctx, "a"); err != nil || !reflect.DeepEqual(l, []string{"/a", "/b c"}) {
		t.Errorf("%q %v", l, err)
	}
	f.On([]string{"rpm", "-ql"}, run.Result{Out: "(contains no files)\n"})
	if l, err := (Q{f}).Files(ctx, "a"); err != nil || len(l) != 0 {
		t.Errorf("%q %v", l, err)
	}
}

// A list that breaks off is no list: what is missing from it is not gone.
func TestAllNeedsTheWholeList(t *testing.T) {
	line := "a|1|1|noarch|a.src.rpm|h|h|5\n"
	for _, c := range []struct {
		r  run.Result
		ok bool
	}{{run.Result{Out: line}, true}, {run.Result{Exit: 1, Out: line}, false}, {run.Result{Exit: -1, Out: line}, false}, {run.Result{}, false}} {
		f := &run.Fake{}
		f.On([]string{"rpm", "-qa"}, c.r)
		if l, err := (Q{f}).All(ctx); (err == nil) != c.ok || (len(l) == 1) != c.ok {
			t.Errorf("%+v: %v %v", c.r, l, err)
		}
	}
}

func TestInstallArguments(t *testing.T) {
	files := []string{"/s/a.rpm", "/s/b.rpm"}
	for _, c := range []struct {
		m    Mode
		test bool
		want string
	}{
		{GoBack, false, "rpm -U --oldpackage /s/a.rpm /s/b.rpm"},
		{GoBack, true, "rpm -U --oldpackage --test /s/a.rpm /s/b.rpm"},
		{Reinstall, false, "rpm -U --replacepkgs /s/a.rpm /s/b.rpm"},
		{Fresh, false, "rpm -U /s/a.rpm /s/b.rpm"},
		{Settle, false, "rpm -U --replacepkgs --oldpackage /s/a.rpm /s/b.rpm"},
		{Settle, true, "rpm -U --replacepkgs --oldpackage --test /s/a.rpm /s/b.rpm"},
	} {
		f := &run.Fake{}
		f.On([]string{"rpm"}, run.Result{})
		if _, err := (Q{f}).Install(ctx, files, c.m, c.test); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(f.Calls[0], " "); got != c.want || len(f.Calls) != 1 {
			t.Errorf("%q, want %q", got, c.want)
		}
		if (f.Cmds[0].Timeout == run.NoLimit) == c.test {
			t.Errorf("%s: time limit %v", c.want, f.Cmds[0].Timeout)
		}
	}
	f := &run.Fake{}
	for _, bad := range [][]string{nil, {"a.rpm"}, {"/s/a.rpm", "--nodeps"}, {"/s/a"}, {"/s/../a.rpm"}} {
		if _, err := (Q{f}).Install(ctx, bad, Fresh, false); err == nil || len(f.Calls) != 0 {
			t.Errorf("%q was given to rpm", bad)
		}
	}
}

func TestQueryFormatIsFixed(t *testing.T) {
	f := &run.Fake{}
	for _, bad := range []string{"%{NAME}", "a b", "-a", "", "a\nb", "a*", "/x"} {
		if _, err := (Q{f}).Installed(ctx, "a", bad); err == nil {
			t.Errorf("Installed(%q)", bad)
		}
		if _, err := (Q{f}).Files(ctx, bad); err == nil {
			t.Errorf("Files(%q)", bad)
		}
		if _, err := (Q{f}).Verify(ctx, bad); err == nil {
			t.Errorf("Verify(%q)", bad)
		}
	}
	if len(f.Calls) != 0 {
		t.Errorf("rpm ran: %v", f.Calls)
	}
}

func TestTestBuild(t *testing.T) {
	for v, want := range map[string]bool{"0.0.0": true, "0.0.0.202601010101": true, "0.0.01": false, "1.0.0": false, "10.0.0": false} {
		if got := (Pkg{Version: v}).TestBuild(); got != want {
			t.Errorf("%s: %v", v, got)
		}
	}
}
