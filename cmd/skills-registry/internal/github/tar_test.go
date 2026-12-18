package github

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/ai-pipes/mcp-registry/cmd/skills-registry/internal/clitest"
)

var noLimits = Limits{CompressedBytes: 1 << 40, UnpackedBytes: 1 << 40}

func all(string) bool { return true }

// member is one tar member written with tar.Writer.
type member struct {
	hdr  tar.Header
	data []byte
}

func file(name, content string) member {
	return member{tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: int64(len(content))}, []byte(content)}
}

// rawTar is the uncompressed archive of the members, with the end-of-archive blocks.
func rawTar(t *testing.T, members ...member) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		if err := tw.WriteHeader(&m.hdr); err != nil {
			t.Fatalf("header %q: %v", m.hdr.Name, err)
		}
		if _, err := tw.Write(m.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gz(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// chunks hands out at most n bytes per Read, so the parser sees headers split across reads.
type chunks struct {
	r io.Reader
	n int
}

func (c chunks) Read(p []byte) (int, error) { return c.r.Read(p[:min(len(p), c.n)]) }

func extract(t *testing.T, tgz []byte, keep func(string) bool) (Extracted, error) {
	t.Helper()
	return Extract(chunks{bytes.NewReader(tgz), 7}, keep, noLimits)
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestExtract(t *testing.T) {
	t.Run("strips the root directory, keeps regular files, ignores directories", func(t *testing.T) {
		binary := make([]byte, 1500)
		for i := range binary {
			binary[i] = byte(i % 256)
		}
		tgz := clitest.Tarball(t, "acme-skills-0123abc", map[string]string{
			"skills/demo/SKILL.md":  "# demo",
			"skills/demo/bin.dat":   string(binary),
			"skills/demo/empty.txt": "",
		}, &tar.Header{Typeflag: tar.TypeDir, Name: "acme-skills-0123abc/skills/", Mode: 0o755})
		got, err := extract(t, tgz, all)
		if err != nil {
			t.Fatal(err)
		}
		if k := keys(got.Files); !slices.Equal(k, []string{"skills/demo/SKILL.md", "skills/demo/bin.dat", "skills/demo/empty.txt"}) {
			t.Fatalf("files = %q", k)
		}
		if string(got.Files["skills/demo/SKILL.md"]) != "# demo" || !bytes.Equal(got.Files["skills/demo/bin.dat"], binary) {
			t.Fatal("wrong content")
		}
		if len(got.Skipped) != 0 {
			t.Fatalf("skipped = %q", got.Skipped)
		}
	})

	t.Run("keep drops everything else", func(t *testing.T) {
		tgz := clitest.Tarball(t, "r", map[string]string{"a/SKILL.md": "a", "b/big.bin": strings.Repeat("x", 100_000), "b/SKILL.md": "b"})
		got, err := extract(t, tgz, func(p string) bool { return strings.HasPrefix(p, "b/") && strings.HasSuffix(p, ".md") })
		if err != nil || !slices.Equal(keys(got.Files), []string{"b/SKILL.md"}) {
			t.Fatalf("= %q, %v", keys(got.Files), err)
		}
	})

	t.Run("long paths from the ustar prefix, pax and GNU names", func(t *testing.T) {
		deep := strings.Repeat("d", 60) + "/" + strings.Repeat("e", 60) + "/" + strings.Repeat("f", 30) + ".md"
		with := func(name, content string, f tar.Format) member {
			m := file(name, content)
			m.hdr.Format = f
			return m
		}
		tgz := gz(t, rawTar(t,
			with("r/u/"+deep, "ustar", tar.FormatUSTAR),
			with("r/p/"+deep, "pax", tar.FormatPAX),
			with("r/g/"+deep, "gnu", tar.FormatGNU),
			file("r/after.md", "after"),
		))
		got, err := extract(t, tgz, all)
		if err != nil {
			t.Fatal(err)
		}
		for p, want := range map[string]string{"u/" + deep: "ustar", "p/" + deep: "pax", "g/" + deep: "gnu", "after.md": "after"} {
			if string(got.Files[p]) != want {
				t.Errorf("%s = %q", p, got.Files[p])
			}
		}
	})

	t.Run("links and other members under keep are skipped, without content", func(t *testing.T) {
		tgz := gz(t, rawTar(t,
			member{tar.Header{Typeflag: tar.TypeSymlink, Name: "r/s/link", Linkname: "/etc/passwd"}, nil},
			member{tar.Header{Typeflag: tar.TypeLink, Name: "r/s/hard", Linkname: "r/x/SKILL.md"}, nil},
			member{tar.Header{Typeflag: tar.TypeFifo, Name: "r/s/fifo"}, nil},
			member{tar.Header{Typeflag: tar.TypeChar, Name: "r/s/tty", Devmajor: 4, Devminor: 1}, nil},
			member{tar.Header{Typeflag: tar.TypeSymlink, Name: "r/other/link", Linkname: "x"}, nil},
		))
		got, err := extract(t, tgz, func(p string) bool { return strings.HasPrefix(p, "s/") })
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Files) != 0 || !slices.Equal(got.Skipped, []string{"s/link", "s/hard", "s/fifo", "s/tty"}) {
			t.Fatalf("files %q, skipped %q", keys(got.Files), got.Skipped)
		}
	})

	t.Run("unsafe paths refuse the whole archive, kept or not", func(t *testing.T) {
		for name, want := range map[string]string{
			"../x":          `unsafe path in tarball: "../x"`,
			"/abs":          `unsafe path in tarball: "/abs"`,
			"r/a/../../x":   `unsafe path in tarball: "r/a/../../x"`,
			"r/<..>/\"..\"": "",
		} {
			tgz := gz(t, rawTar(t, file("r/ok.md", "ok"), file(name, "x")))
			_, err := extract(t, tgz, func(string) bool { return false })
			if want == "" {
				if err != nil {
					t.Errorf("%q: %v", name, err)
				}
				continue
			}
			if err == nil || err.Error() != want {
				t.Errorf("%q: err = %v, want %q", name, err, want)
			}
		}
	})

	t.Run("insecure paths reported by archive/tar are judged by the same rule", func(t *testing.T) {
		t.Setenv("GODEBUG", "tarinsecurepath=0")
		raw := rawTar(t, file("../x", "x"))
		if _, err := tar.NewReader(bytes.NewReader(raw)).Next(); !errors.Is(err, tar.ErrInsecurePath) {
			t.Fatalf("archive/tar did not report the insecure path: %v", err)
		}
		tgz := gz(t, rawTar(t, file("r/ok.md", "ok"), file("../x", "x")))
		if _, err := extract(t, tgz, all); err == nil || err.Error() != `unsafe path in tarball: "../x"` {
			t.Fatalf("err = %v", err)
		}
		got, err := extract(t, gz(t, rawTar(t, file("r/ok.md", "ok"))), all)
		if err != nil || string(got.Files["ok.md"]) != "ok" {
			t.Fatalf("= %v, %v", got, err)
		}
	})

	t.Run("a NUL in a pax path is refused", func(t *testing.T) {
		long := "r/" + strings.Repeat("n", 120) + "X.md"
		m := file(long, "x")
		m.hdr.Format = tar.FormatPAX
		raw := rawTar(t, m)
		i := bytes.Index(raw, []byte("path="+long))
		if i < 0 {
			t.Fatal("no pax path record")
		}
		raw[i+len("path=")+len(long)-len("X.md")] = 0
		if _, err := extract(t, gz(t, raw), all); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a truncated stream", func(t *testing.T) {
		raw := rawTar(t, file("r/a.md", strings.Repeat("x", 2000)))
		if _, err := extract(t, gz(t, raw[:512*3]), all); err == nil || err.Error() != "invalid tarball: truncated" {
			t.Fatalf("err = %v", err)
		}
		// a stream cut in the gzip data
		tgz := gz(t, raw)
		if _, err := extract(t, tgz[:len(tgz)/2], all); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("not a gzip tarball", func(t *testing.T) {
		for _, b := range [][]byte{{1, 2, 3, 4}, {}, gz(t, bytes.Repeat([]byte{0xff}, 1024))} {
			if _, err := extract(t, b, all); err == nil || !strings.HasPrefix(err.Error(), "invalid tarball: ") {
				t.Fatalf("%x: err = %v", b[:min(len(b), 8)], err)
			}
		}
	})

	t.Run("the compressed limit", func(t *testing.T) {
		random := make([]byte, 4096)
		_, _ = rand.Read(random)
		tgz := clitest.Tarball(t, "r", map[string]string{"x.bin": string(random)})
		if _, err := Extract(bytes.NewReader(tgz), all, Limits{CompressedBytes: 1000, UnpackedBytes: 1 << 40}); err == nil || err.Error() != "tarball exceeds 1000 bytes" {
			t.Fatalf("err = %v", err)
		}
		if _, err := Extract(bytes.NewReader(tgz), all, Limits{CompressedBytes: int64(len(tgz)), UnpackedBytes: 1 << 40}); err != nil {
			t.Fatalf("at the limit: %v", err)
		}
	})

	t.Run("the unpacked limit counts skipped members too", func(t *testing.T) {
		// zeros compress ~1000:1: a small download that would unpack far beyond the cap
		bomb := clitest.Tarball(t, "r", map[string]string{"zeros.bin": string(make([]byte, 4_000_000))})
		if _, err := Extract(bytes.NewReader(bomb), func(string) bool { return false }, Limits{CompressedBytes: 1 << 40, UnpackedBytes: 1_000_000}); err == nil || err.Error() != "tarball unpacks to more than 1000000 bytes" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("at most 2000 kept members", func(t *testing.T) {
		files := map[string]string{}
		for i := range 2001 {
			files[fmt.Sprintf("s%d/SKILL.md", i)] = "x"
		}
		if _, err := Extract(bytes.NewReader(clitest.Tarball(t, "r", files)), all, noLimits); err == nil || err.Error() != "tarball has more than 2000 matching files; pass the skill's path" {
			t.Fatalf("err = %v", err)
		}
		delete(files, "s0/SKILL.md")
		if _, err := Extract(bytes.NewReader(clitest.Tarball(t, "r", files)), all, noLimits); err != nil {
			t.Fatalf("2000 members: %v", err)
		}
		// a kept link counts as well
		delete(files, "s1/SKILL.md")
		link := &tar.Header{Typeflag: tar.TypeSymlink, Name: "r/l1", Linkname: "x"}
		link2 := &tar.Header{Typeflag: tar.TypeSymlink, Name: "r/l2", Linkname: "x"}
		if _, err := Extract(bytes.NewReader(clitest.Tarball(t, "r", files, link, link2)), all, noLimits); err == nil {
			t.Fatal("2001 members with links: no error")
		}
	})

	t.Run("at most 41943040 kept bytes", func(t *testing.T) {
		full := strings.Repeat("x", 10485760)
		files := map[string]string{"s0/SKILL.md": full, "s1/SKILL.md": full, "s2/SKILL.md": full, "s3/SKILL.md": full}
		if _, err := Extract(bytes.NewReader(clitest.Tarball(t, "r", files)), all, noLimits); err != nil {
			t.Fatalf("4 full files: %v", err)
		}
		files["x/SKILL.md"] = "x"
		if _, err := Extract(bytes.NewReader(clitest.Tarball(t, "r", files)), all, noLimits); err == nil || err.Error() != "matching files exceed 41943040 bytes; pass the skill's path" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("at most 10485760 bytes per kept file", func(t *testing.T) {
		tgz := clitest.Tarball(t, "r", map[string]string{"s/big.bin": strings.Repeat("x", 10485761)})
		if _, err := Extract(bytes.NewReader(tgz), all, noLimits); err == nil || err.Error() != "s/big.bin: file exceeds 10485760 bytes" {
			t.Fatalf("err = %v", err)
		}
		if _, err := Extract(bytes.NewReader(tgz), func(string) bool { return false }, noLimits); err != nil {
			t.Fatalf("not kept: %v", err)
		}
	})
}

func TestMemberPathQuotesLikeJSON(t *testing.T) {
	for name, want := range map[string]string{
		"a\x00b":    `unsafe path in tarball: "a\u0000b"`,
		"../<a>&\"": `unsafe path in tarball: "../<a>&\""`,
	} {
		if _, err := memberPath(name); err == nil || err.Error() != want {
			t.Errorf("%q: err = %v, want %q", name, err, want)
		}
	}
	for name, want := range map[string]string{"root": "", "root/": "", "root/a/b": "a/b", "root/./a": "./a", "root//a": "/a"} {
		if got, err := memberPath(name); err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", name, got, err, want)
		}
	}
}
