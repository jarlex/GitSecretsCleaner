package workspace

import (
	"errors"
	"os"
	"path/filepath"
)

const directoryPrefix = "git-secret-cleaner-"

// Workspace owns a private temporary directory used for repository copies and
// sensitive intermediate files.
type Workspace struct {
	path string
}

// New creates a private workspace beneath parent. The caller must close it
// when the operation completes.
func New(parent string) (*Workspace, error) {
	if parent == "" {
		return nil, errors.New("workspace parent directory is required")
	}
	info, err := os.Stat(parent)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("workspace parent must be a directory")
	}
	path, err := os.MkdirTemp(parent, directoryPrefix)
	if err != nil {
		return nil, err
	}
	return &Workspace{path: filepath.Clean(path)}, nil
}

// Path returns the workspace directory path.
func (w *Workspace) Path() string {
	if w == nil {
		return ""
	}
	return w.path
}

// Close removes the workspace and its contents. It is safe to call repeatedly.
func (w *Workspace) Close() error {
	if w == nil || w.path == "" {
		return nil
	}
	err := os.RemoveAll(w.path)
	if err == nil {
		w.path = ""
	}
	return err
}
