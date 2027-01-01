// Package fetch gets one file of one release from GitHub: the package that is
// installed here, to keep a copy of it. What it returns is still only a
// download; the store decides whether it is that package.
package fetch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Asset is a file of a release.
type Asset struct {
	URL    string
	Size   int64
	SHA256 string
}

// Client asks GitHub, without any account.
type Client struct {
	HTTP             *http.Client
	API, Web         string
	Hosts            []string // where a download may be sent on to
	MaxAsset, MaxAPI int64
}

var (
	ErrNotThere = errors.New("there is no such file")
	ErrNoDigest = errors.New("there is no digest to check it with")
	ErrTooBig   = errors.New("it is larger than it may be")
	ErrDigest   = errors.New("it is not the file its digest was made for")
)

const maxRedirects = 5

var (
	repoRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	versionRe = regexp.MustCompile(`^[A-Za-z0-9._+~-]+$`)
	digestRe  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// New returns a Client for the real service.
func New(hosts []string) Client {
	return Client{
		HTTP: &http.Client{Timeout: 10 * time.Minute, Transport: &http.Transport{
			TLSHandshakeTimeout: 20 * time.Second, ResponseHeaderTimeout: 30 * time.Second, ForceAttemptHTTP2: true}},
		API: "https://api.github.com", Web: "https://github.com", Hosts: hosts,
		MaxAsset: 200 << 20, MaxAPI: 2 << 20,
	}
}

// get asks for an address and follows it only over HTTPS and to these hosts.
func (c Client) get(ctx context.Context, addr, accept string, hosts []string) (*http.Response, error) {
	allowed := func(u *url.URL) error {
		if u.Scheme != "https" || u.User != nil || !slices.Contains(hosts, u.Host) {
			return fmt.Errorf("%s is not an allowed place", u.Host)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, err
	}
	if err := allowed(req.URL); err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "sfdoctor")
	h := *c.HTTP
	h.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) > maxRedirects {
			return errors.New("sent on too often")
		}
		return allowed(r.URL)
	}
	res, err := h.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		if res.StatusCode == http.StatusNotFound {
			return nil, ErrNotThere
		}
		return nil, fmt.Errorf("the service answered %d", res.StatusCode)
	}
	return res, nil
}

func (c Client) small(ctx context.Context, addr, accept string, hosts []string, max int64) ([]byte, error) {
	res, err := c.get(ctx, addr, accept, hosts)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err == nil && int64(len(b)) > max {
		err = ErrTooBig
	}
	return b, err
}

// Find looks a file up in the release of a version.
func (c Client) Find(ctx context.Context, repo, version, file string) (Asset, error) {
	owner, name, _ := strings.Cut(repo, "/")
	if !repoRe.MatchString(repo) || strings.Trim(owner, ".") == "" || strings.Trim(name, ".") == "" ||
		!versionRe.MatchString(version) || file == "" || path.Base(file) != file {
		return Asset{}, fmt.Errorf("odd request for %q %q %q", repo, version, file)
	}
	api, err := url.Parse(c.API)
	if err != nil {
		return Asset{}, err
	}
	b, err := c.small(ctx, c.API+"/repos/"+repo+"/releases/tags/v"+url.PathEscape(version),
		"application/vnd.github+json", []string{api.Host}, c.MaxAPI)
	if err != nil {
		return Asset{}, err
	}
	var rel struct {
		Assets []struct {
			Name   string `json:"name"`
			Size   int64  `json:"size"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(b, &rel); err != nil {
		return Asset{}, err
	}
	// an asset counts only at the address a release of this repository has
	ours := func(addr string) bool {
		rest, ok := strings.CutPrefix(addr, c.Web+"/"+repo+"/releases/download/")
		return ok && !strings.Contains(rest, "..")
	}
	var a Asset
	sums := ""
	for _, x := range rel.Assets {
		switch {
		case x.Name == file && a.URL == "":
			if !ours(x.URL) {
				return Asset{}, fmt.Errorf("%s: odd address", file)
			}
			a = Asset{URL: x.URL, Size: x.Size}
			if d, ok := strings.CutPrefix(x.Digest, "sha256:"); ok && digestRe.MatchString(d) {
				a.SHA256 = d
			}
		case x.Name == file+".sha256" && ours(x.URL):
			sums = x.URL
		}
	}
	if a.URL == "" {
		return Asset{}, ErrNotThere
	}
	if a.Size <= 0 || a.Size > c.MaxAsset {
		return Asset{}, ErrTooBig
	}
	if a.SHA256 == "" && sums != "" {
		b, err := c.small(ctx, sums, "*/*", c.Hosts, 4096)
		if err != nil {
			return Asset{}, err
		}
		if f := strings.Fields(string(b)); len(f) > 0 && digestRe.MatchString(f[0]) {
			a.SHA256 = f[0]
		}
	}
	if a.SHA256 == "" {
		return Asset{}, ErrNoDigest
	}
	return a, nil
}

// Download writes the file to dst and compares it with its digest.
func (c Client) Download(ctx context.Context, a Asset, dst *os.File) error {
	if !digestRe.MatchString(a.SHA256) {
		return ErrNoDigest
	}
	if a.Size <= 0 || a.Size > c.MaxAsset {
		return ErrTooBig
	}
	res, err := c.get(ctx, a.URL, "application/octet-stream", c.Hosts)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(res.Body, a.Size+1))
	if err != nil {
		return err
	}
	if n > a.Size {
		return ErrTooBig
	}
	if n < a.Size || hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return ErrDigest
	}
	return nil
}
