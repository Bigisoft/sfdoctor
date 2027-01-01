// Package rpmfile reads a package file without rpm and proves that it is
// whole: the main header against the digest stored before it, the contents
// against the digest stored in the header. So nothing reaches rpm that was not
// looked at first.
package rpmfile

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"sfdoctor/internal/rpmq"
)

// Info is what a verified package file says it is.
type Info struct {
	Name, Version, Release, Arch string
	HeaderSHA256, HeaderSHA1     string
}

const (
	leadSize   = 96
	maxEntries = 4096
	maxData    = 32 << 20

	sigSHA1, sigSHA256                 = 269, 273
	tagName, tagVersion, tagRelease    = 1000, 1001, 1002
	tagArch                            = 1022
	tagPayloadDigest, tagPayloadDigAlg = 5092, 5093
	algSHA256                          = 8

	typeInt32, typeString, typeStringArray, typeI18NString = 4, 6, 8, 9
)

// Read verifies a package file and returns what it is. Any doubt is an error.
func Read(path string) (Info, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return Info{}, errors.New("not a regular file")
	}
	return read(f)
}

func read(src io.Reader) (Info, error) {
	r := bufio.NewReaderSize(src, 1<<16)
	lead := make([]byte, leadSize)
	if _, err := io.ReadFull(r, lead); err != nil || !bytes.HasPrefix(lead, []byte{0xed, 0xab, 0xee, 0xdb}) {
		return Info{}, errors.New("not a package file")
	}
	sig, err := readHeader(r)
	if err != nil {
		return Info{}, fmt.Errorf("signature header: %w", err)
	}
	if pad := (8 - len(sig.raw)%8) % 8; pad > 0 {
		if _, err := io.ReadFull(r, make([]byte, pad)); err != nil {
			return Info{}, errors.New("signature header: cut off")
		}
	}
	h, err := readHeader(r)
	if err != nil {
		return Info{}, fmt.Errorf("main header: %w", err)
	}
	s256, s1 := sha256.Sum256(h.raw), sha1.Sum(h.raw)
	i := Info{HeaderSHA256: hex.EncodeToString(s256[:]), HeaderSHA1: hex.EncodeToString(s1[:])}
	if want, ok := sig.text(sigSHA256); !ok || want != i.HeaderSHA256 {
		return Info{}, errors.New("the header is not the one its digest was made for")
	}
	if want, ok := sig.text(sigSHA1); ok && want != i.HeaderSHA1 {
		return Info{}, errors.New("the header is not the one its older digest was made for")
	}
	for _, f := range []struct {
		tag uint32
		to  *string
	}{{tagName, &i.Name}, {tagVersion, &i.Version}, {tagRelease, &i.Release}, {tagArch, &i.Arch}} {
		var ok bool
		if *f.to, ok = h.text(f.tag); !ok || *f.to == "" {
			return Info{}, fmt.Errorf("main header: tag %d is missing", f.tag)
		}
	}
	want, ok := h.text(tagPayloadDigest)
	alg, algOK := h.number(tagPayloadDigAlg)
	if !ok || !algOK || alg != algSHA256 {
		return Info{}, errors.New("no usable digest of the contents")
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, r); err != nil {
		return Info{}, err
	}
	if hex.EncodeToString(sum.Sum(nil)) != want {
		return Info{}, errors.New("the contents are damaged")
	}
	return i, nil
}

type entry struct{ typ, offset, count uint32 }

type header struct {
	raw  []byte
	tags map[uint32]entry
	data []byte
}

func readHeader(r io.Reader) (header, error) {
	intro := make([]byte, 16)
	if _, err := io.ReadFull(r, intro); err != nil {
		return header{}, errors.New("cut off")
	}
	if !bytes.HasPrefix(intro, []byte{0x8e, 0xad, 0xe8, 0x01}) {
		return header{}, errors.New("wrong mark")
	}
	n, size := binary.BigEndian.Uint32(intro[8:]), binary.BigEndian.Uint32(intro[12:])
	if n == 0 || n > maxEntries || size > maxData {
		return header{}, errors.New("too large")
	}
	// grows with what is really there, not with what the file claims
	var body bytes.Buffer
	body.Write(intro)
	want := int64(n)*16 + int64(size)
	if got, err := io.Copy(&body, io.LimitReader(r, want)); err != nil || got != want {
		return header{}, errors.New("cut off")
	}
	h := header{raw: body.Bytes(), tags: map[uint32]entry{}}
	index := h.raw[16 : 16+n*16]
	h.data = h.raw[16+n*16:]
	for ; len(index) > 0; index = index[16:] {
		tag := binary.BigEndian.Uint32(index)
		if _, twice := h.tags[tag]; twice {
			return header{}, fmt.Errorf("tag %d is there twice", tag)
		}
		h.tags[tag] = entry{binary.BigEndian.Uint32(index[4:]), binary.BigEndian.Uint32(index[8:]), binary.BigEndian.Uint32(index[12:])}
	}
	return h, nil
}

// text returns the (first) string of a tag.
func (h header) text(tag uint32) (string, bool) {
	e, ok := h.tags[tag]
	if !ok || e.count < 1 || (e.typ != typeString && e.typ != typeStringArray && e.typ != typeI18NString) ||
		uint64(e.offset) >= uint64(len(h.data)) {
		return "", false
	}
	s, _, ok := bytes.Cut(h.data[e.offset:], []byte{0})
	return string(s), ok
}

func (h header) number(tag uint32) (uint32, bool) {
	e, ok := h.tags[tag]
	if !ok || e.typ != typeInt32 || e.count < 1 || uint64(e.offset)+4 > uint64(len(h.data)) {
		return 0, false
	}
	return binary.BigEndian.Uint32(h.data[e.offset:]), true
}

// Matches says whether this file is the very package that is installed: the
// same name and version is not enough, the header has to be identical.
func Matches(i Info, p rpmq.Pkg) bool {
	if i.Name != p.Name || i.Version != p.Version || i.Release != p.Release || i.Arch != p.Arch {
		return false
	}
	if p.HeaderSHA256 != "" {
		return i.HeaderSHA256 == p.HeaderSHA256
	}
	return p.HeaderSHA1 != "" && i.HeaderSHA1 == p.HeaderSHA1
}
