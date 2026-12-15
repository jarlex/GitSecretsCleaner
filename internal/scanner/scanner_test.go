package scanner

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanFindsReachableHistoricalBlobWithoutExposingSecret(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	secret := "TOPSECRET-never-print-this"
	writeFile(t, repo, "credentials.txt", "token="+secret+"\n")
	if err := os.Mkdir(filepath.Join(repo, "archive"), 0o700); err != nil {
		t.Fatalf("create archive directory: %v", err)
	}
	writeFile(t, repo, filepath.Join("archive", "credentials-copy.txt"), "token="+secret+"\n")
	fixtureGit(t, repo, "add", "credentials.txt")
	fixtureGit(t, repo, "add", "archive/credentials-copy.txt")
	fixtureGit(t, repo, "commit", "-m", "initial import "+secret)
	oldCommit := strings.TrimSpace(fixtureGit(t, repo, "rev-parse", "HEAD"))
	fixtureGit(t, repo, "branch", "legacy", oldCommit)
	fixtureGit(t, repo, "tag", "-a", "v1", oldCommit, "-m", "release")

	writeFile(t, repo, "credentials.txt", "token=rotated\n")
	fixtureGit(t, repo, "add", "credentials.txt")
	fixtureGit(t, repo, "commit", "-m", "rotate credential")

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if !report.Complete {
		t.Fatalf("Scan() returned incomplete report: %+v", report)
	}
	if len(report.Findings) == 0 {
		t.Fatal("Scan() found no matches in reachable history")
	}

	foundBlobPath := false
	foundBlobCommit := false
	foundCommit := false
	for _, finding := range report.Findings {
		if finding.ObjectType == "blob" && contains(finding.Paths, "credentials.txt") {
			foundBlobPath = true
			if !contains(finding.Paths, "archive/credentials-copy.txt") {
				t.Errorf("blob paths = %v, want both paths sharing the same object", finding.Paths)
			}
			if contains(finding.Commits, oldCommit) {
				foundBlobCommit = true
			}
			if !contains(finding.Refs, "refs/heads/legacy") || !contains(finding.Refs, "refs/tags/v1") {
				t.Errorf("blob refs = %v, want legacy branch and v1 tag", finding.Refs)
			}
		}
		if finding.ObjectType == "commit" && finding.CommitID == oldCommit {
			foundCommit = true
		}
	}
	if !foundBlobPath {
		t.Error("report has no finding for the historical credentials.txt blob")
	}
	if !foundBlobCommit {
		t.Error("report has no commit association for the historical credentials.txt blob")
	}
	if !foundCommit {
		t.Error("report has no finding for the commit that contains the secret-bearing history")
	}

	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatal("report exposed the secret value")
	}
}

func TestScanRejectsEmptySecret(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	if _, err := Scan(context.Background(), repo, []string{""}); err == nil {
		t.Fatal("Scan() error = nil, want empty-secret error")
	}
}

func TestScanMarksMatchingBinaryBlobUnsupported(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	secret := "TOPSECRET-binary"
	content := append([]byte{0x00, 0x01, 0x02}, []byte(secret)...)
	if err := os.WriteFile(filepath.Join(repo, "archive.bin"), content, 0o600); err != nil {
		t.Fatalf("write binary fixture: %v", err)
	}
	fixtureGit(t, repo, "add", "archive.bin")
	fixtureGit(t, repo, "commit", "-m", "binary fixture")

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	for _, finding := range report.Findings {
		if finding.ObjectType == "blob" && contains(finding.Paths, "archive.bin") {
			if !finding.Unsupported {
				t.Fatal("binary blob finding was not marked unsupported")
			}
			if finding.UnsupportedReason == "" {
				t.Fatal("binary blob finding did not explain required remediation")
			}
			return
		}
	}
	t.Fatal("scan report omitted the matching binary blob")
}

func TestScanRedactsSecretFromPathsAndRefs(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	secret := "TOPSECRET-path"
	pathName := "credentials-" + secret + ".txt"
	writeFile(t, repo, pathName, "ordinary content")
	fixtureGit(t, repo, "add", pathName)
	fixtureGit(t, repo, "commit", "-m", "path fixture")
	fixtureGit(t, repo, "branch", "legacy-"+secret)

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatal("report exposed a secret embedded in a path or ref")
	}
	if !strings.Contains(string(encoded), "***REDACTED***") {
		t.Fatal("report did not indicate that sensitive metadata was redacted")
	}
}

func TestScanFindsSecretOnlyInLocalRefName(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	writeFile(t, repo, "file.txt", "clean content")
	fixtureGit(t, repo, "add", "file.txt")
	fixtureGit(t, repo, "commit", "-m", "clean commit")
	secret := "TOPSECRET-ref-only"
	fixtureGit(t, repo, "branch", secret)

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatal("report exposed a secret embedded only in a local ref name")
	}
	for _, finding := range report.Findings {
		if finding.ObjectType == "ref" {
			if !finding.Unsupported {
				t.Fatal("secret-bearing ref finding was not marked unsupported")
			}
			if finding.UnsupportedReason != "secret appears in a reference name; rename the reference before rewriting" {
				t.Fatalf("unsupported reason = %q, want rename guidance", finding.UnsupportedReason)
			}
			if !contains(finding.Refs, "refs/heads/***REDACTED***") {
				t.Fatalf("ref finding did not report sanitized reference: %v", finding.Refs)
			}
			return
		}
	}
	t.Fatal("scan report omitted a secret found only in a local ref name")
}

func TestScanFindsSecretInUnbornSymbolicHeadTarget(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	secret := "TOPSECRET-unborn-branch"
	fixtureGit(t, repo, "symbolic-ref", "HEAD", "refs/heads/"+secret)

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if !report.Complete {
		t.Fatalf("unborn repository scan is incomplete: %+v", report)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	if strings.Contains(string(encoded), secret) {
		t.Fatal("report exposed a secret embedded in an unborn HEAD target")
	}
	for _, finding := range report.Findings {
		if finding.ObjectType == "ref" && contains(finding.Refs, "HEAD -> refs/heads/***REDACTED***") {
			return
		}
	}
	t.Fatal("scan report omitted a secret found only in the unborn HEAD target")
}

func TestScanDoesNotEchoSecretInInvalidRepositoryPathError(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	secret := "TOPSECRET-repo-path"
	repoPath := filepath.Join(t.TempDir(), secret)
	_, err := Scan(context.Background(), repoPath, []string{secret})
	if err == nil {
		t.Fatal("Scan() error = nil, want invalid repository error")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("Scan() error exposed a secret from the repository path")
	}
}

func TestScanStopsAtOversizedObjectAndReportsIncomplete(t *testing.T) {
	if testing.Short() {
		t.Skip("requires large local Git object")
	}
	repo := initRepository(t)
	content := strings.Repeat("x", maxObjectBytes+1)
	writeFile(t, repo, "large.txt", content)
	fixtureGit(t, repo, "add", "large.txt")
	fixtureGit(t, repo, "commit", "-m", "large object")

	report, err := Scan(context.Background(), repo, []string{"not-present"})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if report.Complete {
		t.Fatal("oversized object produced a complete scan report")
	}
	if len(report.Issues) == 0 {
		t.Fatal("incomplete scan report has no issue explaining the limit")
	}
}

func TestScanMarksShallowRepositoryIncomplete(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	source := initRepository(t)
	writeFile(t, source, "history.txt", "historical secret")
	fixtureGit(t, source, "add", "history.txt")
	fixtureGit(t, source, "commit", "-m", "old history")
	writeFile(t, source, "history.txt", "clean")
	fixtureGit(t, source, "add", "history.txt")
	fixtureGit(t, source, "commit", "-m", "clean history")

	cloneParent := t.TempDir()
	shallow := filepath.Join(cloneParent, "shallow")
	fixtureGit(t, cloneParent, "clone", "--depth=1", localFileURL(source), shallow)
	report, err := Scan(context.Background(), shallow, []string{"historical secret"})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if report.Complete {
		t.Fatal("shallow clone produced a complete scan report")
	}
}

func TestScanMarksPromisorRepositoryIncompleteWithoutFetching(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	writeFile(t, repo, "file.txt", "content")
	fixtureGit(t, repo, "add", "file.txt")
	fixtureGit(t, repo, "commit", "-m", "initial")
	fixtureGit(t, repo, "config", "remote.origin.promisor", "true")

	report, err := Scan(context.Background(), repo, []string{"content"})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if report.Complete {
		t.Fatal("promisor repository produced a complete scan report")
	}
	if !contains(report.Issues, "repository is configured with a promisor remote; full history is not guaranteed") {
		t.Fatalf("report issues = %v, want explicit partial-history warning", report.Issues)
	}
}

func TestScanIncludesDetachedHeadNotReachableFromAnyRef(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	secret := "TOPSECRET-detached-head"
	writeFile(t, repo, "credentials.txt", secret)
	fixtureGit(t, repo, "add", "credentials.txt")
	fixtureGit(t, repo, "commit", "-m", "detached secret")
	commitID := strings.TrimSpace(fixtureGit(t, repo, "rev-parse", "HEAD"))
	fixtureGit(t, repo, "checkout", "--detach", commitID)
	fixtureGit(t, repo, "branch", "-D", "main")

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	for _, finding := range report.Findings {
		if finding.ObjectType == "blob" && contains(finding.Commits, commitID) && contains(finding.Refs, "HEAD") {
			return
		}
	}
	t.Fatal("scan report omitted reachable history from detached HEAD")
}

func TestScanIgnoresReplaceRefsWhenTraversingOriginalHistory(t *testing.T) {
	if testing.Short() {
		t.Skip("requires local Git integration")
	}
	repo := initRepository(t)
	secret := "TOPSECRET-before-replace"
	writeFile(t, repo, "credentials.txt", secret)
	fixtureGit(t, repo, "add", "credentials.txt")
	fixtureGit(t, repo, "commit", "-m", "secret-bearing commit")
	oldCommit := strings.TrimSpace(fixtureGit(t, repo, "rev-parse", "HEAD"))
	fixtureGit(t, repo, "branch", "legacy", oldCommit)
	writeFile(t, repo, "credentials.txt", "clean")
	fixtureGit(t, repo, "add", "credentials.txt")
	fixtureGit(t, repo, "commit", "-m", "clean replacement commit")
	cleanCommit := strings.TrimSpace(fixtureGit(t, repo, "rev-parse", "HEAD"))
	fixtureGit(t, repo, "replace", oldCommit, cleanCommit)

	report, err := Scan(context.Background(), repo, []string{secret})
	if err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	for _, finding := range report.Findings {
		if finding.ObjectType == "blob" && contains(finding.Commits, oldCommit) {
			return
		}
	}
	t.Fatal("scan report omitted the original commit containing the matched blob")
}

func initRepository(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatalf("create repository directory: %v", err)
	}
	fixtureGit(t, repo, "init", "-b", "main")
	fixtureGit(t, repo, "config", "user.name", "Test User")
	fixtureGit(t, repo, "config", "user.email", "test@example.invalid")
	return repo
}

func writeFile(t *testing.T, repo, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repo, name), []byte(content), 0o600); err != nil {
		t.Fatalf("write test file: %v", err)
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

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func localFileURL(filePath string) string {
	abs, err := filepath.Abs(filePath)
	if err != nil {
		return "file://" + filepath.ToSlash(filePath)
	}
	if filepath.VolumeName(abs) != "" {
		abs = "/" + filepath.ToSlash(abs)
	}
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
}
