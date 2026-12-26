package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	gitOutputLimit    = 16 << 20
	gitPathLimit      = 1024
	gitPathsLimit     = 1000
	gitCommandTimeout = 30 * time.Second
)

type gitTreeRequest struct {
	RepoPath string `json:"repo_path"`
}

type gitTreeResponse struct {
	TreeOID string `json:"tree_oid"`
}

type gitPlanRequest struct {
	TrialID  string   `json:"trial_id"`
	RepoPath string   `json:"repo_path"`
	Paths    []string `json:"paths"`
}

type gitVerifyRequest struct {
	TrialID     string   `json:"trial_id"`
	RepoPath    string   `json:"repo_path"`
	Paths       []string `json:"paths"`
	Fingerprint string   `json:"fingerprint"`
}

type gitProposal struct {
	TrialID     string   `json:"trial_id"`
	RepoPath    string   `json:"repo_path"`
	HeadOID     string   `json:"head_oid"`
	TreeOID     string   `json:"tree_oid"`
	Paths       []string `json:"paths"`
	Fingerprint string   `json:"fingerprint"`
}

type gitVerifyResponse struct {
	Verified    bool     `json:"verified"`
	TrialID     string   `json:"trial_id"`
	HeadOID     string   `json:"head_oid"`
	TreeOID     string   `json:"tree_oid"`
	Paths       []string `json:"paths"`
	Fingerprint string   `json:"fingerprint"`
}

type gitIndexEntry struct {
	mode  string
	oid   string
	stage int
	path  string
}

type gitTreeNode struct {
	children map[string]*gitTreeNode
	leaf     *gitIndexEntry
	knownOID string
}

type gitTreeChild struct {
	name string
	node *gitTreeNode
}

type gitFingerprintInput struct {
	TrialID  string   `json:"trial_id"`
	RepoPath string   `json:"repo_path"`
	HeadOID  string   `json:"head_oid"`
	TreeOID  string   `json:"tree_oid"`
	Paths    []string `json:"paths"`
}

func init() {
	register("git-tree", gitTreeHandler)
	register("git-plan", gitPlanHandler)
	register("git-verify", gitVerifyHandler)
}

func gitTreeHandler(_ *Store, raw []byte) (any, error) {
	var req gitTreeRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	root, err := resolveGitRoot(req.RepoPath)
	if err != nil {
		return nil, err
	}
	format, err := gitObjectFormat(root)
	if err != nil {
		return nil, err
	}
	entries, err := gitIndexEntries(root, format)
	if err != nil {
		return nil, err
	}
	if err := rejectIndexConflicts(entries); err != nil {
		return nil, err
	}
	indexFlags, err := gitIndexFlags(root)
	if err != nil {
		return nil, err
	}
	if err := rejectSpecialIndexFlags(indexFlags); err != nil {
		return nil, err
	}
	if err := rejectExternalFilters(root); err != nil {
		return nil, err
	}
	status, err := gitRun(root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=all")
	if err != nil {
		return nil, fmt.Errorf("inspect worktree status: %w", err)
	}
	state, err := parseGitStatus(status)
	if err != nil {
		return nil, err
	}
	if state.dirty {
		return nil, errors.New("worktree has unstaged or untracked changes")
	}
	oid, err := stagedTreeOID(entries, format)
	if err != nil {
		return nil, err
	}
	return gitTreeResponse{TreeOID: oid}, nil
}

func gitPlanHandler(s *Store, raw []byte) (any, error) {
	var req gitPlanRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	proposal, err := buildGitProposal(s, req.TrialID, req.RepoPath, req.Paths)
	if err != nil {
		return nil, err
	}
	return proposal, nil
}

func gitVerifyHandler(s *Store, raw []byte) (any, error) {
	var req gitVerifyRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if !isDigest(req.Fingerprint) {
		return nil, errors.New("fingerprint must be a SHA-256 hex digest from git-plan")
	}
	proposal, err := buildGitProposal(s, req.TrialID, req.RepoPath, req.Paths)
	if err != nil {
		return nil, err
	}
	if proposal.Fingerprint != req.Fingerprint {
		return nil, errors.New("Git proposal changed since approval; run git-plan again")
	}
	return gitVerifyResponse{
		Verified:    true,
		TrialID:     proposal.TrialID,
		HeadOID:     proposal.HeadOID,
		TreeOID:     proposal.TreeOID,
		Paths:       proposal.Paths,
		Fingerprint: proposal.Fingerprint,
	}, nil
}

func buildGitProposal(s *Store, trialID, repoPath string, requestedPaths []string) (gitProposal, error) {
	var out gitProposal
	if s == nil {
		return out, errors.New("store is required")
	}
	if !validID(trialID) {
		return out, errors.New("trial_id must be a valid trial ID")
	}
	r, err := loadRecord(s, trialID)
	if err != nil {
		return out, fmt.Errorf("load accepted trial: %w", err)
	}
	if r.Decision.Verdict != "accept" {
		return out, errors.New("Git proposals require an accepted trial")
	}
	paths, err := normalizeGitPaths(requestedPaths)
	if err != nil {
		return out, err
	}
	root, err := resolveGitRoot(repoPath)
	if err != nil {
		return out, err
	}
	format, err := gitObjectFormat(root)
	if err != nil {
		return out, err
	}
	head, err := gitText(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return out, fmt.Errorf("resolve HEAD commit: %w", err)
	}
	treeHead, err := gitText(root, "rev-parse", "--verify", "HEAD^{tree}")
	if err != nil {
		return out, fmt.Errorf("resolve HEAD tree: %w", err)
	}
	entries, err := gitIndexEntries(root, format)
	if err != nil {
		return out, err
	}
	indexFlags, err := gitIndexFlags(root)
	if err != nil {
		return out, err
	}
	if err := rejectSpecialIndexFlags(indexFlags); err != nil {
		return out, err
	}
	if err := rejectIndexConflicts(entries); err != nil {
		return out, err
	}
	for _, entry := range entries {
		if entry.mode == "160000" {
			return out, fmt.Errorf("Git proposal cannot verify submodule path %q", entry.path)
		}
		if entry.mode == "040000" {
			return out, fmt.Errorf("Git proposal cannot verify sparse index path %q", entry.path)
		}
	}
	if err := rejectExternalFilters(root); err != nil {
		return out, err
	}
	status, err := gitRun(root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--ignore-submodules=all")
	if err != nil {
		return out, fmt.Errorf("inspect worktree status: %w", err)
	}
	staged, err := parseGitStatus(status)
	if err != nil {
		return out, err
	}
	if !slices.Equal(staged.paths, paths) {
		return out, errors.New("paths must exactly list every staged change")
	}
	if staged.dirty {
		return out, errors.New("worktree has unstaged or untracked changes")
	}
	headAfter, err := gitText(root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return out, fmt.Errorf("recheck HEAD commit: %w", err)
	}
	treeHeadAfter, err := gitText(root, "rev-parse", "--verify", "HEAD^{tree}")
	if err != nil {
		return out, fmt.Errorf("recheck HEAD tree: %w", err)
	}
	entriesAfter, err := gitIndexEntries(root, format)
	if err != nil {
		return out, fmt.Errorf("recheck Git index: %w", err)
	}
	indexFlagsAfter, err := gitIndexFlags(root)
	if err != nil {
		return out, fmt.Errorf("recheck Git index flags: %w", err)
	}
	if head != headAfter || treeHead != treeHeadAfter || !slices.Equal(entries, entriesAfter) || !slices.Equal(indexFlags, indexFlagsAfter) {
		return out, errors.New("HEAD or index changed during Git proposal inspection")
	}
	treeIndex, err := stagedTreeOID(entries, format)
	if err != nil {
		return out, err
	}
	if !candidateMatches(r.Trial.Candidate, treeIndex) {
		return out, errors.New("accepted trial candidate does not match the staged tree OID")
	}
	proposalInput := gitFingerprintInput{
		TrialID:  trialID,
		RepoPath: root,
		HeadOID:  head,
		TreeOID:  treeIndex,
		Paths:    slices.Clone(paths),
	}
	return gitProposal{
		TrialID:     trialID,
		RepoPath:    root,
		HeadOID:     head,
		TreeOID:     treeIndex,
		Paths:       paths,
		Fingerprint: digest(proposalInput),
	}, nil
}

func candidateMatches(candidate, treeOID string) bool {
	return candidate == treeOID || candidate == "git-tree:"+treeOID
}

func resolveGitRoot(repoPath string) (string, error) {
	if !filepath.IsAbs(repoPath) {
		return "", errors.New("repo_path must be an absolute repository root")
	}
	requested, err := filepath.EvalSymlinks(filepath.Clean(repoPath))
	if err != nil {
		return "", fmt.Errorf("resolve repo_path: %w", err)
	}
	requested, err = filepath.Abs(requested)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(requested)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("repo_path must name a directory")
	}
	top, err := gitText(requested, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("resolve Git repository root: %w", err)
	}
	top, err = filepath.EvalSymlinks(filepath.Clean(top))
	if err != nil {
		return "", fmt.Errorf("resolve Git repository root: %w", err)
	}
	top, err = filepath.Abs(top)
	if err != nil {
		return "", err
	}
	if !sameGitPath(requested, top) {
		return "", errors.New("repo_path must be the Git worktree root")
	}
	return top, nil
}

func sameGitPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func gitObjectFormat(root string) (string, error) {
	format, err := gitText(root, "rev-parse", "--show-object-format")
	if err != nil {
		return "", fmt.Errorf("read Git object format: %w", err)
	}
	if format != "sha1" && format != "sha256" {
		return "", fmt.Errorf("unsupported Git object format %q", format)
	}
	return format, nil
}

func gitIndexEntries(root, format string) ([]gitIndexEntry, error) {
	data, err := gitRun(root, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, fmt.Errorf("read Git index: %w", err)
	}
	if len(data) == 0 {
		return []gitIndexEntry{}, nil
	}
	parts := bytes.Split(data, []byte{0})
	if len(parts) > 1 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > gitPathsLimit*100 {
		return nil, errors.New("Git index exceeds the entry limit")
	}
	entries := make([]gitIndexEntry, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	oidLen := 40
	if format == "sha256" {
		oidLen = 64
	}
	for _, part := range parts {
		tab := bytes.IndexByte(part, '\t')
		if tab <= 0 || tab == len(part)-1 {
			return nil, errors.New("Git index has a malformed entry")
		}
		fields := strings.Fields(string(part[:tab]))
		if len(fields) != 3 {
			return nil, errors.New("Git index has a malformed entry header")
		}
		if len(fields[1]) != oidLen {
			return nil, errors.New("Git index object ID has the wrong length")
		}
		if _, err := hex.DecodeString(fields[1]); err != nil {
			return nil, errors.New("Git index contains an invalid object ID")
		}
		stage, err := strconv.Atoi(fields[2])
		if err != nil || stage < 0 || stage > 3 {
			return nil, errors.New("Git index contains an invalid stage")
		}
		pathBytes := part[tab+1:]
		if !utf8.Valid(pathBytes) {
			return nil, errors.New("Git paths must be valid UTF-8")
		}
		path := string(pathBytes)
		if err := validIndexedGitPath(path); err != nil {
			return nil, fmt.Errorf("invalid Git index path: %w", err)
		}
		key := path + "\x00" + fields[2]
		if seen[key] {
			return nil, fmt.Errorf("duplicate Git index entry for %q", path)
		}
		seen[key] = true
		entries = append(entries, gitIndexEntry{mode: fields[0], oid: fields[1], stage: stage, path: path})
	}
	return entries, nil
}

func gitIndexFlags(root string) ([]string, error) {
	data, err := gitRun(root, "ls-files", "-v", "-z")
	if err != nil {
		return nil, fmt.Errorf("read Git index flags: %w", err)
	}
	if len(data) == 0 {
		return []string{}, nil
	}
	parts := bytes.Split(data, []byte{0})
	if len(parts) > 1 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	flags := make([]string, 0, len(parts))
	for _, part := range parts {
		if len(part) < 3 || part[1] != ' ' {
			return nil, errors.New("Git index flags are malformed")
		}
		path := part[2:]
		if !utf8.Valid(path) {
			return nil, errors.New("Git paths must be valid UTF-8")
		}
		flags = append(flags, string(part[0])+":"+string(path))
	}
	slices.Sort(flags)
	return flags, nil
}

func rejectSpecialIndexFlags(flags []string) error {
	for _, flag := range flags {
		if len(flag) < 2 {
			return errors.New("Git index flags are malformed")
		}
		tag := flag[0]
		if tag == 'S' || tag == 's' || tag >= 'a' && tag <= 'z' {
			return fmt.Errorf("Git proposal refuses assume-unchanged or skip-worktree entry %q", flag[2:])
		}
	}
	return nil
}

func validIndexedGitPath(path string) error {
	if path == "" || len(path) > gitPathLimit || strings.IndexByte(path, 0) >= 0 || strings.HasPrefix(path, "/") || strings.Contains(path, "\\") {
		return errors.New("path is empty, too long, absolute, or contains a backslash")
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return errors.New("path contains an empty, dot, or parent component")
		}
	}
	return nil
}

func normalizeGitPaths(raw []string) ([]string, error) {
	if len(raw) == 0 || len(raw) > gitPathsLimit {
		return nil, fmt.Errorf("paths must contain 1 to %d explicit repository paths", gitPathsLimit)
	}
	paths := slices.Clone(raw)
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if err := validIndexedGitPath(path); err != nil {
			return nil, fmt.Errorf("invalid requested path %q: %w", path, err)
		}
		key := path
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate requested path %q", path)
		}
		seen[key] = true
	}
	slices.Sort(paths)
	return paths, nil
}

func rejectIndexConflicts(entries []gitIndexEntry) error {
	for _, entry := range entries {
		if entry.stage != 0 {
			return fmt.Errorf("Git index has unresolved conflicts at %q", entry.path)
		}
	}
	return nil
}

func stagedTreeOID(entries []gitIndexEntry, format string) (string, error) {
	root := &gitTreeNode{children: make(map[string]*gitTreeNode)}
	for _, entry := range entries {
		if entry.stage != 0 {
			return "", fmt.Errorf("cannot form a staged tree with conflict at %q", entry.path)
		}
		mode := strings.TrimLeft(entry.mode, "0")
		if mode == "" || !slices.Contains([]string{"100644", "100755", "120000", "160000", "40000"}, mode) {
			return "", fmt.Errorf("unsupported Git index mode %q for %q", entry.mode, entry.path)
		}
		if strings.Trim(entry.oid, "0") == "" {
			return "", fmt.Errorf("Git index entry %q has no staged object", entry.path)
		}
		parts := strings.Split(entry.path, "/")
		node := root
		for _, part := range parts[:len(parts)-1] {
			if node.leaf != nil {
				return "", fmt.Errorf("Git index path collides below %q", entry.path)
			}
			if node.children[part] == nil {
				node.children[part] = &gitTreeNode{children: make(map[string]*gitTreeNode)}
			}
			node = node.children[part]
		}
		name := parts[len(parts)-1]
		if node.leaf != nil {
			return "", fmt.Errorf("Git index path collides at %q", entry.path)
		}
		if node.children[name] != nil {
			return "", fmt.Errorf("Git index path collides at %q", entry.path)
		}
		child := &gitTreeNode{children: make(map[string]*gitTreeNode)}
		if mode == "40000" {
			child.knownOID = entry.oid
		} else {
			copyEntry := entry
			copyEntry.mode = mode
			child.leaf = &copyEntry
		}
		node.children[name] = child
	}
	return hashGitTree(root, format)
}

func hashGitTree(node *gitTreeNode, format string) (string, error) {
	if node.knownOID != "" {
		return node.knownOID, nil
	}
	children := make([]gitTreeChild, 0, len(node.children))
	for name, child := range node.children {
		children = append(children, gitTreeChild{name: name, node: child})
	}
	slices.SortFunc(children, compareGitTreeChild)
	var body bytes.Buffer
	for _, child := range children {
		var mode, oid string
		if child.node.leaf != nil {
			mode, oid = child.node.leaf.mode, child.node.leaf.oid
		} else {
			var err error
			oid, err = hashGitTree(child.node, format)
			if err != nil {
				return "", err
			}
			mode = "40000"
		}
		rawOID, err := hex.DecodeString(oid)
		if err != nil {
			return "", fmt.Errorf("invalid Git object ID for %q", child.name)
		}
		body.WriteString(mode)
		body.WriteByte(' ')
		body.WriteString(child.name)
		body.WriteByte(0)
		body.Write(rawOID)
	}
	content := body.Bytes()
	object := []byte(fmt.Sprintf("tree %d\x00", len(content)))
	object = append(object, content...)
	switch format {
	case "sha1":
		sum := sha1.Sum(object)
		return hex.EncodeToString(sum[:]), nil
	case "sha256":
		sum := sha256.Sum256(object)
		return hex.EncodeToString(sum[:]), nil
	default:
		return "", fmt.Errorf("unsupported Git object format %q", format)
	}
}

func compareGitTreeChild(a, b gitTreeChild) int {
	limit := min(len(a.name), len(b.name))
	for i := 0; i < limit; i++ {
		if a.name[i] != b.name[i] {
			return int(a.name[i]) - int(b.name[i])
		}
	}
	var aNext, bNext byte
	if len(a.name) == limit {
		aNext = '/'
		if a.node.leaf != nil {
			aNext = 0
		}
	} else {
		aNext = a.name[limit]
	}
	if len(b.name) == limit {
		bNext = '/'
		if b.node.leaf != nil {
			bNext = 0
		}
	} else {
		bNext = b.name[limit]
	}
	return int(aNext) - int(bNext)
}

func rejectExternalFilters(root string) error {
	data, err := gitRunAllowExit1(root, "config", "--includes", "--null", "--get-regexp", `^filter\.`)
	if err != nil {
		return fmt.Errorf("inspect Git filter configuration: %w", err)
	}
	for _, item := range bytes.Split(data, []byte{0}) {
		if len(item) == 0 {
			continue
		}
		key, value, ok := strings.Cut(string(item), "\n")
		if !ok {
			return errors.New("Git filter configuration is malformed")
		}
		key = strings.ToLower(key)
		if strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".smudge") || strings.HasSuffix(key, ".process") {
			if strings.TrimSpace(value) != "" {
				return errors.New("Git proposal refuses repositories with configured external filters")
			}
		}
	}
	return nil
}

type gitStatusResult struct {
	paths []string
	dirty bool
}

func parseGitStatus(data []byte) (gitStatusResult, error) {
	var out gitStatusResult
	for len(data) > 0 {
		if len(data) < 4 || data[2] != ' ' {
			return out, errors.New("Git returned malformed porcelain status")
		}
		status := string(data[:2])
		end := bytes.IndexByte(data[3:], 0)
		if end < 0 {
			return out, errors.New("Git returned unterminated porcelain status")
		}
		pathBytes := data[3 : 3+end]
		if !utf8.Valid(pathBytes) {
			return out, errors.New("Git paths must be valid UTF-8")
		}
		path := string(pathBytes)
		if status == "??" {
			out.dirty = true
		} else {
			if status[0] != ' ' {
				out.paths = append(out.paths, path)
			}
			if status[1] != ' ' {
				out.dirty = true
			}
		}
		data = data[3+end+1:]
	}
	slices.Sort(out.paths)
	return out, nil
}

func gitText(root string, args ...string) (string, error) {
	data, err := gitRun(root, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(data), "\r\n"), nil
}

func gitRun(root string, args ...string) ([]byte, error) {
	return gitRunCode(root, args...)
}

func gitRunAllowExit1(root string, args ...string) ([]byte, error) {
	data, err := gitRunCode(root, args...)
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return data, nil
	}
	return data, err
}

func gitRunCode(root string, args ...string) ([]byte, error) {
	base := []string{
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"-c", "diff.external=",
		"-c", "core.pager=",
		"-C", root,
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Env = gitEnvironment()
	stdout := cappedGitBuffer{limit: gitOutputLimit}
	stderr := cappedGitBuffer{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), ctx.Err())
		}
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), message)
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return stdout.Bytes(), nil
}

type cappedGitBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *cappedGitBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		return 0, errors.New("Git output exceeds limit")
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		return remaining, errors.New("Git output exceeds limit")
	}
	return b.buf.Write(p)
}

func (b *cappedGitBuffer) String() string { return b.buf.String() }
func (b *cappedGitBuffer) Bytes() []byte  { return b.buf.Bytes() }

func gitEnvironment() []string {
	result := make([]string, 0, len(os.Environ())+5)
	for _, item := range os.Environ() {
		name, _, ok := strings.Cut(item, "=")
		if ok && strings.HasPrefix(strings.ToUpper(name), "GIT_") {
			continue
		}
		result = append(result, item)
	}
	result = append(result,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
	)
	return result
}
