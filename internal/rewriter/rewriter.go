package rewriter

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"gitsecretcleaner/internal/scanner"
	"gitsecretcleaner/internal/workspace"
)

// Action selects how the supplied literal secrets are removed from history.
type Action string

const (
	ReplaceSecret Action = "replace-secret"
	RemoveFile    Action = "remove-file"
)

const maxBlobBytes = 64 << 20

var (
	ErrUnsupportedHistory = errors.New("repository contains unsupported history content")
	ErrNoMatchingContent  = errors.New("no matching secret or file path was found")
)

// Options describes one local history rewrite. Secrets are always supplied
// separately from command arguments and are never included in the result.
type Options struct {
	Action      Action
	Secrets     []string
	Replacement string
	RemovePaths []string
}

// Result contains safe summaries of the preflight and post-rewrite scans.
type Result struct {
	OutputPath            string         `json:"output_path"`
	Preflight             scanner.Report `json:"preflight"`
	Verification          scanner.Report `json:"verification"`
	FilesRemoved          int            `json:"files_removed,omitempty"`
	ObjectsRewritten      int            `json:"objects_rewritten"`
	SignaturesInvalidated int            `json:"signatures_invalidated,omitempty"`
}

type treeKey struct {
	hash   plumbing.Hash
	prefix string
}

type treeResult struct {
	hash    plumbing.Hash
	changed bool
	empty   bool
}

type refRecord struct {
	name   plumbing.ReferenceName
	typ    plumbing.ReferenceType
	hash   plumbing.Hash
	target plumbing.ReferenceName
}

type workspaceProvider interface {
	Path() string
	Close() error
}

type engine struct {
	ctx     context.Context
	source  *git.Repository
	target  *git.Repository
	options Options
	needles [][]byte

	objects               map[plumbing.Hash]plumbing.Hash
	active                map[plumbing.Hash]bool
	trees                 map[treeKey]treeResult
	activeTrees           map[treeKey]bool
	removePaths           map[string]struct{}
	removedPaths          map[string]struct{}
	objectsRewritten      int
	signaturesInvalidated int
}

// Rewrite creates a new bare repository at outputPath, rewrites only the new
// copy, verifies the result, and leaves sourcePath untouched. outputPath must
// not already exist and must be outside the source repository.
func Rewrite(ctx context.Context, sourcePath, outputPath string, options Options) (Result, error) {
	return rewriteWithWorkspaceFactory(ctx, sourcePath, outputPath, options, func(parent string) (workspaceProvider, error) {
		return workspace.New(parent)
	})
}

func rewriteWithWorkspaceFactory(ctx context.Context, sourcePath, outputPath string, options Options, createWorkspace func(string) (workspaceProvider, error)) (result Result, retErr error) {
	options, needles, removePaths, err := normalizeOptions(options)
	if err != nil {
		return Result{}, err
	}
	var privateWorkspace workspaceProvider
	defer func() {
		if privateWorkspace != nil {
			if cleanupErr := privateWorkspace.Close(); cleanupErr != nil {
				retErr = errors.Join(retErr, errors.New("could not clean private rewrite workspace"))
			}
		}
		if retErr != nil {
			if errors.Is(retErr, ErrUnsupportedHistory) || errors.Is(retErr, ErrNoMatchingContent) {
				return
			}
			retErr = redactError(retErr, needles, sourcePath, outputPath)
		}
	}()

	sourceRoot, err := resolveRepositoryRoot(ctx, sourcePath)
	if err != nil {
		return Result{}, err
	}
	output, outputParent, err := validateOutputPath(outputPath, sourceRoot, needles)
	if err != nil {
		return Result{}, err
	}
	format, err := gitOutput(ctx, sourceRoot, "rev-parse", "--show-object-format")
	if err != nil || strings.TrimSpace(string(format)) != "sha1" {
		return Result{}, errors.New("this go-git build supports only SHA-1 repositories")
	}

	preflight, err := scanner.Scan(ctx, sourceRoot, options.Secrets)
	if err != nil {
		return Result{}, errors.New("could not scan source history")
	}
	result.Preflight = preflight
	if !preflight.Complete {
		return result, errors.New("source scan is incomplete; rewrite was not started")
	}
	if len(preflight.Findings) == 0 && options.Action != RemoveFile {
		return result, ErrNoMatchingContent
	}
	for _, finding := range preflight.Findings {
		if finding.Unsupported && !unsupportedMatchRemoved(finding, options.Action, removePaths) {
			return result, ErrUnsupportedHistory
		}
	}

	sourceRepo, err := git.PlainOpen(sourceRoot)
	if err != nil {
		return result, errors.New("could not open source repository")
	}
	privateWorkspace, err = createWorkspace(outputParent)
	if err != nil {
		return result, errors.New("could not create private rewrite workspace")
	}
	stagingPath := filepath.Join(privateWorkspace.Path(), "rewritten.git")
	targetRepo, err := git.PlainInit(stagingPath, true)
	if err != nil {
		return result, errors.New("could not create isolated output repository")
	}

	engine := &engine{
		ctx:          ctx,
		source:       sourceRepo,
		target:       targetRepo,
		options:      options,
		needles:      needles,
		objects:      make(map[plumbing.Hash]plumbing.Hash),
		active:       make(map[plumbing.Hash]bool),
		trees:        make(map[treeKey]treeResult),
		activeTrees:  make(map[treeKey]bool),
		removePaths:  removePaths,
		removedPaths: make(map[string]struct{}),
	}
	refs, err := collectRefs(ctx, sourceRepo)
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return result, errors.New("could not enumerate source refs")
	}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if strings.HasPrefix(ref.name.String(), "refs/replace/") {
			return result, errors.New("replace refs are unsupported; remove them before rewriting")
		}
		if strings.HasPrefix(ref.name.String(), "refs/notes/") {
			return result, errors.New("notes refs are unsupported; export or remove them before rewriting")
		}
		var rewritten *plumbing.Reference
		switch ref.typ {
		case plumbing.SymbolicReference:
			rewritten = plumbing.NewSymbolicReference(ref.name, ref.target)
		case plumbing.HashReference:
			hash, err := engine.rewriteObject(ref.hash)
			if err != nil {
				return result, err
			}
			rewritten = plumbing.NewHashReference(ref.name, hash)
		default:
			return result, errors.New("source contains an unsupported reference type")
		}
		if err := targetRepo.Storer.SetReference(rewritten); err != nil {
			return result, errors.New("could not write an output reference")
		}
	}

	if options.Action == RemoveFile && len(engine.removedPaths) == 0 {
		return result, ErrNoMatchingContent
	}
	if err := verifyIntegrity(ctx, stagingPath); err != nil {
		return result, err
	}
	verification, err := scanner.Scan(ctx, stagingPath, options.Secrets)
	if err != nil {
		return result, errors.New("could not verify rewritten history")
	}
	result.Verification = verification
	if !verification.Complete {
		return result, errors.New("rewritten scan is incomplete; output was not published")
	}
	if len(verification.Findings) != 0 {
		return result, errors.New("secret matches remain after rewrite; output was not published")
	}
	if err := os.Rename(stagingPath, output); err != nil {
		return result, errors.New("could not finalize isolated output repository")
	}
	result.OutputPath = output
	result.FilesRemoved = len(engine.removedPaths)
	result.ObjectsRewritten = engine.objectsRewritten
	result.SignaturesInvalidated = engine.signaturesInvalidated
	return result, nil
}

func unsupportedMatchRemoved(finding scanner.Finding, action Action, removePaths map[string]struct{}) bool {
	if action != RemoveFile || finding.ObjectType != "blob" || len(finding.Paths) == 0 {
		return false
	}
	for _, findingPath := range finding.Paths {
		if _, remove := removePaths[findingPath]; !remove {
			return false
		}
	}
	return true
}

func normalizeOptions(options Options) (Options, [][]byte, map[string]struct{}, error) {
	if options.Action != ReplaceSecret && options.Action != RemoveFile {
		return Options{}, nil, nil, errors.New("rewrite action must be replace-secret or remove-file")
	}
	if len(options.Secrets) == 0 {
		return Options{}, nil, nil, errors.New("at least one secret is required")
	}
	secrets := make([]string, 0, len(options.Secrets))
	seen := make(map[string]struct{}, len(options.Secrets))
	for _, secret := range options.Secrets {
		if secret == "" || strings.ContainsAny(secret, "\r\n") {
			return Options{}, nil, nil, errors.New("secrets must be non-empty single-line values")
		}
		if _, exists := seen[secret]; exists {
			continue
		}
		seen[secret] = struct{}{}
		secrets = append(secrets, secret)
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	needles := make([][]byte, 0, len(secrets))
	for _, secret := range secrets {
		needles = append(needles, []byte(secret))
	}
	options.Secrets = secrets
	if options.Action == ReplaceSecret {
		if strings.ContainsAny(options.Replacement, "\r\n") {
			return Options{}, nil, nil, errors.New("replacement must be a single-line value")
		}
		for _, secret := range secrets {
			if strings.Contains(options.Replacement, secret) {
				return Options{}, nil, nil, errors.New("replacement must not contain a secret")
			}
		}
		if len(options.RemovePaths) != 0 {
			return Options{}, nil, nil, errors.New("remove paths are only valid for remove-file")
		}
		return options, needles, nil, nil
	}
	if len(options.RemovePaths) == 0 {
		return Options{}, nil, nil, errors.New("remove-file requires at least one path")
	}
	removePaths := make(map[string]struct{}, len(options.RemovePaths))
	for _, requested := range options.RemovePaths {
		if !validRemovePath(requested) {
			return Options{}, nil, nil, errors.New("remove paths must be repository-relative file paths")
		}
		removePaths[requested] = struct{}{}
	}
	return options, needles, removePaths, nil
}

func validRemovePath(value string) bool {
	if value == "" || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") || path.Clean(value) != value {
		return false
	}
	for _, component := range strings.Split(value, "/") {
		if component == "." || component == ".." || component == ".git" {
			return false
		}
	}
	return true
}

func resolveRepositoryRoot(ctx context.Context, sourcePath string) (string, error) {
	abs, err := filepath.Abs(sourcePath)
	if err != nil {
		return "", errors.New("could not resolve source repository path")
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", errors.New("source repository must be a local directory")
	}
	bareOutput, err := gitOutput(ctx, abs, "rev-parse", "--is-bare-repository")
	if err != nil {
		return "", errors.New("source directory is not a Git repository")
	}
	rootArgument := "--show-toplevel"
	if strings.TrimSpace(string(bareOutput)) == "true" {
		rootArgument = "--absolute-git-dir"
	}
	rootOutput, err := gitOutput(ctx, abs, "rev-parse", rootArgument)
	if err != nil {
		return "", errors.New("could not resolve Git repository root")
	}
	root, err := filepath.EvalSymlinks(strings.TrimSpace(string(rootOutput)))
	if err != nil {
		return "", errors.New("could not resolve Git repository root")
	}
	return root, nil
}

func validateOutputPath(outputPath, sourceRoot string, needles [][]byte) (string, string, error) {
	if strings.TrimSpace(outputPath) == "" {
		return "", "", errors.New("output path is required")
	}
	outputAbs, err := filepath.Abs(outputPath)
	if err != nil {
		return "", "", errors.New("could not resolve output path")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(outputAbs))
	if err != nil {
		return "", "", errors.New("output parent directory must exist")
	}
	parentInfo, err := os.Stat(parent)
	if err != nil || !parentInfo.IsDir() {
		return "", "", errors.New("output parent must be a directory")
	}
	output := filepath.Join(parent, filepath.Base(outputAbs))
	if _, err := os.Lstat(output); err == nil {
		return "", "", errors.New("output path already exists")
	} else if !os.IsNotExist(err) {
		return "", "", errors.New("could not inspect output path")
	}
	relative, err := filepath.Rel(sourceRoot, output)
	if err != nil || relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		return "", "", errors.New("output must be outside the source repository")
	}
	for _, needle := range needles {
		if bytes.Contains([]byte(output), needle) {
			return "", "", errors.New("output path must not contain a secret value")
		}
	}
	return output, parent, nil
}

func collectRefs(ctx context.Context, repo *git.Repository) ([]refRecord, error) {
	refs := make(map[string]refRecord)
	iter, err := repo.References()
	if err != nil {
		return nil, err
	}
	if err := iter.ForEach(func(ref *plumbing.Reference) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		refs[ref.Name().String()] = refRecordFrom(ref)
		return nil
	}); err != nil {
		return nil, err
	}
	if head, err := repo.Reference(plumbing.HEAD, false); err == nil {
		refs[head.Name().String()] = refRecordFrom(head)
	}
	result := make([]refRecord, 0, len(refs))
	for _, ref := range refs {
		result = append(result, ref)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].name.String() < result[j].name.String() })
	return result, nil
}

func refRecordFrom(ref *plumbing.Reference) refRecord {
	return refRecord{name: ref.Name(), typ: ref.Type(), hash: ref.Hash(), target: ref.Target()}
}

func (e *engine) rewriteObject(hash plumbing.Hash) (plumbing.Hash, error) {
	if err := e.ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	if mapped, exists := e.objects[hash]; exists {
		return mapped, nil
	}
	if e.active[hash] {
		return plumbing.ZeroHash, errors.New("cyclic object graph is unsupported")
	}
	e.active[hash] = true
	defer delete(e.active, hash)
	encoded, err := e.source.Storer.EncodedObject(plumbing.AnyObject, hash)
	if err != nil {
		return plumbing.ZeroHash, errors.New("source reference points to a missing object")
	}
	var rewritten plumbing.Hash
	switch encoded.Type() {
	case plumbing.CommitObject:
		rewritten, err = e.rewriteCommit(hash)
	case plumbing.TagObject:
		rewritten, err = e.rewriteTag(hash)
	case plumbing.TreeObject:
		result, treeErr := e.rewriteTree(hash, "")
		rewritten, err = result.hash, treeErr
	case plumbing.BlobObject:
		rewritten, err = e.rewriteBlob(hash, true)
	default:
		err = errors.New("reference points to an unsupported Git object type")
	}
	if err != nil {
		return plumbing.ZeroHash, err
	}
	e.objects[hash] = rewritten
	return rewritten, nil
}

func (e *engine) rewriteBlob(oldHash plumbing.Hash, allowReplace bool) (plumbing.Hash, error) {
	if err := e.ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	blob, err := object.GetBlob(e.source.Storer, oldHash)
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not read source blob")
	}
	reader, err := blob.Reader()
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not read source blob")
	}
	content, readErr := io.ReadAll(io.LimitReader(contextReader{ctx: e.ctx, reader: reader}, maxBlobBytes+1))
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil || len(content) > maxBlobBytes {
		return plumbing.ZeroHash, errors.New("blob exceeds the rewrite size limit or could not be read")
	}
	updated, changed := e.replaceBytes(content)
	if changed && !allowReplace {
		return plumbing.ZeroHash, errors.New("secret occurs in an unsupported symbolic-link target")
	}
	if mapped, exists := e.objects[oldHash]; exists {
		return mapped, nil
	}
	var newHash plumbing.Hash
	if changed {
		newHash, err = storeObject(e.target, plumbing.BlobObject, updated)
	} else {
		newHash, err = e.copyObject(plumbing.BlobObject, oldHash)
	}
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if newHash != oldHash {
		e.objectsRewritten++
	}
	e.objects[oldHash] = newHash
	return newHash, nil
}

func (e *engine) rewriteTree(oldHash plumbing.Hash, prefix string) (treeResult, error) {
	if err := e.ctx.Err(); err != nil {
		return treeResult{}, err
	}
	key := treeKey{hash: oldHash}
	if e.options.Action == RemoveFile {
		key.prefix = prefix
	}
	if cached, exists := e.trees[key]; exists {
		return cached, nil
	}
	if e.activeTrees[key] {
		return treeResult{}, errors.New("cyclic tree graph is unsupported")
	}
	e.activeTrees[key] = true
	defer delete(e.activeTrees, key)
	tree, err := e.source.TreeObject(oldHash)
	if err != nil {
		return treeResult{}, errors.New("could not read source tree")
	}
	entries := make([]object.TreeEntry, 0, len(tree.Entries))
	changed := false
	for _, original := range tree.Entries {
		if err := e.ctx.Err(); err != nil {
			return treeResult{}, err
		}
		fullPath := joinGitPath(prefix, original.Name)
		entry := original
		if original.Mode == filemode.Dir {
			child, err := e.rewriteTree(original.Hash, fullPath)
			if err != nil {
				return treeResult{}, err
			}
			if child.changed && child.empty {
				changed = true
				continue
			}
			entry.Hash = child.hash
			changed = changed || child.changed
			entries = append(entries, entry)
			continue
		}
		if e.options.Action == RemoveFile {
			if _, remove := e.removePaths[fullPath]; remove && original.Mode != filemode.Submodule {
				e.removedPaths[fullPath] = struct{}{}
				changed = true
				continue
			}
		}
		switch original.Mode {
		case filemode.Regular, filemode.Executable:
			entry.Hash, err = e.rewriteBlob(original.Hash, true)
		case filemode.Symlink:
			entry.Hash, err = e.rewriteBlob(original.Hash, false)
		case filemode.Submodule:
			entry.Hash = original.Hash
		default:
			err = errors.New("tree contains an unsupported file mode")
		}
		if err != nil {
			return treeResult{}, err
		}
		changed = changed || entry.Hash != original.Hash
		entries = append(entries, entry)
	}
	if !changed {
		hash, err := e.copyObject(plumbing.TreeObject, oldHash)
		if err != nil {
			return treeResult{}, err
		}
		result := treeResult{hash: hash, empty: len(entries) == 0}
		e.trees[key] = result
		return result, nil
	}
	if len(entries) == 0 && prefix != "" {
		result := treeResult{changed: true, empty: true}
		e.trees[key] = result
		return result, nil
	}
	sort.Sort(object.TreeEntrySorter(entries))
	newTree := &object.Tree{Entries: entries}
	encoded := e.target.Storer.NewEncodedObject()
	if err := newTree.Encode(encoded); err != nil {
		return treeResult{}, errors.New("could not encode rewritten tree")
	}
	newHash, err := e.target.Storer.SetEncodedObject(encoded)
	if err != nil {
		return treeResult{}, errors.New("could not store rewritten tree")
	}
	e.objectsRewritten++
	result := treeResult{hash: newHash, changed: true, empty: len(entries) == 0}
	e.trees[key] = result
	return result, nil
}

func (e *engine) rewriteCommit(oldHash plumbing.Hash) (plumbing.Hash, error) {
	if err := e.ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	if mapped, exists := e.objects[oldHash]; exists {
		return mapped, nil
	}
	commit, err := e.source.CommitObject(oldHash)
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not read source commit")
	}
	newTree, err := e.rewriteTree(commit.TreeHash, "")
	if err != nil {
		return plumbing.ZeroHash, err
	}
	changed := newTree.hash != commit.TreeHash
	parents := make([]plumbing.Hash, len(commit.ParentHashes))
	for index, parentHash := range commit.ParentHashes {
		if err := e.ctx.Err(); err != nil {
			return plumbing.ZeroHash, err
		}
		newParent, err := e.rewriteObject(parentHash)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		parents[index] = newParent
		changed = changed || newParent != parentHash
	}
	updated := *commit
	updated.TreeHash = newTree.hash
	updated.ParentHashes = parents
	updated.Message, changed = e.replaceString(updated.Message, changed)
	updated.Author.Name, changed = e.replaceString(updated.Author.Name, changed)
	updated.Author.Email, changed = e.replaceString(updated.Author.Email, changed)
	updated.Committer.Name, changed = e.replaceString(updated.Committer.Name, changed)
	updated.Committer.Email, changed = e.replaceString(updated.Committer.Email, changed)
	updated.ExtraHeaders = append([]object.ExtraHeader(nil), commit.ExtraHeaders...)
	for index := range updated.ExtraHeaders {
		updated.ExtraHeaders[index].Value, changed = e.replaceString(updated.ExtraHeaders[index].Value, changed)
	}
	if commit.MergeTag != "" && changed {
		return plumbing.ZeroHash, errors.New("rewriting a merge commit with an embedded mergetag is unsupported")
	}
	if !changed {
		newHash, err := e.copyObject(plumbing.CommitObject, oldHash)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		e.objects[oldHash] = newHash
		return newHash, nil
	}
	if updated.PGPSignature != "" {
		e.signaturesInvalidated++
		updated.PGPSignature = ""
	}
	encoded := e.target.Storer.NewEncodedObject()
	if err := updated.Encode(encoded); err != nil {
		return plumbing.ZeroHash, errors.New("could not encode rewritten commit")
	}
	newHash, err := e.target.Storer.SetEncodedObject(encoded)
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not store rewritten commit")
	}
	e.objectsRewritten++
	e.objects[oldHash] = newHash
	return newHash, nil
}

func (e *engine) rewriteTag(oldHash plumbing.Hash) (plumbing.Hash, error) {
	if err := e.ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	if mapped, exists := e.objects[oldHash]; exists {
		return mapped, nil
	}
	tag, err := e.source.TagObject(oldHash)
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not read source tag")
	}
	targetHash, err := e.rewriteObject(tag.Target)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	updated := *tag
	updated.Target = targetHash
	changed := targetHash != tag.Target
	updated.Name, changed = e.replaceString(updated.Name, changed)
	updated.Message, changed = e.replaceString(updated.Message, changed)
	updated.Tagger.Name, changed = e.replaceString(updated.Tagger.Name, changed)
	updated.Tagger.Email, changed = e.replaceString(updated.Tagger.Email, changed)
	if !changed {
		newHash, err := e.copyObject(plumbing.TagObject, oldHash)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		e.objects[oldHash] = newHash
		return newHash, nil
	}
	if updated.PGPSignature != "" {
		e.signaturesInvalidated++
		updated.PGPSignature = ""
	}
	encoded := e.target.Storer.NewEncodedObject()
	if err := updated.Encode(encoded); err != nil {
		return plumbing.ZeroHash, errors.New("could not encode rewritten tag")
	}
	newHash, err := e.target.Storer.SetEncodedObject(encoded)
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not store rewritten tag")
	}
	e.objectsRewritten++
	e.objects[oldHash] = newHash
	return newHash, nil
}

func (e *engine) copyObject(objectType plumbing.ObjectType, hash plumbing.Hash) (plumbing.Hash, error) {
	if err := e.ctx.Err(); err != nil {
		return plumbing.ZeroHash, err
	}
	sourceObject, err := e.source.Storer.EncodedObject(objectType, hash)
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not copy a source object")
	}
	if sourceObject.Size() > maxBlobBytes {
		return plumbing.ZeroHash, errors.New("Git object exceeds the rewrite size limit")
	}
	reader, err := sourceObject.Reader()
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not read a source object")
	}
	defer reader.Close()
	targetObject := e.target.Storer.NewEncodedObject()
	targetObject.SetType(sourceObject.Type())
	targetObject.SetSize(sourceObject.Size())
	writer, err := targetObject.Writer()
	if err != nil {
		return plumbing.ZeroHash, errors.New("could not write a target object")
	}
	if _, err := io.Copy(writer, contextReader{ctx: e.ctx, reader: reader}); err != nil {
		_ = writer.Close()
		return plumbing.ZeroHash, errors.New("could not copy a source object")
	}
	if err := writer.Close(); err != nil {
		return plumbing.ZeroHash, errors.New("could not finish a copied object")
	}
	return e.target.Storer.SetEncodedObject(targetObject)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}

func storeObject(repo *git.Repository, objectType plumbing.ObjectType, data []byte) (plumbing.Hash, error) {
	encoded := repo.Storer.NewEncodedObject()
	encoded.SetType(objectType)
	encoded.SetSize(int64(len(data)))
	writer, err := encoded.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := writer.Write(data); err != nil {
		_ = writer.Close()
		return plumbing.ZeroHash, err
	}
	if err := writer.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(encoded)
}

func (e *engine) replaceBytes(value []byte) ([]byte, bool) {
	if e.options.Action != ReplaceSecret {
		return value, false
	}
	updated := value
	for _, needle := range e.needles {
		updated = bytes.ReplaceAll(updated, needle, []byte(e.options.Replacement))
	}
	return updated, !bytes.Equal(value, updated)
}

func (e *engine) replaceString(value string, changed bool) (string, bool) {
	updated, replaced := e.replaceBytes([]byte(value))
	return string(updated), changed || replaced
}

func joinGitPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}

func gitOutput(ctx context.Context, workingDir string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"--no-replace-objects", "--no-lazy-fetch", "--no-optional-locks"}, args...)
	cmd := exec.CommandContext(ctx, "git", commandArgs...)
	cmd.Dir = workingDir
	cmd.Stderr = io.Discard
	output, err := cmd.Output()
	if err != nil {
		return nil, errors.New("Git repository command failed")
	}
	return output, nil
}

func verifyIntegrity(ctx context.Context, repoPath string) error {
	cmd := exec.CommandContext(ctx, "git", "--no-replace-objects", "--no-lazy-fetch", "--no-optional-locks", "fsck", "--full")
	cmd.Dir = repoPath
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return errors.New("output repository failed Git integrity verification")
	}
	return nil
}

func redactError(err error, needles [][]byte, sourcePath, outputPath string) error {
	message := err.Error()
	for _, needle := range needles {
		message = strings.ReplaceAll(message, string(needle), "***REDACTED***")
	}
	message = strings.ReplaceAll(message, sourcePath, "<source>")
	message = strings.ReplaceAll(message, outputPath, "<output>")
	return sanitizedError{message: message, cause: err}
}

type sanitizedError struct {
	message string
	cause   error
}

func (err sanitizedError) Error() string { return err.message }

func (err sanitizedError) Unwrap() error { return err.cause }
