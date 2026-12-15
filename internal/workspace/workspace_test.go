package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewCreatesPrivateWorkspaceAndCloseRemovesIt(t *testing.T) {
	parent := t.TempDir()
	workspace, err := New(parent)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	path := workspace.Path()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("workspace does not exist: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("workspace permissions = %#o, want 0700", got)
	}
	if filepath.Dir(path) != parent {
		t.Fatalf("workspace parent = %q, want %q", filepath.Dir(path), parent)
	}

	if err := workspace.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("workspace still exists after Close(): stat error = %v", err)
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	workspace, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}
	if err := workspace.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
}
