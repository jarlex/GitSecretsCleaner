package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gitsecretcleaner/internal/scanner"
)

func TestRunScanReadsSecretFromStdinAndRedactsOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initTestRepository(t)
	secret := "TOPSECRET-never-print-this"
	if err := os.WriteFile(filepath.Join(repo, "credentials.txt"), []byte("token="+secret), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	gitFixture(t, repo, "add", "credentials.txt")
	gitFixture(t, repo, "commit", "-m", "initial")

	var stdout, stderr bytes.Buffer
	code := run([]string{"scan", "--repo", repo, "--secret-stdin"}, strings.NewReader(secret+"\n"), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() exit code = %d, want 1 for findings", code)
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Fatal("CLI output exposed the secret value")
	}
	if !strings.Contains(stdout.String(), "credentials.txt") {
		t.Fatalf("scan report omitted the matching path: %s", stdout.String())
	}
}

func TestRunDoesNotEchoRejectedSecretArgument(t *testing.T) {
	secret := "TOPSECRET-never-print-this"
	for _, args := range [][]string{
		{"scan", "--repo", ".", "--secret=" + secret},
		{"scan", "--repo", ".", "--secret-stdin", secret},
	} {
		var stdout, stderr bytes.Buffer
		code := run(args, strings.NewReader(""), &stdout, &stderr)
		if code != 2 {
			t.Errorf("run() exit code = %d, want 2", code)
		}
		if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
			t.Error("CLI output echoed a rejected secret argument")
		}
	}
}

func TestRunContextCancellationFailsWithoutExposingSecret(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	secret := "TOPSECRET-never-print-this"
	var stdout, stderr bytes.Buffer
	code := runContext(ctx, []string{"scan", "--repo", t.TempDir(), "--secret-stdin"}, strings.NewReader(secret+"\n"), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("runContext() exit code = %d, want 2", code)
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Fatal("cancelled scan output exposed the secret value")
	}
}

func TestRunRejectsCharacterDeviceForSecretInput(t *testing.T) {
	device, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatalf("open null device: %v", err)
	}
	defer device.Close()
	if !inputIsCharacterDevice(device) {
		t.Skip("platform does not expose the null device as a character device")
	}
	var stdout, stderr bytes.Buffer
	code := runContext(context.Background(), []string{"scan", "--repo", "local", "--secret-stdin"}, device, &stdout, &stderr)
	if code != 2 {
		t.Fatalf("runContext() exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "interactive hidden secret input is not available") {
		t.Fatalf("stderr = %q, want safe terminal-input diagnostic", stderr.String())
	}
}

func TestRunScanFailureDoesNotExposeSecretFromRepositoryPath(t *testing.T) {
	secret := "TOPSECRET-repo-path"
	repoPath := filepath.Join(t.TempDir(), secret)
	var stdout, stderr bytes.Buffer
	code := run([]string{"scan", "--repo", repoPath, "--secret-stdin"}, strings.NewReader(secret+"\n"), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("run() exit code = %d, want 2", code)
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Fatal("scan failure output exposed a value from the repository path or secret input")
	}
}

func TestIncompleteScanReportUsesErrorExitCode(t *testing.T) {
	secret := "TOPSECRET-never-print-this"
	var stdout, stderr bytes.Buffer
	scan := func(context.Context, string, []string) (scanner.Report, error) {
		return scanner.Report{Complete: false, Findings: []scanner.Finding{}, Issues: []string{"scan stopped at configured bound"}}, nil
	}
	code := runScanWith(scan, context.Background(), []string{"--repo", "local", "--secret-stdin"}, strings.NewReader(secret+"\n"), &stdout, &stderr)
	if code != 2 {
		t.Fatalf("runScanWith() exit code = %d, want 2", code)
	}
	if !strings.Contains(stdout.String(), `"complete": false`) {
		t.Fatalf("incomplete result was not emitted: %s", stdout.String())
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Fatal("incomplete scan output exposed the secret value")
	}
}

func initTestRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatalf("create repository directory: %v", err)
	}
	gitFixture(t, repo, "init", "-b", "main")
	gitFixture(t, repo, "config", "user.name", "Test User")
	gitFixture(t, repo, "config", "user.email", "test@example.invalid")
	return repo
}

func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("local Git fixture command failed: %v", err)
	}
	return string(output)
}
