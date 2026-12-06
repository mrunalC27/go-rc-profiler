package extensioncheck

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/mod/module"
)

type zipFile struct{ name, body string }

// writeModuleZip writes a module ZIP the way the binding publisher builds one,
// returning its path and SHA-256.
func writeModuleZip(t *testing.T, files ...zipFile) (string, string) {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, file := range files {
		header := &zip.FileHeader{Name: file.name, Method: zip.Deflate}
		header.SetModTime(time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC))
		header.SetMode(0o644)
		stream, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Write([]byte(file.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "module.zip")
	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buffer.Bytes())
	return path, hex.EncodeToString(sum[:])
}

// The go command adds a repository's root LICENSE to the ZIP of a module in a
// subdirectory that has none; the publisher's checksum does not cover it.
func TestPublishedModuleZipIgnoresAddedRootLicense(t *testing.T) {
	const prefix = "example.com/binding@v1.0.0/"
	version := module.Version{Path: "example.com/binding", Version: "v1.0.0"}
	goMod := zipFile{prefix + "go.mod", "module example.com/binding\n"}
	source := zipFile{prefix + "a.go", "package a\n"}
	_, expected := writeModuleZip(t, source, goMod)
	license := zipFile{prefix + "LICENSE", "license text"}
	for name, test := range map[string]struct {
		files []zipFile
		want  bool
	}{
		"published files":        {[]zipFile{goMod, source}, true},
		"root LICENSE added":     {[]zipFile{goMod, source, license}, true},
		"other file altered":     {[]zipFile{goMod, {prefix + "a.go", "package b\n"}, license}, false},
		"other file added":       {[]zipFile{goMod, source, license, {prefix + "b.go", "package a\n"}}, false},
		"nested LICENSE added":   {[]zipFile{goMod, source, {prefix + "sub/LICENSE", "license text"}}, false},
		"published file missing": {[]zipFile{goMod, license}, false},
	} {
		t.Run(name, func(t *testing.T) {
			path, _ := writeModuleZip(t, test.files...)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			// Check the archive both as a downloaded file and in memory.
			for _, archive := range []moduleArchive{{data: data, file: path}, {data: data}} {
				matches, err := matchesPublishedModuleZip(archive, version, expected)
				if err != nil || matches != test.want {
					t.Fatalf("file %q: got %v, %v; want %v", archive.file, matches, err, test.want)
				}
			}
		})
	}
}
