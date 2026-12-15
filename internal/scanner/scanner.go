package scanner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

const maxObjectBytes = 64 << 20
const maxTotalObjectBytes = 1 << 30
const maxTreeIndexBytes = 128 << 20
const maxGitOutputBytes = 64 << 20
const maxReachableObjects = 250_000

// Report describes literal matches in objects reachable from repository refs.
// Secret values are never included in the report.
type Report struct {
	Complete       bool      `json:"complete"`
	RefsScanned    int       `json:"refs_scanned"`
	ObjectsScanned int       `json:"objects_scanned"`
	Findings       []Finding `json:"findings"`
	Issues         []string  `json:"issues,omitempty"`
}

// Finding identifies a reachable Git object containing one or more requested
// literal values, without retaining those values.
type Finding struct {
	ObjectID          string   `json:"object_id"`
	ObjectType        string   `json:"object_type"`
	CommitID          string   `json:"commit_id,omitempty"`
	Commits           []string `json:"commits,omitempty"`
	Paths             []string `json:"paths,omitempty"`
	Refs              []string `json:"refs"`
	Matches           int      `json:"matches"`
	Unsupported       bool     `json:"unsupported,omitempty"`
	UnsupportedReason string   `json:"unsupported_reason,omitempty"`
}

type objectInfo struct {
	refs  map[string]struct{}
	paths map[string]struct{}
}

type scanIndex struct {
	commitTrees map[string]string
	trees       map[string][]treeEntry
}

type treeEntry struct {
	name string
	oid  string
	kind string
}

// Scan searches objects reachable from all refs in repoPath for exact,
// case-sensitive byte sequences. It scans blob, commit, tag, and tree objects.
// Objects larger than the fixed safety limit are skipped and make the result
// incomplete rather than being treated as clean.
func Scan(ctx context.Context, repoPath string, secrets []string) (Report, error) {
	if strings.TrimSpace(repoPath) == "" {
		return Report{}, errors.New("repository path is required")
	}
	needles := uniqueSecrets(secrets)
	if len(needles) == 0 {
		return Report{}, errors.New("at least one non-empty secret is required")
	}
	for _, secret := range needles {
		if len(secret) == 0 {
			return Report{}, errors.New("secret values must not be empty")
		}
	}

	if _, err := runGit(ctx, repoPath, "rev-parse", "--git-dir"); err != nil {
		return Report{}, errors.New("could not open the Git repository")
	}

	report := Report{Complete: true, Findings: []Finding{}}
	shallow, err := runGit(ctx, repoPath, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return Report{}, errors.New("could not determine whether repository history is shallow")
	}
	if strings.TrimSpace(string(shallow)) == "true" {
		report.Complete = false
		report.Issues = append(report.Issues, "shallow repository history is incomplete")
	}
	promisorConfig, hasPromisorConfig, err := runGitOptional(ctx, repoPath, "config", "--local", "--name-only", "--get-regexp", `^(extensions\.partialclone|remote\..*\.(promisor|partialclonefilter))$`)
	if err != nil {
		return Report{}, errors.New("could not determine whether repository history is partial")
	}
	if hasPromisorConfig && len(bytes.TrimSpace(promisorConfig)) > 0 {
		report.Complete = false
		report.Issues = append(report.Issues, "repository is configured with a promisor remote; full history is not guaranteed")
	}
	refOutput, err := runGit(ctx, repoPath, "for-each-ref", "--format=%(refname)%09%(objectname)")
	if err != nil {
		return Report{}, errors.New("could not enumerate repository refs")
	}
	refs, err := parseRefs(refOutput)
	if err != nil {
		return Report{}, errors.New("could not parse repository refs")
	}
	symbolicHead, isSymbolicHead, err := runGitOptional(ctx, repoPath, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		report.Complete = false
		report.Issues = append(report.Issues, "could not inspect symbolic HEAD")
	} else if isSymbolicHead {
		target := strings.TrimSpace(string(symbolicHead))
		targetIsRef := false
		for _, ref := range refs {
			if ref.name == target {
				targetIsRef = true
				break
			}
		}
		matches := countMatches([]byte(target), needles)
		if matches > 0 && !targetIsRef {
			report.Findings = append(report.Findings, Finding{
				ObjectType:        "ref",
				Refs:              []string{"HEAD -> " + redact(target, needles)},
				Matches:           matches,
				Unsupported:       true,
				UnsupportedReason: "secret appears in an unborn symbolic HEAD target; rename the target before rewriting",
			})
		}
	}
	for _, ref := range refs {
		matches := countMatches([]byte(ref.name), needles)
		if matches > 0 {
			report.Findings = append(report.Findings, Finding{
				ObjectID:          ref.oid,
				ObjectType:        "ref",
				Refs:              []string{redact(ref.name, needles)},
				Matches:           matches,
				Unsupported:       true,
				UnsupportedReason: "secret appears in a reference name; rename the reference before rewriting",
			})
		}
	}

	objects := make(map[string]*objectInfo)
	addObject := func(oid, ref, path string) {
		info := objects[oid]
		if info == nil {
			if len(objects) >= maxReachableObjects {
				report.Complete = false
				if len(report.Issues) == 0 || report.Issues[len(report.Issues)-1] != "repository exceeds the object-count scan limit" {
					report.Issues = append(report.Issues, "repository exceeds the object-count scan limit")
				}
				return
			}
			info = &objectInfo{refs: make(map[string]struct{}), paths: make(map[string]struct{})}
			objects[oid] = info
		}
		if ref != "" {
			info.refs[ref] = struct{}{}
		}
		if path != "" {
			info.paths[path] = struct{}{}
		}
	}

	for _, ref := range refs {
		addObject(ref.oid, ref.name, "")
		output, err := runGit(ctx, repoPath, "rev-list", "--objects", "-z", ref.oid)
		if err != nil {
			report.Complete = false
			report.Issues = append(report.Issues, "could not traverse ref "+redact(ref.name, needles))
			continue
		}
		for oid, path := range parseObjectList(output) {
			addObject(oid, ref.name, path)
		}
	}
	if headOutput, headErr := runGit(ctx, repoPath, "rev-parse", "--verify", "HEAD"); headErr != nil {
		if len(refs) > 0 {
			report.Complete = false
			report.Issues = append(report.Issues, "could not resolve repository HEAD")
		}
	} else {
		headID := strings.TrimSpace(string(headOutput))
		if !validObjectID(headID) {
			return Report{}, errors.New("Git returned an invalid HEAD object id")
		}
		if _, alreadyReachable := objects[headID]; !alreadyReachable {
			report.RefsScanned++
			addObject(headID, "HEAD", "")
			output, err := runGit(ctx, repoPath, "rev-list", "--objects", "-z", "HEAD")
			if err != nil {
				report.Complete = false
				report.Issues = append(report.Issues, "could not traverse detached HEAD")
			} else {
				for oid, path := range parseObjectList(output) {
					addObject(oid, "HEAD", path)
				}
			}
		}
	}
	report.RefsScanned += len(refs)

	ids := make([]string, 0, len(objects))
	for oid := range objects {
		ids = append(ids, oid)
	}
	sort.Strings(ids)
	index := scanIndex{
		commitTrees: make(map[string]string),
		trees:       make(map[string][]treeEntry),
	}
	if err := scanObjects(ctx, repoPath, ids, objects, needles, &index, &report); err != nil {
		return report, err
	}
	populateBlobLocations(objects, needles, &index, &report)
	sort.SliceStable(report.Findings, func(i, j int) bool {
		if report.Findings[i].ObjectID == report.Findings[j].ObjectID {
			return report.Findings[i].ObjectType < report.Findings[j].ObjectType
		}
		return report.Findings[i].ObjectID < report.Findings[j].ObjectID
	})
	sort.Strings(report.Issues)
	return report, nil
}

type ref struct {
	name string
	oid  string
}

func parseRefs(output []byte) ([]ref, error) {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) == 1 && lines[0] == "" {
		return nil, nil
	}
	refs := make([]ref, 0, len(lines))
	for _, line := range lines {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 || parts[0] == "" || !validObjectID(parts[1]) {
			return nil, errors.New("invalid ref record")
		}
		refs = append(refs, ref{name: parts[0], oid: parts[1]})
	}
	return refs, nil
}

func parseObjectList(output []byte) map[string]string {
	objects := make(map[string]string)
	var current string
	for _, token := range bytes.Split(output, []byte{0}) {
		value := string(token)
		if validObjectID(value) {
			current = value
			if _, exists := objects[current]; !exists {
				objects[current] = ""
			}
			continue
		}
		if current != "" && strings.HasPrefix(value, "path=") {
			objects[current] = strings.TrimPrefix(value, "path=")
		}
	}
	return objects
}

func scanObjects(ctx context.Context, repoPath string, ids []string, objects map[string]*objectInfo, needles [][]byte, index *scanIndex, report *Report) error {
	if len(ids) == 0 {
		return nil
	}
	input := strings.NewReader(strings.Join(ids, "\n") + "\n")
	cmd := exec.CommandContext(ctx, "git", gitInvocationArgs("cat-file", "--batch")...)
	cmd.Dir = repoPath
	cmd.Stdin = input
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("could not read Git objects")
	}
	if err := cmd.Start(); err != nil {
		return errors.New("could not start Git object reader")
	}
	reader := bufio.NewReader(stdout)
	var treeIndexBytes int64
	var scannedObjectBytes int64
	for _, expectedID := range ids {
		header, readErr := reader.ReadString('\n')
		if readErr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return errors.New("could not read Git object metadata")
		}
		fields := strings.Fields(strings.TrimSpace(header))
		if len(fields) != 3 || fields[0] != expectedID {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return errors.New("Git returned invalid object metadata")
		}
		size, parseErr := strconv.ParseInt(fields[2], 10, 64)
		if parseErr != nil || size < 0 {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return errors.New("Git returned an invalid object size")
		}
		if size > maxObjectBytes || scannedObjectBytes+size > maxTotalObjectBytes {
			report.Complete = false
			report.Issues = append(report.Issues, "repository exceeds the object-content scan limit")
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil
		}
		scannedObjectBytes += size
		payload := make([]byte, size)
		if _, err := io.ReadFull(reader, payload); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return errors.New("could not read Git object content")
		}
		if err := consumeObjectTerminator(reader); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return errors.New("could not finish reading Git object")
		}
		report.ObjectsScanned++
		objectType := fields[1]
		if objectType == "commit" {
			if treeID := parseCommitTree(payload); treeID != "" {
				index.commitTrees[expectedID] = treeID
			} else {
				report.Complete = false
				report.Issues = append(report.Issues, "could not read a commit tree")
			}
		}
		if objectType == "tree" {
			treeIndexBytes += int64(len(payload))
			if treeIndexBytes > maxTreeIndexBytes {
				report.Complete = false
				report.Issues = append(report.Issues, "repository exceeds the tree-index memory limit")
			} else if entries, parseErr := parseTreeEntries(payload, len(expectedID)/2); parseErr != nil {
				report.Complete = false
				report.Issues = append(report.Issues, "could not parse a Git tree")
			} else {
				index.trees[expectedID] = entries
			}
		}
		matches := countMatches(payload, needles)
		if matches == 0 {
			continue
		}
		info := objects[expectedID]
		finding := Finding{
			ObjectID:    expectedID,
			ObjectType:  objectType,
			Paths:       sortedRedacted(info.paths, needles),
			Refs:        sortedRedacted(info.refs, needles),
			Matches:     matches,
			Unsupported: objectType == "tree" || (objectType == "blob" && bytes.IndexByte(payload, 0) >= 0),
		}
		if objectType == "tree" {
			finding.UnsupportedReason = "secret appears in Git path metadata; rename or remove the path before rewriting"
		} else if finding.Unsupported {
			finding.UnsupportedReason = "secret appears in a binary blob; manual remediation is required"
		}
		if objectType == "commit" {
			finding.CommitID = expectedID
		}
		report.Findings = append(report.Findings, finding)
	}
	if err := cmd.Wait(); err != nil {
		return errors.New("Git failed while reading repository objects")
	}
	return nil
}

func parseCommitTree(payload []byte) string {
	headerEnd := bytes.Index(payload, []byte("\n\n"))
	if headerEnd < 0 {
		return ""
	}
	for _, line := range bytes.Split(payload[:headerEnd], []byte{'\n'}) {
		if bytes.HasPrefix(line, []byte("tree ")) {
			candidate := string(bytes.TrimPrefix(line, []byte("tree ")))
			if validObjectID(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func parseTreeEntries(payload []byte, hashBytes int) ([]treeEntry, error) {
	entries := make([]treeEntry, 0)
	for offset := 0; offset < len(payload); {
		space := bytes.IndexByte(payload[offset:], ' ')
		if space < 0 {
			return nil, errors.New("malformed tree mode")
		}
		modeEnd := offset + space
		nameStart := modeEnd + 1
		nul := bytes.IndexByte(payload[nameStart:], 0)
		if nul < 0 {
			return nil, errors.New("malformed tree name")
		}
		nameEnd := nameStart + nul
		oidStart := nameEnd + 1
		oidEnd := oidStart + hashBytes
		if oidEnd > len(payload) {
			return nil, errors.New("malformed tree object id")
		}
		mode := string(payload[offset:modeEnd])
		kind := "blob"
		switch mode {
		case "40000":
			kind = "tree"
		case "160000":
			kind = "commit"
		}
		entries = append(entries, treeEntry{
			name: string(payload[nameStart:nameEnd]),
			oid:  hex.EncodeToString(payload[oidStart:oidEnd]),
			kind: kind,
		})
		offset = oidEnd
	}
	return entries, nil
}

func populateBlobLocations(objects map[string]*objectInfo, needles [][]byte, index *scanIndex, report *Report) {
	findingsByBlob := make(map[string]int)
	for position := range report.Findings {
		if report.Findings[position].ObjectType == "blob" {
			findingsByBlob[report.Findings[position].ObjectID] = position
		}
	}
	if len(findingsByBlob) == 0 {
		return
	}
	paths := make(map[string]map[string]struct{}, len(findingsByBlob))
	commits := make(map[string]map[string]struct{}, len(findingsByBlob))
	refs := make(map[string]map[string]struct{}, len(findingsByBlob))
	for oid := range findingsByBlob {
		paths[oid] = make(map[string]struct{})
		commits[oid] = make(map[string]struct{})
		refs[oid] = make(map[string]struct{})
	}
	matchMemo := make(map[string]bool)
	visiting := make(map[string]bool)
	var treeHasMatch func(string) bool
	treeHasMatch = func(treeID string) bool {
		if result, exists := matchMemo[treeID]; exists {
			return result
		}
		if visiting[treeID] {
			report.Complete = false
			report.Issues = append(report.Issues, "cyclic tree reference encountered")
			return false
		}
		entries, exists := index.trees[treeID]
		if !exists {
			report.Complete = false
			report.Issues = append(report.Issues, "a referenced tree could not be inspected")
			return false
		}
		visiting[treeID] = true
		matched := false
		for _, entry := range entries {
			if entry.kind == "blob" {
				if _, exists := findingsByBlob[entry.oid]; exists {
					matched = true
					break
				}
			} else if entry.kind == "tree" && treeHasMatch(entry.oid) {
				matched = true
				break
			}
		}
		delete(visiting, treeID)
		matchMemo[treeID] = matched
		return matched
	}

	for commitID, treeID := range index.commitTrees {
		if !treeHasMatch(treeID) {
			continue
		}
		commitInfo := objects[commitID]
		if commitInfo == nil {
			continue
		}
		for refName := range commitInfo.refs {
			var walk func(string, string, map[string]bool)
			walk = func(currentTree, prefix string, active map[string]bool) {
				if active[currentTree] {
					report.Complete = false
					report.Issues = append(report.Issues, "cyclic tree reference encountered")
					return
				}
				entries, exists := index.trees[currentTree]
				if !exists {
					report.Complete = false
					report.Issues = append(report.Issues, "a referenced tree could not be inspected")
					return
				}
				active[currentTree] = true
				defer delete(active, currentTree)
				for _, entry := range entries {
					path := entry.name
					if prefix != "" {
						path = prefix + "/" + path
					}
					if entry.kind == "tree" {
						if treeHasMatch(entry.oid) {
							walk(entry.oid, path, active)
						}
						continue
					}
					position, matched := findingsByBlob[entry.oid]
					if !matched {
						continue
					}
					findingID := report.Findings[position].ObjectID
					paths[findingID][path] = struct{}{}
					commits[findingID][commitID] = struct{}{}
					refs[findingID][refName] = struct{}{}
				}
			}
			walk(treeID, "", make(map[string]bool))
		}
	}

	for oid, position := range findingsByBlob {
		finding := &report.Findings[position]
		if len(paths[oid]) == 0 {
			report.Complete = false
			report.Issues = append(report.Issues, "could not map a matched blob to a commit and path")
			continue
		}
		finding.Paths = sortedRedacted(paths[oid], needles)
		finding.Commits = sortedKeys(commits[oid])
		finding.Refs = sortedRedacted(refs[oid], needles)
	}
}

func sortedKeys(values map[string]struct{}) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}

func consumeObjectTerminator(reader *bufio.Reader) error {
	terminator, err := reader.ReadByte()
	if err != nil {
		return err
	}
	if terminator != '\n' {
		return errors.New("invalid object terminator")
	}
	return nil
}

func runGit(ctx context.Context, repoPath string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", gitInvocationArgs(args...)...)
	cmd.Dir = repoPath
	var output limitedBuffer
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if err != nil {
		return nil, errors.New("git command failed")
	}
	return output.Bytes(), nil
}

func runGitOptional(ctx context.Context, repoPath string, args ...string) ([]byte, bool, error) {
	cmd := exec.CommandContext(ctx, "git", gitInvocationArgs(args...)...)
	cmd.Dir = repoPath
	var output limitedBuffer
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if err == nil {
		return output.Bytes(), true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return output.Bytes(), false, nil
	}
	return nil, false, errors.New("git configuration query failed")
}

func gitInvocationArgs(args ...string) []string {
	commandArgs := []string{"--no-replace-objects", "--no-lazy-fetch", "--no-optional-locks"}
	return append(commandArgs, args...)
}

type limitedBuffer struct {
	bytes.Buffer
}

func (buffer *limitedBuffer) Write(value []byte) (int, error) {
	remaining := maxGitOutputBytes - buffer.Len()
	if remaining <= 0 {
		return 0, errors.New("Git output limit exceeded")
	}
	if len(value) > remaining {
		written, _ := buffer.Buffer.Write(value[:remaining])
		return written, errors.New("Git output limit exceeded")
	}
	return buffer.Buffer.Write(value)
}

func uniqueSecrets(secrets []string) [][]byte {
	seen := make(map[string]struct{}, len(secrets))
	unique := make([][]byte, 0, len(secrets))
	for _, secret := range secrets {
		if _, exists := seen[secret]; exists {
			continue
		}
		seen[secret] = struct{}{}
		unique = append(unique, []byte(secret))
	}
	return unique
}

func countMatches(payload []byte, needles [][]byte) int {
	count := 0
	for _, needle := range needles {
		count += bytes.Count(payload, needle)
	}
	return count
}

func validObjectID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func sortedRedacted(values map[string]struct{}, needles [][]byte) []string {
	result := make([]string, 0, len(values))
	for value := range values {
		result = append(result, redact(value, needles))
	}
	sort.Strings(result)
	return result
}

func redact(value string, needles [][]byte) string {
	for _, needle := range needles {
		value = strings.ReplaceAll(value, string(needle), "***REDACTED***")
	}
	return value
}
