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

// 造一个模拟 Release 结构的 tar.gz：./<bin> + console/index.html + setting.json.example
func makeTestTarGz(t *testing.T, path, binName string, payload []byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	entries := []struct {
		name string
		data []byte
	}{
		{"./" + binName, payload},
		{"./console/index.html", []byte("<html></html>")},
		{"./setting.json.example", []byte("{}")},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o755, Size: int64(len(e.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

// 造一个模拟 Release 结构的 zip
func makeTestZip(t *testing.T, path, binName string, payload []byte) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	entries := []struct {
		name string
		data []byte
	}{
		{binName, payload},
		{"console/index.html", []byte("<html></html>")},
		{"setting.json.example", []byte("{}")},
	}
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExtractOTABinary(t *testing.T) {
	binName := otaBinaryName()
	payload := bytes.Repeat([]byte{0x7f}, otaMinSize+1024)

	cases := []struct {
		name string
		ext  string
		make func(*testing.T, string, string, []byte)
	}{
		{"tar.gz", "tar.gz", makeTestTarGz},
		{"zip", "zip", makeTestZip},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "rel."+tc.ext)
			tc.make(t, archive, binName, payload)
			dst := filepath.Join(dir, "out.bin")
			if err := extractOTABinary(archive, dst); err != nil {
				t.Fatalf("extract: %v", err)
			}
			got, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("content mismatch: got %d bytes, want %d", len(got), len(payload))
			}
			t.Logf("%s extract OK (%d bytes)", tc.name, len(got))
		})
	}
}

func TestExtractOTAMissingBinary(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "rel.tar.gz")
	makeTestTarGz(t, archive, "other-binary", []byte("x"))
	dst := filepath.Join(dir, "out.bin")
	if err := extractOTABinary(archive, dst); err == nil {
		t.Fatal("expected error when binary missing")
	}
}
