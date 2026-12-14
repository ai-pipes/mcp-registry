package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Extracted is what Extract kept: regular files by path (without the archive's root directory),
// and the other members under keep (symlinks, hard links, devices…), listed without content.
type Extracted struct {
	Files   map[string][]byte
	Skipped []string
}

// limitedReader counts the bytes read through it and fails with err once there are more than max.
type limitedReader struct {
	r        io.Reader
	n, max   int64
	err      error
	exceeded bool
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.exceeded {
		return 0, l.err
	}
	n, err := l.r.Read(p)
	l.n += int64(n)
	if l.n > l.max {
		l.exceeded = true
		return 0, l.err
	}
	return n, err
}

// quote is s as JSON.stringify writes it (no HTML escapes), the TypeScript CLI's quoting.
func quote(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // a string always encodes
	return strings.TrimSuffix(buf.String(), "\n")
}

// memberPath is a member's name without the archive's root directory (owner-repo-sha/), as is
// (callers decide what to do with ./, // or \), "" for the root itself. An absolute name, a ".."
// segment or a NUL makes the whole archive unsafe.
func memberPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") || slices.Contains(strings.Split(name, "/"), "..") {
		return "", fmt.Errorf("unsafe path in tarball: %s", quote(name))
	}
	_, rest, _ := strings.Cut(name, "/")
	return rest, nil
}

// Extract reads a gzip tarball and keeps the regular files whose path (without the root
// directory) passes keep; the other member types that pass keep are listed in Skipped,
// directories and pax global headers are passed over. Nothing is written to disk. It stops at the
// limits (compressed and decompressed bytes, skipped members included), at 2000 kept members, at
// 40 MiB of kept files and at a kept file over 10 MiB. archive/tar resolves the ustar prefix, pax
// and GNU long names.
func Extract(gz io.Reader, keep func(path string) bool, l Limits) (Extracted, error) {
	compressed := &limitedReader{r: gz, max: l.CompressedBytes, err: fmt.Errorf("tarball exceeds %d bytes", l.CompressedBytes)}
	zr, err := gzip.NewReader(compressed)
	if err != nil {
		return Extracted{}, tarError(err, compressed)
	}
	unpacked := &limitedReader{r: zr, max: l.UnpackedBytes, err: fmt.Errorf("tarball unpacks to more than %d bytes", l.UnpackedBytes)}
	tr := tar.NewReader(unpacked)
	out := Extracted{Files: map[string][]byte{}}
	var keptMembers, keptBytes int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return out, nil
		}
		// ErrInsecurePath comes with the header: the name is judged by memberPath below.
		if err != nil && !errors.Is(err, tar.ErrInsecurePath) {
			return Extracted{}, tarError(err, compressed, unpacked)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		path, err := memberPath(hdr.Name)
		if err != nil {
			return Extracted{}, err
		}
		if path == "" || hdr.Typeflag == tar.TypeDir || !keep(path) {
			continue
		}
		if keptMembers++; keptMembers > maxKeptMembers {
			return Extracted{}, fmt.Errorf("tarball has more than %d matching files; pass the skill's path", maxKeptMembers)
		}
		if hdr.Typeflag != tar.TypeReg {
			out.Skipped = append(out.Skipped, path)
			continue
		}
		if hdr.Size > maxSkillBytes {
			return Extracted{}, fmt.Errorf("%s: file exceeds %d bytes", path, maxSkillBytes)
		}
		if keptBytes += hdr.Size; keptBytes > maxKeptBytes {
			return Extracted{}, fmt.Errorf("matching files exceed %d bytes; pass the skill's path", maxKeptBytes)
		}
		data := make([]byte, hdr.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			return Extracted{}, tarError(err, compressed, unpacked)
		}
		out.Files[path] = data
	}
}

// tarError is the limit a reader ran into, else "invalid tarball: <reason>" (a stream cut short
// reads "truncated", as in the TypeScript CLI).
func tarError(err error, limits ...*limitedReader) error {
	for _, l := range limits {
		if l.exceeded {
			return l.err
		}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("invalid tarball: truncated")
	}
	return fmt.Errorf("invalid tarball: %w", err)
}
