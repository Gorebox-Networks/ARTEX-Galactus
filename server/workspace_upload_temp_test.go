package server

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// The handler runs on a copy of the request (withPrincipal), so net/http does
// not remove the temporary files of a large upload.
func TestWorkspaceUploadRemovesTemporaryFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	dataDir := t.TempDir()
	// Uploads into the data root itself are refused: use a subdirectory.
	if err := os.MkdirAll(filepath.Join(dataDir, "workspace", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := newTestWorkspaceServer(dataDir)
	var left []os.DirEntry
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.wsUpload(w, withPrincipal(r, Principal{UserID: 1}))
		left, _ = os.ReadDir(tmp)
	}))

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "big.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(make([]byte, 40<<20)); err != nil { // over the 32 MiB kept in memory
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(srv.URL+"?path=workspace/sub", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	msg, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	srv.Close() // waits for the handler
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload = %d %s", resp.StatusCode, msg)
	}
	for _, e := range left {
		t.Errorf("temporary file %s left after the upload", e.Name())
	}
}
