package rewriter

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	"gitsecretcleaner/internal/scanner"
)

func TestRewriteReplacementCreatesCleanIsolatedMirror(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-history-value"
	writeFixture(t, source, "credentials.txt", "token="+secret)
	fixtureGit(t, source, "add", "credentials.txt")
	fixtureGit(t, source, "commit", "-m", "initial secret "+secret)
	initialCommit := strings.TrimSpace(fixtureGit(t, source, "rev-parse", "HEAD"))
	fixtureGit(t, source, "branch", "legacy", initialCommit)
	fixtureGit(t, source, "tag", "-a", "v1", initialCommit, "-m", "tag secret "+secret)
	writeFixture(t, source, "credentials.txt", "token=rotated")
	fixtureGit(t, source, "add", "credentials.txt")
	fixtureGit(t, source, "commit", "-m", "rotate credential")
	sourceContent, err := os.ReadFile(filepath.Join(source, "credentials.txt"))
	if err != nil {
		t.Fatalf("read source fixture: %v", err)
	}
	sourceStatus := fixtureGit(t, source, "status", "--porcelain")

	refsBefore := fixtureGit(t, source, "for-each-ref", "--format=%(refname)%09%(objectname)")
	scanBefore, err := scanner.Scan(context.Background(), source, []string{secret})
	if err != nil {
		t.Fatalf("source Scan() error = %v", err)
	}
	if len(scanBefore.Findings) == 0 {
		t.Fatal("source fixture does not contain the requested secret")
	}

	output := filepath.Join(t.TempDir(), "cleaned.git")
	factory, workspaceState := fakeWorkspaceFactory(t, nil, nil)
	result, err := rewriteWithWorkspaceFactory(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "***REMOVED***",
	}, factory)
	if err != nil {
		t.Fatalf("Rewrite() error = %v", err)
	}
	if workspaceState.created.closeCalls != 1 {
		t.Fatalf("workspace Close() calls = %d, want 1", workspaceState.created.closeCalls)
	}
	if _, err := os.Stat(workspaceState.created.path); !os.IsNotExist(err) {
		t.Fatalf("private workspace remains after success: stat error = %v", err)
	}
	if !result.Verification.Complete || len(result.Verification.Findings) != 0 {
		t.Fatalf("rewrite verification = %+v, want complete and clean", result.Verification)
	}
	if got := fixtureGit(t, source, "for-each-ref", "--format=%(refname)%09%(objectname)"); got != refsBefore {
		t.Fatal("source repository refs changed during rewrite")
	}
	if got, err := os.ReadFile(filepath.Join(source, "credentials.txt")); err != nil || !bytes.Equal(got, sourceContent) {
		t.Fatal("source working-tree content changed during rewrite")
	}
	if got := fixtureGit(t, source, "status", "--porcelain"); got != sourceStatus {
		t.Fatal("source working-tree status changed during rewrite")
	}
	scanAfterSource, err := scanner.Scan(context.Background(), source, []string{secret})
	if err != nil {
		t.Fatalf("source post-check Scan() error = %v", err)
	}
	if len(scanAfterSource.Findings) == 0 {
		t.Fatal("source repository was modified; the original secret is no longer reachable")
	}
	allOutputObjects := fixtureBareGit(t, output, "cat-file", "--batch-all-objects", "--batch")
	if strings.Contains(allOutputObjects, secret) {
		t.Fatal("rewritten output retained the secret in an object")
	}
	outputRefs := fixtureBareGit(t, output, "for-each-ref", "--format=%(refname)")
	for _, expected := range []string{"refs/heads/main", "refs/heads/legacy", "refs/tags/v1"} {
		if !strings.Contains(outputRefs, expected) {
			t.Errorf("output refs omit %s", expected)
		}
	}
}

func TestRewriteRemoveFileAcrossLocalHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-file-history"
	if err := os.Mkdir(filepath.Join(source, "config"), 0o700); err != nil {
		t.Fatalf("create config directory: %v", err)
	}
	writeFixture(t, source, filepath.Join("config", "credentials.txt"), "token="+secret)
	fixtureGit(t, source, "add", "config/credentials.txt")
	fixtureGit(t, source, "commit", "-m", "add credentials")
	firstCommit := strings.TrimSpace(fixtureGit(t, source, "rev-parse", "HEAD"))
	fixtureGit(t, source, "tag", "-a", "before-cleanup", firstCommit, "-m", "tag before cleanup")
	writeFixture(t, source, filepath.Join("config", "credentials.txt"), "rotated")
	fixtureGit(t, source, "add", "config/credentials.txt")
	fixtureGit(t, source, "commit", "-m", "rotate credential")

	output := filepath.Join(t.TempDir(), "cleaned.git")
	result, err := Rewrite(context.Background(), source, output, Options{
		Action:      RemoveFile,
		Secrets:     []string{secret},
		RemovePaths: []string{"config/credentials.txt"},
	})
	if err != nil {
		t.Fatalf("Rewrite() error = %v", err)
	}
	if result.FilesRemoved != 1 {
		t.Fatalf("FilesRemoved = %d, want 1", result.FilesRemoved)
	}
	if !result.Verification.Complete || len(result.Verification.Findings) != 0 {
		t.Fatalf("rewrite verification = %+v, want complete and clean", result.Verification)
	}
	paths := fixtureBareGit(t, output, "ls-tree", "-r", "--name-only", "refs/heads/main")
	if strings.Contains(paths, "config/credentials.txt") {
		t.Fatal("output main branch still contains the removed file")
	}
	fsck := fixtureBareGit(t, output, "fsck", "--full", "--unreachable")
	if strings.Contains(fsck, "unreachable") {
		t.Fatal("rewritten output retained unreachable Git objects")
	}
	allOutputObjects := fixtureBareGit(t, output, "cat-file", "--batch-all-objects", "--batch")
	if strings.Contains(allOutputObjects, secret) {
		t.Fatal("rewritten output retained the secret in an object")
	}
}

func TestRewritePreservesMergeCommitParents(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	writeFixture(t, source, "base.txt", "base")
	fixtureGit(t, source, "add", "base.txt")
	fixtureGit(t, source, "commit", "-m", "base")
	fixtureGit(t, source, "branch", "feature")

	secret := "TOPSECRET-merge-parent"
	writeFixture(t, source, "credentials.txt", secret)
	fixtureGit(t, source, "add", "credentials.txt")
	fixtureGit(t, source, "commit", "-m", "secret branch")
	fixtureGit(t, source, "checkout", "feature")
	writeFixture(t, source, "feature.txt", "feature")
	fixtureGit(t, source, "add", "feature.txt")
	fixtureGit(t, source, "commit", "-m", "feature branch")
	fixtureGit(t, source, "checkout", "main")
	fixtureGit(t, source, "merge", "--no-ff", "feature", "-m", "merge feature")

	output := filepath.Join(t.TempDir(), "cleaned.git")
	result, err := Rewrite(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	})
	if err != nil {
		t.Fatalf("Rewrite() error = %v", err)
	}
	if !result.Verification.Complete || len(result.Verification.Findings) != 0 {
		t.Fatalf("rewrite verification = %+v, want complete and clean", result.Verification)
	}
	outputRepo, err := git.PlainOpen(output)
	if err != nil {
		t.Fatalf("open rewritten repository: %v", err)
	}
	mainRef, err := outputRepo.Reference(plumbing.ReferenceName("refs/heads/main"), true)
	if err != nil {
		t.Fatalf("read rewritten main ref: %v", err)
	}
	mergeCommit, err := outputRepo.CommitObject(mainRef.Hash())
	if err != nil {
		t.Fatalf("read rewritten merge commit: %v", err)
	}
	if mergeCommit.NumParents() != 2 {
		t.Fatalf("merge commit has %d parents, want 2", mergeCommit.NumParents())
	}
}

func TestRewriteRejectsUnsupportedBinaryMatchWithoutCreatingOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-binary-rewrite"
	content := append([]byte{0x00, 0x01, 0x02}, []byte(secret)...)
	if err := os.WriteFile(filepath.Join(source, "archive.bin"), content, 0o600); err != nil {
		t.Fatalf("write binary fixture: %v", err)
	}
	fixtureGit(t, source, "add", "archive.bin")
	fixtureGit(t, source, "commit", "-m", "binary fixture")
	output := filepath.Join(t.TempDir(), "cleaned.git")
	_, err := Rewrite(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	})
	if !errors.Is(err, ErrUnsupportedHistory) {
		t.Fatalf("Rewrite() error = %v, want unsupported-history error", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists after unsupported rewrite: stat error = %v", err)
	}
}

func TestRewriteRemoveFileAllowsBinarySecretWhenEveryOccurrenceIsDeleted(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-binary-file"
	content := append([]byte{0x00, 0x01, 0x02}, []byte(secret)...)
	if err := os.WriteFile(filepath.Join(source, "archive.bin"), content, 0o600); err != nil {
		t.Fatalf("write binary fixture: %v", err)
	}
	fixtureGit(t, source, "add", "archive.bin")
	fixtureGit(t, source, "commit", "-m", "binary fixture")
	output := filepath.Join(t.TempDir(), "cleaned.git")
	result, err := Rewrite(context.Background(), source, output, Options{
		Action:      RemoveFile,
		Secrets:     []string{secret},
		RemovePaths: []string{"archive.bin"},
	})
	if err != nil {
		t.Fatalf("Rewrite() error = %v", err)
	}
	if !result.Verification.Complete || len(result.Verification.Findings) != 0 {
		t.Fatalf("rewrite verification = %+v, want complete and clean", result.Verification)
	}
}

func TestRewriteRemoveFileDoesNotRequireSecretMatchWhenPathExists(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	writeFixture(t, source, "obsolete.txt", "ordinary content")
	fixtureGit(t, source, "add", "obsolete.txt")
	fixtureGit(t, source, "commit", "-m", "old file")
	output := filepath.Join(t.TempDir(), "cleaned.git")
	result, err := Rewrite(context.Background(), source, output, Options{
		Action:      RemoveFile,
		Secrets:     []string{"not-present"},
		RemovePaths: []string{"obsolete.txt"},
	})
	if err != nil {
		t.Fatalf("Rewrite() error = %v", err)
	}
	if result.FilesRemoved != 1 {
		t.Fatalf("FilesRemoved = %d, want 1", result.FilesRemoved)
	}
}

func TestRewriteRejectsSecretBearingRefWithoutCreatingOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	writeFixture(t, source, "file.txt", "clean")
	fixtureGit(t, source, "add", "file.txt")
	fixtureGit(t, source, "commit", "-m", "clean commit")
	secret := "TOPSECRET-ref-rewrite"
	fixtureGit(t, source, "branch", secret)
	output := filepath.Join(t.TempDir(), "cleaned.git")
	_, err := Rewrite(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	})
	if !errors.Is(err, ErrUnsupportedHistory) {
		t.Fatalf("Rewrite() error = %v, want unsupported-history error", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists after unsupported ref: stat error = %v", err)
	}
}

func TestRewriteRejectsSecretInUnbornHeadTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-unborn-rewrite"
	fixtureGit(t, source, "symbolic-ref", "HEAD", "refs/heads/"+secret)
	output := filepath.Join(t.TempDir(), "cleaned.git")
	_, err := Rewrite(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	})
	if !errors.Is(err, ErrUnsupportedHistory) {
		t.Fatalf("Rewrite() error = %v, want unsupported-history error", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("rewrite error exposed the secret in the symbolic HEAD target")
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists after unborn HEAD rejection: stat error = %v", err)
	}
}

func TestRewriteRejectsNotesRefsWithoutCreatingOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-notes-ref"
	writeFixture(t, source, "credentials.txt", secret)
	fixtureGit(t, source, "add", "credentials.txt")
	fixtureGit(t, source, "commit", "-m", "initial")
	fixtureGit(t, source, "notes", "add", "-m", "review note")
	output := filepath.Join(t.TempDir(), "cleaned.git")
	_, err := Rewrite(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	})
	if err == nil || !strings.Contains(err.Error(), "notes refs are unsupported") {
		t.Fatalf("Rewrite() error = %v, want explicit unsupported-notes error", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists after notes-ref rejection: stat error = %v", err)
	}
}

func TestRewriteCancellationClosesPrivateWorkspace(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-cancel-rewrite"
	writeFixture(t, source, "credentials.txt", secret)
	fixtureGit(t, source, "add", "credentials.txt")
	fixtureGit(t, source, "commit", "-m", "secret")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := filepath.Join(t.TempDir(), "cleaned.git")
	factory, state := fakeWorkspaceFactory(t, cancel, nil)
	_, err := rewriteWithWorkspaceFactory(ctx, source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	}, factory)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Rewrite() error = %v, want context cancellation", err)
	}
	if state.created.closeCalls != 1 {
		t.Fatalf("workspace Close() calls = %d, want 1", state.created.closeCalls)
	}
	if _, err := os.Stat(state.created.path); !os.IsNotExist(err) {
		t.Fatalf("private workspace remains after cancellation: stat error = %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("output exists after cancellation: stat error = %v", err)
	}
}

func TestRewriteReportsWorkspaceCleanupFailureWithoutLeakingSecret(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := newTestRepository(t)
	secret := "TOPSECRET-cleanup-error"
	writeFixture(t, source, "credentials.txt", secret)
	fixtureGit(t, source, "add", "credentials.txt")
	fixtureGit(t, source, "commit", "-m", "secret")
	output := filepath.Join(t.TempDir(), "cleaned.git")
	factory, state := fakeWorkspaceFactory(t, nil, errors.New("cleanup failed: "+secret))
	_, err := rewriteWithWorkspaceFactory(context.Background(), source, output, Options{
		Action:      ReplaceSecret,
		Secrets:     []string{secret},
		Replacement: "removed",
	}, factory)
	if err == nil || !strings.Contains(err.Error(), "could not clean private rewrite workspace") {
		t.Fatalf("Rewrite() error = %v, want cleanup failure", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("cleanup failure exposed the secret value")
	}
	if state.created.closeCalls != 1 {
		t.Fatalf("workspace Close() calls = %d, want 1", state.created.closeCalls)
	}
}

type fakeWorkspace struct {
	path       string
	closeErr   error
	closeCalls int
}

type workspaceFactoryState struct {
	created *fakeWorkspace
}

func (workspace *fakeWorkspace) Path() string { return workspace.path }

func (workspace *fakeWorkspace) Close() error {
	workspace.closeCalls++
	if workspace.closeErr != nil {
		return workspace.closeErr
	}
	return os.RemoveAll(workspace.path)
}

func fakeWorkspaceFactory(t *testing.T, afterCreate func(), closeErr error) (func(string) (workspaceProvider, error), *workspaceFactoryState) {
	t.Helper()
	state := &workspaceFactoryState{}
	factory := func(parent string) (workspaceProvider, error) {
		path, err := os.MkdirTemp(parent, "rewriter-test-")
		if err != nil {
			return nil, err
		}
		state.created = &fakeWorkspace{path: path, closeErr: closeErr}
		if afterCreate != nil {
			afterCreate()
		}
		return state.created, nil
	}
	return factory, state
}

func newTestRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "source")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatalf("create repository directory: %v", err)
	}
	fixtureGit(t, repo, "init", "-b", "main")
	fixtureGit(t, repo, "config", "user.name", "Test User")
	fixtureGit(t, repo, "config", "user.email", "test@example.invalid")
	return repo
}

func writeFixture(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("local Git fixture command failed: %v", err)
	}
	return string(output)
}

func fixtureBareGit(t *testing.T, gitDir string, args ...string) string {
	t.Helper()
	commandArgs := append([]string{"--git-dir", gitDir}, args...)
	cmd := exec.Command("git", commandArgs...)
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("local bare Git fixture command failed: %v", err)
	}
	return string(output)
}
