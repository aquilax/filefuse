package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestParseDumpFormats(t *testing.T) {
	tests := []struct {
		name   string
		format string
		input  string
		want   string
	}{
		{"paths", "paths", "dir/file\n", "dir/file"},
		{"find", "find", "dir/file\t42\t1700000000.5\tf\n", "dir/file"},
		{"ls", "ls", "./dir:\n-rw-r--r-- 1 user group 42 1700000000 file name\n", "dir/file name"},
		{"lftp", "lftp", "/dir/file\n", "dir/file"},
		{"lftp_find_long", "lftp", "-rw-rw-r--  992/987          5655 2026-04-03 12:00:00 ./videos/Filmz/fish/potato/movie.nfo\ndrwxrwxr-x  992/987            10 2025-06-27 12:00:00 ./videos/Filmz/fish/Tomatoman (2019)/\n", "videos/Filmz/fish/Tomatoman (2019)"},
		{"opendirindexer", "opendirindexer", "https://example.org/pub/dir/file\n", "example.org/pub/dir/file"},
		{"oi_multiple_hosts", "oi", "https://example.org/pub/dir/file\nhttps://other.example/files/item\n", "other.example/files/item"},
		{"oi_root", "oi", "https://example.org/\n", "example.org"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			entries, err := parseDump(bytes.NewBufferString(test.input), test.format, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) == 0 || entries[len(entries)-1].Path != test.want {
				t.Fatalf("got entries %#v, want path %q", entries, test.want)
			}
			if test.format == "find" && (!entries[0].HasSize || entries[0].Size != 42 || !entries[0].HasModTime || entries[0].ModTime.Unix() != 1700000000 || entries[0].ModTime.Nanosecond() != 500000000) {
				t.Fatalf("find metadata not preserved: %#v", entries[0])
			}
			if test.name == "lftp_find_long" {
				if len(entries) != 2 || entries[0].Path != "videos/Filmz/fish/potato/movie.nfo" ||
					entries[0].IsDir || entries[0].Size != 5655 || !entries[0].HasModTime ||
					entries[0].ModTime.Format("2006-01-02 15:04:05") != "2026-04-03 12:00:00" ||
					!entries[1].IsDir || entries[1].Size != 10 || !entries[1].HasModTime ||
					entries[1].ModTime.Format("2006-01-02 15:04:05") != "2025-06-27 12:00:00" {
					t.Fatalf("lftp find -l metadata not preserved: %#v", entries)
				}
			}
		})
	}
}

func TestParseIndexerURLRejectsTraversal(t *testing.T) {
	_, err := parseDump(bytes.NewBufferString("https://example.org/../outside\n"), "oi", "")
	if err == nil {
		t.Fatal("expected URL path traversal to be rejected")
	}
}

func TestParseNCDUExport(t *testing.T) {
	input := `[
		1, 2, {"progname":"ncdu"},
		[
			{"name":"/srv/data","asize":4096,"mtime":1700000000.5},
			{"name":"file.bin","asize":42,"dsize":4096,"mtime":1700000001},
			[
				{"name":"subdir","asize":512},
				{"name":"nested.txt","asize":9}
			]
		]
	]`
	entries, err := parseDump(bytes.NewBufferString(input), "ncdu", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4: %#v", len(entries), entries)
	}
	if entries[0].Path != "srv/data" || !entries[0].IsDir || entries[0].Size != 4096 ||
		!entries[0].HasModTime || entries[0].ModTime.Unix() != 1700000000 ||
		entries[0].ModTime.Nanosecond() != 500000000 {
		t.Fatalf("unexpected root metadata: %#v", entries[0])
	}
	if entries[1].Path != "srv/data/file.bin" || entries[1].IsDir || entries[1].Size != 42 {
		t.Fatalf("unexpected file entry: %#v", entries[1])
	}
	if entries[2].Path != "srv/data/subdir" || !entries[2].IsDir ||
		entries[3].Path != "srv/data/subdir/nested.txt" || entries[3].IsDir {
		t.Fatalf("unexpected nested entries: %#v", entries[2:])
	}
}

func TestParseNCDURejectsUnsupportedVersionAndTraversal(t *testing.T) {
	for _, input := range []string{
		`[2,0,{},[{"name":"/root"}]]`,
		`[1,0,{},[{"name":"/root"}, {"name":"../outside"}]]`,
	} {
		if _, err := parseDump(bytes.NewBufferString(input), "ncdu", ""); err == nil {
			t.Errorf("parseDump(%q) succeeded, want an error", input)
		}
	}
}

func TestLoadArchiveAndGzip(t *testing.T) {
	dir := t.TempDir()
	dump := "file\t9\t1700000000\tf\n"

	zipPath := filepath.Join(dir, "dumps.zip")
	zipFile, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zipFile)
	member, err := zw.Create("potato.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write([]byte(dump)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipFile.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := loadIndex(zipPath, "find")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[1].Path != "potato.txt/file" {
		t.Fatalf("unexpected ZIP entries: %#v", entries)
	}

	gzPath := filepath.Join(dir, "dump.find.gz")
	gzFile, err := os.Create(gzPath)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(gzFile)
	if _, err := gz.Write([]byte(dump)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzFile.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err = loadIndex(gzPath, "find")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != "file" {
		t.Fatalf("unexpected gzip entries: %#v", entries)
	}
}

func TestLoadTarGzip(t *testing.T) {
	var tarData bytes.Buffer
	tw := tar.NewWriter(&tarData)
	data := []byte("file\n")
	if err := tw.WriteHeader(&tar.Header{Name: "dump.txt", Mode: 0600, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name string
		data []byte
	}{
		{name: "dumps.tar", data: tarData.Bytes()},
		{name: "dumps.tar.gz", data: gzipTar(t, tarData.Bytes())},
	} {
		path := filepath.Join(t.TempDir(), test.name)
		if err := os.WriteFile(path, test.data, 0600); err != nil {
			t.Fatal(err)
		}
		entries, err := loadIndex(path, "paths")
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 2 || entries[1].Path != "dump.txt/file" {
			t.Fatalf("unexpected %s entries: %#v", test.name, entries)
		}
	}
}

func gzipTar(t *testing.T, data []byte) []byte {
	t.Helper()
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	if _, err := gz.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}
