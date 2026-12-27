//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestStoreLoadSecurityHardeningUnix(t *testing.T) {
	// 1. Reject symlink credentials file without following it.
	dir := t.TempDir()
	realCreds := filepath.Join(dir, "real.json")
	if err := os.WriteFile(realCreds, []byte(`{"auth_kind":"pat","access_token":"dh_mcp_secret"}`), 0o600); err != nil {
		t.Fatalf("write real file: %v", err)
	}
	linkPath := filepath.Join(dir, "credentials.json")
	if err := os.Symlink(realCreds, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, err := (&Store{Path: linkPath}).Load(); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("expected symlink credentials file to be rejected, got %v", err)
	}

	// 2. Reject symlinked config directory.
	realDir := filepath.Join(dir, "real-dir")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	linkDir := filepath.Join(dir, "link-dir")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatalf("symlink dir: %v", err)
	}
	if _, err := (&Store{Path: filepath.Join(linkDir, "credentials.json")}).Load(); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("expected symlink config directory to be rejected, got %v", err)
	}
	if err := (&Store{Path: filepath.Join(linkDir, "credentials.json")}).Save(&Credentials{AuthKind: AuthKindPAT, AccessToken: "dh_mcp_x"}); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Fatalf("expected Save into symlink config directory to be rejected, got %v", err)
	}

	// 3. Reject group- or world-accessible permissions (0640, 0644, 0604).
	for _, perm := range []os.FileMode{0o640, 0o644, 0o604} {
		p := filepath.Join(dir, "perm.json")
		_ = os.Remove(p)
		if err := os.WriteFile(p, []byte(`{"auth_kind":"pat","access_token":"dh_mcp_secret"}`), perm); err != nil {
			t.Fatalf("write perm file: %v", err)
		}
		if err := os.Chmod(p, perm); err != nil {
			t.Fatalf("chmod: %v", err)
		}
		if _, err := (&Store{Path: p}).Load(); err == nil || !strings.Contains(err.Error(), "unsafe permissions") {
			t.Fatalf("expected mode %04o to be rejected, got %v", perm, err)
		}
	}

	// 4. Reject non-regular FIFO immediately without stalling.
	fifoPath := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if _, err := (&Store{Path: fifoPath}).Load(); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("expected FIFO credentials path to be rejected without stalling, got %v", err)
	}

	// 5. Reject directory at credentials path.
	dirAsFile := filepath.Join(dir, "dir-as-creds")
	if err := os.Mkdir(dirAsFile, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := (&Store{Path: dirAsFile}).Load(); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("expected directory credentials path to be rejected, got %v", err)
	}
}
