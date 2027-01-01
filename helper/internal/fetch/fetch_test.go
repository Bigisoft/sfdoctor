package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const name = "a-1-1.noarch.rpm"

var ctx = context.Background()

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// github stands in for the service and for the hosts it sends downloads to.
type github struct {
	*httptest.Server
	c     Client
	pages map[string]http.HandlerFunc
	asked []string
}

func newGithub(t *testing.T) *github {
	g := &github{pages: map[string]http.HandlerFunc{}}
	g.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.asked = append(g.asked, r.URL.Path)
		if p, ok := g.pages[r.URL.Path]; ok {
			p(w, r)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(g.Close)
	g.c = New([]string{strings.TrimPrefix(g.URL, "https://")})
	g.c.HTTP.Transport = g.Client().Transport
	g.c.API, g.c.Web = g.URL+"/api", g.URL
	return g
}

func (g *github) text(path, text string) {
	g.pages[path] = func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, text) }
}

func (g *github) release(assets ...string) {
	g.text("/api/repos/me/a/releases/tags/v1", `{"tag_name":"v1","assets":[`+strings.Join(assets, ",")+`]}`)
}

func (g *github) asset(file, extra string) string {
	return fmt.Sprintf(`{"name":%q,"size":5,"browser_download_url":"%s/me/a/releases/download/v1/%s"%s}`, file, g.URL, file, extra)
}

func want(t *testing.T, what string, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Errorf("%s: %v, want %v", what, err, target)
	}
}

func TestNewIsStrict(t *testing.T) {
	c := New([]string{"x"})
	if c.API != "https://api.github.com" || c.Web != "https://github.com" || c.MaxAsset != 200<<20 || c.MaxAPI != 2<<20 || c.HTTP.Timeout == 0 {
		t.Errorf("%+v", c)
	}
	if c.HTTP.Transport.(*http.Transport).Proxy != nil {
		t.Error("the environment can set a proxy")
	}
}

func TestFindExactNameOnly(t *testing.T) {
	g := newGithub(t)
	d := `,"digest":"sha256:` + sum("hello") + `"`
	g.release(g.asset("x-"+name, d), g.asset(name+".sha256", d), g.asset(name, d), g.asset("a-1-2.noarch.rpm", d))
	a, err := g.c.Find(ctx, "me/a", "1", name)
	if err != nil || a.URL != g.URL+"/me/a/releases/download/v1/"+name || a.Size != 5 || a.SHA256 != sum("hello") {
		t.Errorf("%+v %v", a, err)
	}
	_, err = g.c.Find(ctx, "me/a", "1", "b-1-1.noarch.rpm")
	want(t, "another file", err, ErrNotThere)
	_, err = g.c.Find(ctx, "me/a", "2", name)
	want(t, "another version", err, ErrNotThere)
}

func TestFindRefusesOddArguments(t *testing.T) {
	g := newGithub(t)
	for _, c := range [][3]string{{"me/a/b", "1", name}, {"../x", "1", name}, {"me/..", "1", name}, {"me/a", "1/../..", name}, {"me/a", "", name}, {"me/a", "1", ""}, {"me/a", "1?x", name}} {
		if _, err := g.c.Find(ctx, c[0], c[1], c[2]); err == nil {
			t.Errorf("%v", c)
		}
	}
	if len(g.asked) != 0 {
		t.Errorf("asked %v", g.asked)
	}
}

func TestFindDigestFromApiThenFromFile(t *testing.T) {
	g := newGithub(t)
	g.release(g.asset(name, `,"digest":null`), g.asset(name+".sha256", ""))
	g.text("/me/a/releases/download/v1/"+name+".sha256", sum("hello")+"  "+name+"\n")
	a, err := g.c.Find(ctx, "me/a", "1", name)
	if err != nil || a.SHA256 != sum("hello") {
		t.Errorf("from the file: %+v %v", a, err)
	}
	g.release(g.asset(name, `,"digest":"sha256:`+sum("api")+`"`), g.asset(name+".sha256", ""))
	if a, err = g.c.Find(ctx, "me/a", "1", name); err != nil || a.SHA256 != sum("api") {
		t.Errorf("from the answer: %+v %v", a, err)
	}
}

func TestFindNoDigest(t *testing.T) {
	g := newGithub(t)
	g.release(g.asset(name, ""))
	_, err := g.c.Find(ctx, "me/a", "1", name)
	want(t, "none", err, ErrNoDigest)
	g.release(g.asset(name, `,"digest":"md5:abc"`), g.asset(name+".sha256", ""))
	g.text("/me/a/releases/download/v1/"+name+".sha256", "not a digest\n")
	_, err = g.c.Find(ctx, "me/a", "1", name)
	want(t, "unusable", err, ErrNoDigest)
}

func TestFindRejectsForeignURL(t *testing.T) {
	g := newGithub(t)
	d := `,"digest":"sha256:` + sum("hello") + `"`
	for _, u := range []string{"https://evil.example/me/a/releases/download/v1/" + name, g.URL + "/me/b/releases/download/v1/" + name,
		g.URL + "/me/a/releases/download/../../../b/" + name, "http://x/" + name, g.URL + ".evil.example/me/a/releases/download/v1/" + name} {
		g.release(fmt.Sprintf(`{"name":%q,"size":5,"browser_download_url":%q%s}`, name, u, d))
		if a, err := g.c.Find(ctx, "me/a", "1", name); err == nil {
			t.Errorf("%s: %+v", u, a)
		}
	}
}

func TestFindRejectsLargeAssets(t *testing.T) {
	g := newGithub(t)
	g.c.MaxAsset = 4
	g.release(g.asset(name, `,"digest":"sha256:`+sum("hello")+`"`))
	_, err := g.c.Find(ctx, "me/a", "1", name)
	want(t, "size", err, ErrTooBig)
}

func TestApiAnswerIsCapped(t *testing.T) {
	g := newGithub(t)
	g.c.MaxAPI = 100
	g.text("/api/repos/me/a/releases/tags/v1", `{"assets":[]`+strings.Repeat(" ", 200)+`}`)
	_, err := g.c.Find(ctx, "me/a", "1", name)
	want(t, "long answer", err, ErrTooBig)
}

func (g *github) download(t *testing.T, a Asset) (string, error) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "f"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = g.c.Download(ctx, a, f)
	b, _ := os.ReadFile(f.Name())
	return string(b), err
}

func TestDownloadChecksDigest(t *testing.T) {
	g := newGithub(t)
	g.text("/f", "hello")
	if s, err := g.download(t, Asset{g.URL + "/f", 5, sum("hello")}); err != nil || s != "hello" {
		t.Errorf("%q %v", s, err)
	}
	_, err := g.download(t, Asset{g.URL + "/f", 5, sum("other")})
	want(t, "digest", err, ErrDigest)
	_, err = g.download(t, Asset{g.URL + "/f", 9, sum("hello")})
	want(t, "shorter than said", err, ErrDigest)
	_, err = g.download(t, Asset{g.URL + "/f", 5, ""})
	want(t, "no digest", err, ErrNoDigest)
	_, err = g.download(t, Asset{g.URL + "/none", 5, sum("hello")})
	want(t, "gone", err, ErrNotThere)
}

func TestDownloadStopsAtDeclaredSize(t *testing.T) {
	g := newGithub(t)
	g.text("/f", strings.Repeat("x", 1<<20))
	s, err := g.download(t, Asset{g.URL + "/f", 5, sum("xxxxx")})
	want(t, "more than said", err, ErrTooBig)
	if len(s) > 6 {
		t.Errorf("%d bytes written", len(s))
	}
}

func TestDownloadFollowsToAllowedHosts(t *testing.T) {
	g := newGithub(t)
	g.text("/to", "hello")
	g.pages["/f"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, g.URL+"/to", 302) }
	if s, err := g.download(t, Asset{g.URL + "/f", 5, sum("hello")}); err != nil || s != "hello" {
		t.Errorf("%q %v", s, err)
	}
	g.pages["/loop"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, g.URL+"/loop", 302) }
	g.asked = nil
	if _, err := g.download(t, Asset{g.URL + "/loop", 5, sum("hello")}); err == nil || len(g.asked) > 6 {
		t.Errorf("%v after %d", err, len(g.asked))
	}
}

func TestDownloadRejectsRedirectToOtherHost(t *testing.T) {
	g, other := newGithub(t), newGithub(t)
	other.text("/f", "hello")
	g.pages["/f"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL+"/f", 302) }
	if _, err := g.download(t, Asset{g.URL + "/f", 5, sum("hello")}); err == nil || len(other.asked) != 0 {
		t.Errorf("%v, asked %v", err, other.asked)
	}
	if _, err := g.download(t, Asset{other.URL + "/f", 5, sum("hello")}); err == nil || len(other.asked) != 0 {
		t.Errorf("first address: %v", err)
	}
}

func TestDownloadRejectsPlainHTTP(t *testing.T) {
	g := newGithub(t)
	asked := false
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked = true; fmt.Fprint(w, "hello") }))
	defer plain.Close()
	g.c.Hosts = append(g.c.Hosts, strings.TrimPrefix(plain.URL, "http://"))
	g.pages["/f"] = func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, plain.URL, 302) }
	for _, u := range []string{g.URL + "/f", plain.URL} {
		if _, err := g.download(t, Asset{u, 5, sum("hello")}); err == nil || asked {
			t.Errorf("%s: %v", u, err)
		}
	}
}
