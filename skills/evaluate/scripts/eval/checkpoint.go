package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

const (
	checkpointBucket   = "checkpoints"
	checkpointMaxFiles = 128
	checkpointMaxFile  = 4 << 20
	checkpointMaxTotal = 8 << 20
	checkpointMaxPath  = 1024
)

type checkpointRequest struct {
	ProjectRoot string   `json:"project_root"`
	Files       []string `json:"files"`
}

type restoreRequest struct {
	ID          string `json:"id"`
	Destination string `json:"destination"`
}

type checkpointFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Mode   uint32 `json:"mode"`
	SHA256 string `json:"sha256"`
	Data   string `json:"data"`
}

type checkpointRecord struct {
	ID          string           `json:"id"`
	ProjectRoot string           `json:"project_root"`
	Created     string           `json:"created"`
	Files       []checkpointFile `json:"files"`
	SHA256      string           `json:"sha256"`
}

type checkpointManifest struct {
	ID          string           `json:"id"`
	ProjectRoot string           `json:"project_root"`
	Created     string           `json:"created"`
	Files       []checkpointFile `json:"files"`
}

type checkpointResponse struct {
	ID     string `json:"id"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type restoreResponse struct {
	ID          string `json:"id"`
	Destination string `json:"destination"`
	Files       int    `json:"files"`
	Bytes       int64  `json:"bytes"`
	SHA256      string `json:"sha256"`
}

type verifiedCheckpointFile struct {
	Path string
	Data []byte
	Mode os.FileMode
}

var checkpointSecretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)-----BEGIN (?:RSA |EC |OPENSSH |DSA )?PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{40,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
	regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`(?im)\b(?:AWS_SECRET_ACCESS_KEY|SECRET_ACCESS_KEY)\s*[:=]\s*["']?[A-Za-z0-9/+=_-]{16,}`),
}

var checkpointSecretAssignmentPattern = regexp.MustCompile(`(?im)(?:^|[\s{,])["']?(?:password|passwd|secret|api[_-]?key|access[_-]?token|refresh[_-]?token|client[_-]?secret)\s*["']?\s*[:=]\s*["']?([^\s\t\r\n"'#,;}]{8,})`)

func init() {
	register("checkpoint", checkpointHandler)
	register("restore", restoreHandler)
}

func checkpointHandler(s *Store, raw []byte) (any, error) {
	var req checkpointRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(req.ProjectRoot) {
		return nil, errors.New("project_root must be an absolute directory path")
	}
	if len(req.Files) == 0 {
		return nil, errors.New("files must explicitly list at least one relative file")
	}
	if len(req.Files) > checkpointMaxFiles {
		return nil, fmt.Errorf("files exceeds the limit of %d", checkpointMaxFiles)
	}

	rootPath, err := filepath.EvalSymlinks(filepath.Clean(req.ProjectRoot))
	if err != nil {
		return nil, fmt.Errorf("resolve project_root: %w", err)
	}
	rootPath, err = filepath.Abs(rootPath)
	if err != nil {
		return nil, fmt.Errorf("make project_root absolute: %w", err)
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, fmt.Errorf("open project_root: %w", err)
	}
	defer root.Close()
	rootInfo, err := root.Stat(".")
	if err != nil || !rootInfo.IsDir() {
		if err == nil {
			err = errors.New("project_root is not a directory")
		}
		return nil, fmt.Errorf("invalid project_root: %w", err)
	}

	paths := make([]string, 0, len(req.Files))
	seen := make(map[string]struct{}, len(req.Files))
	for _, rawPath := range req.Files {
		path, err := normalizeCheckpointPath(rawPath)
		if err != nil {
			return nil, fmt.Errorf("invalid allowlisted file %q: %w", rawPath, err)
		}
		if obviousSecretPath(path) {
			return nil, fmt.Errorf("allowlisted file %q has a sensitive name", path)
		}
		key := checkpointPathKey(path)
		if _, ok := seen[key]; ok {
			return nil, fmt.Errorf("duplicate allowlisted file %q", path)
		}
		seen[key] = struct{}{}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	if err := validateNoPathCollisions(paths); err != nil {
		return nil, err
	}

	record := checkpointRecord{
		ID:          newID(),
		ProjectRoot: rootPath,
		Created:     nowUTC(),
		Files:       make([]checkpointFile, 0, len(paths)),
	}
	var total int64
	for _, path := range paths {
		data, mode, err := readCheckpointFile(root, path, checkpointMaxTotal-total)
		if err != nil {
			return nil, fmt.Errorf("snapshot %q: %w", path, err)
		}
		if obviousSecretContent(data) {
			return nil, fmt.Errorf("allowlisted file %q appears to contain a credential or private key", path)
		}
		total += int64(len(data))
		record.Files = append(record.Files, checkpointFile{
			Path:   path,
			Size:   int64(len(data)),
			Mode:   uint32(mode.Perm()),
			SHA256: sha256Hex(data),
			Data:   base64.StdEncoding.EncodeToString(data),
		})
	}
	record.SHA256 = digest(checkpointManifest{
		ID:          record.ID,
		ProjectRoot: record.ProjectRoot,
		Created:     record.Created,
		Files:       record.Files,
	})
	if err := s.Put(checkpointBucket, record.ID, record); err != nil {
		return nil, fmt.Errorf("store checkpoint: %w", err)
	}
	return checkpointResponse{ID: record.ID, Files: len(record.Files), Bytes: total, SHA256: record.SHA256}, nil
}

func restoreHandler(s *Store, raw []byte) (any, error) {
	var req restoreRequest
	if err := decode(raw, &req); err != nil {
		return nil, err
	}
	if !validID(req.ID) {
		return nil, errors.New("id must be a valid checkpoint ID")
	}
	var record checkpointRecord
	if err := s.Get(checkpointBucket, req.ID, &record); err != nil {
		return nil, fmt.Errorf("load checkpoint: %w", err)
	}
	files, total, err := verifyCheckpoint(record, req.ID)
	if err != nil {
		return nil, fmt.Errorf("checkpoint integrity check failed: %w", err)
	}

	destination, parentRoot, base, err := openRestoreParent(s, record.ProjectRoot, req.Destination)
	if err != nil {
		return nil, err
	}
	defer parentRoot.Close()
	if err := parentRoot.Mkdir(base, 0o700); err != nil {
		return nil, fmt.Errorf("create new restore directory: %w", err)
	}
	// Leave partial output for review. Never recursively delete a path that another process could replace.
	outRoot, err := parentRoot.OpenRoot(base)
	if err != nil {
		return nil, fmt.Errorf("open new restore directory: %w", err)
	}
	defer outRoot.Close()
	for _, file := range files {
		parent := filepath.Dir(filepath.FromSlash(file.Path))
		if parent != "." {
			if err := outRoot.MkdirAll(parent, 0o700); err != nil {
				return nil, fmt.Errorf("create restore path for %q: %w", file.Path, err)
			}
		}
		name := filepath.FromSlash(file.Path)
		out, err := outRoot.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, fmt.Errorf("create restored file %q: %w", file.Path, err)
		}
		n, writeErr := out.Write(file.Data)
		closeErr := out.Close()
		if writeErr != nil || n != len(file.Data) || closeErr != nil {
			if writeErr != nil {
				return nil, fmt.Errorf("write restored file %q: %w", file.Path, writeErr)
			}
			if n != len(file.Data) {
				return nil, fmt.Errorf("write restored file %q: short write", file.Path)
			}
			return nil, fmt.Errorf("close restored file %q: %w", file.Path, closeErr)
		}
		if err := outRoot.Chmod(name, file.Mode); err != nil {
			return nil, fmt.Errorf("set permissions for restored file %q: %w", file.Path, err)
		}
	}
	return restoreResponse{
		ID:          record.ID,
		Destination: destination,
		Files:       len(files),
		Bytes:       total,
		SHA256:      record.SHA256,
	}, nil
}

func normalizeCheckpointPath(raw string) (string, error) {
	if raw == "" || strings.IndexByte(raw, 0) >= 0 {
		return "", errors.New("path is empty or contains a NUL byte")
	}
	if len(raw) > checkpointMaxPath {
		return "", fmt.Errorf("path exceeds the %d byte limit", checkpointMaxPath)
	}
	path := strings.ReplaceAll(raw, `\`, "/")
	if strings.Contains(path, ":") || filepath.IsAbs(path) || filepath.VolumeName(path) != "" || strings.HasPrefix(path, "/") {
		return "", errors.New("path must be relative and contain no colon")
	}
	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("path must not contain empty, dot, or parent components")
		}
		if runtime.GOOS == "windows" && (strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || windowsDeviceName(part)) {
			return "", errors.New("path contains a reserved Windows filename")
		}
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if clean == "." || !filepath.IsLocal(clean) {
		return "", errors.New("path is not local to the project root")
	}
	return filepath.ToSlash(clean), nil
}

func windowsDeviceName(component string) bool {
	name := strings.ToUpper(strings.SplitN(component, ".", 2)[0])
	switch name {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}
	if len(name) == 4 && (strings.HasPrefix(name, "COM") || strings.HasPrefix(name, "LPT")) && name[3] >= '1' && name[3] <= '9' {
		return true
	}
	return false
}

func checkpointPathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func validateNoPathCollisions(paths []string) error {
	files := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		files[checkpointPathKey(path)] = struct{}{}
	}
	for _, path := range paths {
		parts := strings.Split(path, "/")
		for i := 1; i < len(parts); i++ {
			parent := strings.Join(parts[:i], "/")
			if _, ok := files[checkpointPathKey(parent)]; ok {
				return fmt.Errorf("allowlisted file %q is nested under another allowlisted file", path)
			}
		}
	}
	return nil
}

func inspectCheckpointFile(root *os.Root, path string) (os.FileInfo, error) {
	parts := strings.Split(path, "/")
	for i := range parts {
		name := filepath.FromSlash(strings.Join(parts[:i+1], "/"))
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("path traverses a symbolic link or junction")
		}
		if i < len(parts)-1 && !info.IsDir() {
			return nil, errors.New("parent component is not a directory")
		}
		if i == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, errors.New("allowlisted path is not a regular file")
		}
		if i == len(parts)-1 {
			return info, nil
		}
	}
	return nil, errors.New("invalid file path")
}

func readCheckpointFile(root *os.Root, path string, remaining int64) ([]byte, os.FileMode, error) {
	if remaining < 0 {
		return nil, 0, fmt.Errorf("snapshot exceeds the %d byte total limit", checkpointMaxTotal)
	}
	info, err := inspectCheckpointFile(root, path)
	if err != nil {
		return nil, 0, err
	}
	if info.Size() > checkpointMaxFile {
		return nil, 0, fmt.Errorf("file exceeds the %d byte per-file limit", checkpointMaxFile)
	}
	if info.Size() > remaining {
		return nil, 0, fmt.Errorf("snapshot exceeds the %d byte total limit", checkpointMaxTotal)
	}
	f, err := root.Open(filepath.FromSlash(path))
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	openedInfo, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	if !os.SameFile(info, openedInfo) || !openedInfo.Mode().IsRegular() {
		return nil, 0, errors.New("opened path is not a regular file")
	}
	if openedInfo.Size() > checkpointMaxFile || openedInfo.Size() > remaining {
		return nil, 0, errors.New("file grew beyond the snapshot size limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, checkpointMaxFile+1))
	if err != nil {
		return nil, 0, err
	}
	if len(data) > checkpointMaxFile || int64(len(data)) > remaining {
		return nil, 0, errors.New("file grew beyond the snapshot size limit while reading")
	}
	after, err := inspectCheckpointFile(root, path)
	if err != nil || !os.SameFile(openedInfo, after) || int64(len(data)) != after.Size() || after.Size() != openedInfo.Size() || !openedInfo.ModTime().Equal(after.ModTime()) {
		return nil, 0, errors.New("checkpoint source changed during capture")
	}
	return data, openedInfo.Mode().Perm(), nil
}

func obviousSecretPath(path string) bool {
	lower := strings.ToLower(filepath.ToSlash(path))
	parts := strings.Split(lower, "/")
	for _, part := range parts {
		if part == ".ssh" || part == ".aws" || part == ".azure" || part == ".kube" || part == ".docker" ||
			strings.Contains(part, "credential") || strings.Contains(part, "password") ||
			strings.Contains(part, "passwd") || strings.Contains(part, "secret") {
			return true
		}
	}
	base := parts[len(parts)-1]
	if base == ".env" || strings.HasPrefix(base, ".env.") ||
		base == ".netrc" || base == ".npmrc" || base == ".pypirc" ||
		base == "id_rsa" || strings.HasPrefix(base, "id_rsa.") ||
		base == "id_ed25519" || strings.HasPrefix(base, "id_ed25519.") ||
		base == "authorized_keys" || base == "auth.json" || base == "token.json" ||
		base == "token" || base == "access_token" || base == "refresh_token" ||
		base == "service-account.json" || base == "service_account.json" ||
		strings.HasSuffix(base, ".tfstate") || strings.HasSuffix(base, ".tfstate.backup") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(base))
	return ext == ".pem" || ext == ".key" || ext == ".p12" || ext == ".pfx" || ext == ".tfvars"
}

func obviousSecretContent(data []byte) bool {
	for _, pattern := range checkpointSecretPatterns {
		if pattern.Match(data) {
			return true
		}
	}
	for _, match := range checkpointSecretAssignmentPattern.FindAllSubmatch(data, 32) {
		value := strings.ToLower(string(match[1]))
		if !obviousPlaceholder(value) {
			return true
		}
	}
	return false
}

func obviousPlaceholder(value string) bool {
	if strings.HasPrefix(value, "${") || strings.HasPrefix(value, "{{") || strings.HasPrefix(value, "<") || strings.HasPrefix(value, "your_") {
		return true
	}
	switch strings.TrimRight(value, ".") {
	case "change-me", "changeme", "example", "fake", "dummy", "placeholder", "redacted", "sample", "todo", "none", "null", "your-token", "your-api-key":
		return true
	default:
		return false
	}
}

func verifyCheckpoint(record checkpointRecord, expectedID string) ([]verifiedCheckpointFile, int64, error) {
	if !validID(record.ID) || record.ID != expectedID {
		return nil, 0, errors.New("checkpoint ID does not match the requested ID")
	}
	if !filepath.IsAbs(record.ProjectRoot) || record.Created == "" {
		return nil, 0, errors.New("checkpoint metadata is incomplete")
	}
	if len(record.Files) == 0 || len(record.Files) > checkpointMaxFiles {
		return nil, 0, errors.New("checkpoint file count is outside the supported bounds")
	}
	paths := make([]string, 0, len(record.Files))
	files := make([]verifiedCheckpointFile, 0, len(record.Files))
	var total int64
	for _, entry := range record.Files {
		path, err := normalizeCheckpointPath(entry.Path)
		if err != nil || path != entry.Path || obviousSecretPath(path) {
			return nil, 0, errors.New("checkpoint contains an invalid or sensitive file path")
		}
		if entry.Size < 0 || entry.Size > checkpointMaxFile || entry.Mode&^uint32(0o777) != 0 {
			return nil, 0, fmt.Errorf("checkpoint file %q has invalid size or permissions", path)
		}
		maxEncoded := base64.StdEncoding.EncodedLen(checkpointMaxFile)
		if len(entry.Data) > maxEncoded {
			return nil, 0, fmt.Errorf("checkpoint file %q exceeds the encoded size limit", path)
		}
		data, err := base64.StdEncoding.DecodeString(entry.Data)
		if err != nil || int64(len(data)) != entry.Size {
			return nil, 0, fmt.Errorf("checkpoint file %q has invalid encoded content", path)
		}
		if sha256Hex(data) != entry.SHA256 || obviousSecretContent(data) {
			return nil, 0, fmt.Errorf("checkpoint file %q failed its content check", path)
		}
		total += int64(len(data))
		if total > checkpointMaxTotal {
			return nil, 0, errors.New("checkpoint exceeds the total size limit")
		}
		paths = append(paths, path)
		files = append(files, verifiedCheckpointFile{Path: path, Data: data, Mode: os.FileMode(entry.Mode).Perm()})
	}
	if !sort.StringsAreSorted(paths) {
		return nil, 0, errors.New("checkpoint file list is not canonical")
	}
	seen := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		key := checkpointPathKey(path)
		if _, ok := seen[key]; ok {
			return nil, 0, errors.New("checkpoint contains duplicate file paths")
		}
		seen[key] = struct{}{}
	}
	if err := validateNoPathCollisions(paths); err != nil {
		return nil, 0, err
	}
	wantDigest := digest(checkpointManifest{
		ID:          record.ID,
		ProjectRoot: record.ProjectRoot,
		Created:     record.Created,
		Files:       record.Files,
	})
	if record.SHA256 == "" || record.SHA256 != wantDigest {
		return nil, 0, errors.New("manifest digest does not match")
	}
	return files, total, nil
}

func openRestoreParent(s *Store, sourceRoot, rawDestination string) (string, *os.Root, string, error) {
	if rawDestination == "" || !filepath.IsAbs(rawDestination) {
		return "", nil, "", errors.New("destination must be an absolute path for a new directory")
	}
	destination := filepath.Clean(rawDestination)
	base := filepath.Base(destination)
	if base == "." || base == string(os.PathSeparator) || filepath.VolumeName(base) != "" {
		return "", nil, "", errors.New("destination must name a new directory below an existing parent")
	}
	if _, err := normalizeCheckpointPath(base); err != nil {
		return "", nil, "", errors.New("destination has an invalid directory name")
	}
	parent := filepath.Dir(destination)
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", nil, "", fmt.Errorf("resolve destination parent: %w", err)
	}
	realParent, err = filepath.Abs(realParent)
	if err != nil {
		return "", nil, "", fmt.Errorf("make destination parent absolute: %w", err)
	}
	parentInfo, err := os.Stat(realParent)
	if err != nil || !parentInfo.IsDir() {
		if err == nil {
			err = errors.New("destination parent is not a directory")
		}
		return "", nil, "", fmt.Errorf("invalid destination parent: %w", err)
	}
	realDestination := filepath.Join(realParent, base)
	resolvedSource := filepath.Clean(sourceRoot)
	if actual, err := filepath.EvalSymlinks(resolvedSource); err == nil {
		resolvedSource = actual
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", nil, "", fmt.Errorf("resolve checkpoint project_root: %w", err)
	}
	resolvedSource, err = filepath.Abs(resolvedSource)
	if err != nil {
		return "", nil, "", fmt.Errorf("make checkpoint project_root absolute: %w", err)
	}
	if pathsOverlap(resolvedSource, realDestination) {
		return "", nil, "", errors.New("destination must be separate from the checkpoint project_root")
	}
	if s != nil && s.Root != "" {
		storeRoot := filepath.Clean(s.Root)
		if actual, err := filepath.EvalSymlinks(storeRoot); err == nil {
			storeRoot = actual
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", nil, "", fmt.Errorf("resolve private store root: %w", err)
		}
		storeRoot, err = filepath.Abs(storeRoot)
		if err != nil {
			return "", nil, "", fmt.Errorf("make private store root absolute: %w", err)
		}
		if pathsOverlap(storeRoot, realDestination) {
			return "", nil, "", errors.New("destination must be separate from the private store")
		}
	}
	parentRoot, err := os.OpenRoot(realParent)
	if err != nil {
		return "", nil, "", fmt.Errorf("open destination parent: %w", err)
	}
	if _, err := parentRoot.Lstat(base); err == nil {
		_ = parentRoot.Close()
		return "", nil, "", errors.New("destination already exists; restore requires a new directory")
	} else if !errors.Is(err, os.ErrNotExist) {
		_ = parentRoot.Close()
		return "", nil, "", fmt.Errorf("check destination: %w", err)
	}
	return realDestination, parentRoot, base, nil
}

func pathsOverlap(a, b string) bool {
	return pathWithin(a, b) || pathWithin(b, a)
}

func pathWithin(base, candidate string) bool {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(candidate))
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
