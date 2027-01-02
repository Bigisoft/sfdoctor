// Package store keeps copies of the add-ons' package files, and files that are
// set aside while an add-on is switched off, in a folder only root can enter.
// A file gets in only when it is identical to the package that is installed.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"sfdoctor/internal/addon"
	"sfdoctor/internal/rpmfile"
	"sfdoctor/internal/rpmq"
	"sfdoctor/internal/state"
)

// Store is the folder.
type Store struct {
	Root string
	Cap  int64 // previous versions go when all files together are larger
	Free func(path string) (int64, error)
}

const (
	defaultCap = 500 << 20
	settle     = time.Minute // a file being copied into incoming/ gets this long
)

// Open checks the folder, and makes it and what belongs in it when create is
// set. It is used only when it is a real folder of uid that nobody else can
// enter.
func Open(root string, create bool, uid uint32) (*Store, error) {
	if create {
		if err := os.Mkdir(root, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, errors.New("the folder cannot be made")
		}
	}
	if err := private(root, uid); err != nil {
		return nil, err
	}
	for _, d := range []string{"packages", "tmp", "incoming", "aside"} {
		p := filepath.Join(root, d)
		if create {
			if err := os.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, errors.New("a folder in it cannot be made")
			}
		}
		if st, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) && !create {
			continue // nothing is saved there, and nothing will be
		} else if err != nil || !st.IsDir() {
			return nil, fmt.Errorf("%s in it is not a folder", d)
		}
	}
	return &Store{Root: root, Cap: defaultCap, Free: free}, nil
}

func private(p string, uid uint32) error {
	st, err := os.Lstat(p)
	switch {
	case err != nil:
		return errors.New("the folder is not there")
	case !st.IsDir():
		return errors.New("it is not a folder")
	case st.Sys().(*syscall.Stat_t).Uid != uid:
		return errors.New("the folder does not belong to root")
	case st.Mode().Perm() != 0700:
		return errors.New("others can enter the folder")
	}
	return nil
}

func free(p string) (int64, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(p, &s); err != nil {
		return 0, err
	}
	return int64(s.Bavail) * int64(s.Bsize), nil
}

func (s *Store) dir(id string) string { return filepath.Join(s.Root, "packages", id) }

// Temp makes a new file for a download.
func (s *Store) Temp() (*os.File, error) {
	return os.CreateTemp(filepath.Join(s.Root, "tmp"), "new-")
}

// CleanTemp removes what an interruption left.
func (s *Store) CleanTemp() {
	l, _ := filepath.Glob(filepath.Join(s.Root, "tmp", "*"))
	for _, f := range l {
		_ = os.RemoveAll(f)
	}
}

func digest(p rpmq.Pkg) string {
	if p.HeaderSHA256 != "" {
		return p.HeaderSHA256
	}
	return p.HeaderSHA1
}

// Adopt takes a file from the temporary folder in when it is the installed
// package p of the add-on id, and removes it otherwise.
func (s *Store) Adopt(tmpPath, id string, p rpmq.Pkg) (state.Copy, error) {
	c, err := s.adopt(tmpPath, id, p)
	if err != nil {
		_ = os.Remove(tmpPath)
	}
	return c, err
}

func (s *Store) adopt(tmpPath, id string, p rpmq.Pkg) (state.Copy, error) {
	if !addon.ValidID(id) {
		return state.Copy{}, fmt.Errorf("%q is not an add-on", id)
	}
	i, err := rpmfile.Read(tmpPath)
	if err != nil {
		return state.Copy{}, err
	}
	if !rpmfile.Matches(i, p) {
		return state.Copy{}, errors.New("it is not the installed package")
	}
	sum, err := hashFile(tmpPath)
	if err != nil {
		return state.Copy{}, err
	}
	c := state.Copy{Name: p.Name, File: digest(p)[:12] + "-" + p.FileName(), SHA256: sum, Header: digest(p),
		Version: p.Version, Release: p.Release, Saved: time.Now().Unix()}
	if filepath.Base(c.File) != c.File {
		return state.Copy{}, fmt.Errorf("odd name %q", c.File)
	}
	if err := os.MkdirAll(s.dir(id), 0700); err != nil {
		return state.Copy{}, err
	}
	if err := errors.Join(os.Chmod(tmpPath, 0600), syncPath(tmpPath)); err != nil {
		return state.Copy{}, err
	}
	if err := os.Rename(tmpPath, filepath.Join(s.dir(id), c.File)); err != nil {
		return state.Copy{}, err
	}
	return c, syncPath(s.dir(id))
}

// ScanIncoming looks at the files the phone's owner put into incoming/. want
// maps "<add-on>/<package>" to what is installed. What fits is taken in; the
// rest is removed, as nothing else can become of it.
func (s *Store) ScanIncoming(want map[string]rpmq.Pkg) map[string]state.Copy {
	got := map[string]state.Copy{}
	dir := filepath.Join(s.Root, "incoming")
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		p := filepath.Join(dir, e.Name())
		st, err := os.Lstat(p)
		if err != nil || st.IsDir() {
			continue
		}
		i, err := rpmfile.Read(p)
		if err != nil {
			if !st.Mode().IsRegular() || time.Since(st.ModTime()) > settle {
				_ = os.Remove(p)
			}
			continue
		}
		for key, w := range want {
			if !rpmfile.Matches(i, w) {
				continue
			}
			id, _, _ := strings.Cut(key, "/")
			if c, err := s.Adopt(p, id, w); err == nil {
				got[key] = c
			}
			break
		}
		_ = os.Remove(p) // gone already when it was taken in
	}
	return got
}

// Complete says whether a set has a copy for every package of an add-on. Half
// a set is never installed.
func Complete(members []rpmq.Pkg, cs []state.Copy) bool {
	return len(members) > 0 && !slices.ContainsFunc(members, func(p rpmq.Pkg) bool { return find(cs, p.Name) == nil })
}

// Installed says whether a complete set holds exactly what is installed.
func Installed(members []rpmq.Pkg, cs []state.Copy) bool {
	return Complete(members, cs) && !changed(members, cs)
}

func changed(members []rpmq.Pkg, cs []state.Copy) bool {
	return slices.ContainsFunc(members, func(p rpmq.Pkg) bool {
		c := find(cs, p.Name)
		return c != nil && c.Header != digest(p)
	})
}

func find(cs []state.Copy, name string) *state.Copy {
	for i := range cs {
		if cs[i].Name == name {
			return &cs[i]
		}
	}
	return nil
}

func (s *Store) path(id string, c state.Copy) (string, error) {
	if !addon.ValidID(id) || c.File == "" || filepath.Base(c.File) != c.File {
		return "", fmt.Errorf("%q is not a saved file", c.File)
	}
	p := filepath.Join(s.dir(id), c.File)
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file", c.File)
	}
	return p, nil
}

// Have says whether the files of a set are there, without reading them.
func (s *Store) Have(id string, cs []state.Copy) bool {
	return len(cs) > 0 && !slices.ContainsFunc(cs, func(c state.Copy) bool { _, err := s.path(id, c); return err != nil })
}

// Paths returns the files of a set after reading each once more: one that is
// not what was saved makes the whole set unusable.
func (s *Store) Paths(id string, cs []state.Copy) ([]string, error) {
	if len(cs) == 0 {
		return nil, errors.New("nothing is saved")
	}
	var l []string
	for _, c := range cs {
		p, err := s.path(id, c)
		if err != nil {
			return nil, err
		}
		sum, err := hashFile(p)
		if err != nil {
			return nil, err
		}
		if sum != c.SHA256 {
			return nil, fmt.Errorf("%s has changed", c.File)
		}
		l = append(l, p)
	}
	return l, nil
}

// Rotate follows a change of the installed version. The copies of the old one
// become the previous version, but only when it was seen fine and is complete.
func (s *Store) Rotate(id string, st *state.AddonState, members []rpmq.Pkg) {
	defer s.sweep(id, st)
	st.Current = slices.DeleteFunc(st.Current, func(c state.Copy) bool {
		return !slices.ContainsFunc(members, func(p rpmq.Pkg) bool { return p.Name == c.Name })
	})
	if len(st.Current) == 0 {
		st.Current = nil
	}
	back := Installed(members, st.Previous)
	if !changed(members, st.Current) && (st.Current != nil || !back) {
		return
	}
	old := st.Current
	switch main := find(old, id); {
	case back:
		st.Current, st.Previous = st.Previous, old
	case main != nil && st.LastFine == main.VerRel() && Complete(members, old) && s.Have(id, old):
		st.Current, st.Previous = nil, old
	default:
		st.Current = nil
	}
	st.NoCopy, st.LastFetchTry = "", 0
}

// sweep removes the files of an add-on that neither set names.
func (s *Store) sweep(id string, st *state.AddonState) {
	if !addon.ValidID(id) {
		return
	}
	es, _ := os.ReadDir(s.dir(id))
	for _, e := range es {
		named := func(c state.Copy) bool { return c.File == e.Name() }
		if !slices.ContainsFunc(st.Current, named) && !slices.ContainsFunc(st.Previous, named) {
			_ = os.RemoveAll(filepath.Join(s.dir(id), e.Name()))
		}
	}
}

// Trim drops previous versions, the oldest first, until all files together
// are below the cap. It returns their size.
func (s *Store) Trim(all map[string]*state.AddonState) int64 {
	for {
		var total int64
		l, _ := filepath.Glob(filepath.Join(s.Root, "packages", "*", "*"))
		for _, f := range l {
			if st, err := os.Lstat(f); err == nil {
				total += st.Size()
			}
		}
		oldest := ""
		for id, a := range all {
			if len(a.Previous) > 0 && (oldest == "" || a.Previous[0].Saved < all[oldest].Previous[0].Saved ||
				(a.Previous[0].Saved == all[oldest].Previous[0].Saved && id < oldest)) {
				oldest = id
			}
		}
		if total <= s.Cap || oldest == "" {
			return total
		}
		all[oldest].Previous = nil
		s.sweep(oldest, all[oldest])
	}
}

// Forget removes everything kept for an add-on.
func (s *Store) Forget(id string) error {
	if !addon.ValidID(id) {
		return fmt.Errorf("%q is not an add-on", id)
	}
	return errors.Join(os.RemoveAll(s.dir(id)), os.RemoveAll(filepath.Join(s.Root, "aside", id)))
}

var (
	pack   = strings.NewReplacer("%", "%25", "/", "%2F")
	unpack = strings.NewReplacer("%25", "%", "%2F", "/")
)

func (s *Store) asidePath(id, path string) (string, error) {
	if !addon.ValidID(id) || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", fmt.Errorf("%q cannot be set aside", path)
	}
	return filepath.Join(s.Root, "aside", id, pack.Replace(path)), nil
}

// Aside moves a file of an add-on out of the way.
func (s *Store) Aside(id, path string) error {
	to, err := s.asidePath(id, path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	return move(path, to)
}

// Return moves it back. When something else is there by now, an update
// brought a newer one, and the old one is dropped.
func (s *Store) Return(id, path string) error {
	from, err := s.asidePath(id, path)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(path); err == nil {
		return os.Remove(from)
	}
	return move(from, path)
}

// AsideList names the files that are set aside for an add-on.
func (s *Store) AsideList(id string) []string {
	if !addon.ValidID(id) {
		return nil
	}
	es, _ := os.ReadDir(filepath.Join(s.Root, "aside", id))
	var l []string
	for _, e := range es {
		if p := unpack.Replace(e.Name()); filepath.IsAbs(p) { // not a half-made copy
			l = append(l, p)
		}
	}
	slices.Sort(l)
	return l
}

// move renames a file, or copies it with owner and mode when the other place
// is on another file system. The old one goes only when the new one is safe.
func move(from, to string) error {
	st, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a plain file", from)
	}
	err = os.Rename(from, to)
	if !errors.Is(err, syscall.EXDEV) {
		return errors.Join(err, syncPath(filepath.Dir(to)))
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(to), ".move-")
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	own := st.Sys().(*syscall.Stat_t)
	err = errors.Join(err, out.Chown(int(own.Uid), int(own.Gid)), out.Chmod(st.Mode().Perm()), out.Sync(), out.Close())
	if err == nil {
		err = os.Rename(out.Name(), to)
	}
	if err != nil {
		_ = os.Remove(out.Name())
		return err
	}
	return errors.Join(syncPath(filepath.Dir(to)), os.Remove(from))
}

func syncPath(p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func hashFile(p string) (string, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
