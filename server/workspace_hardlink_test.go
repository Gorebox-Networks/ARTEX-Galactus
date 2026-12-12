//go:build unix

package server

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// TestWorkspaceHardLinksDoNotExposeProtectedFiles keeps a visible workspace alias from turning
// the file API into a confused deputy for platform-internal files. Unix agents
// can otherwise place a hard link to a protected inode in their own tree;
// unlike symlinks, canonical path checks cannot detect that alias.
func TestWorkspaceHardLinksDoNotExposeProtectedFiles(t *testing.T) {
	workDir := t.TempDir()
	protectedDir := filepath.Join(workDir, "traffic", "_ca")
	if err := os.MkdirAll(protectedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	protected := filepath.Join(protectedDir, "mitmproxy-ca.pem")
	if err := os.WriteFile(protected, []byte("CA-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	visibleDir := filepath.Join(workDir, "workspace", "agent")
	if err := os.MkdirAll(visibleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(visibleDir, "alias.pem")
	if err := os.Link(protected, alias); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}

	s := newTestWorkspaceServer(workDir)
	for name, h := range map[string]http.HandlerFunc{
		"read":     s.wsRead,
		"download": s.wsDownload,
	} {
		rr := wsDo(t, http.MethodGet, "/api/workspace/"+name+"?path=workspace/agent/alias.pem", h)
		if rr.Code == http.StatusOK {
			t.Errorf("%s served a multiply-linked protected file: %d %s", name, rr.Code, rr.Body.String())
		}
	}

	// Writes replace the file by rename, so the alias is detached and the
	// protected inode keeps its content.
	rr := doJSONReq(t, http.MethodPost, "/api/workspace/write", map[string]string{
		"path": "agent/alias.pem", "content": "OVERWRITE",
	}, s.wsWrite)
	if got, err := os.ReadFile(protected); err != nil || string(got) != "CA-SECRET" {
		t.Fatalf("protected file changed after write (status %d): %q err=%v", rr.Code, got, err)
	}
	if err := os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(protected, alias); err != nil {
		t.Fatal(err)
	}
	rr = doUploadReq(t, s, "agent", "alias.pem", "UPLOAD")
	if got, err := os.ReadFile(protected); err != nil || string(got) != "CA-SECRET" {
		t.Fatalf("protected file changed after upload (status %d): %q err=%v", rr.Code, got, err)
	}
}
