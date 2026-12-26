package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCheckpointRestoreSnapshotIsImmutableAndSeparate(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	restoreParent := filepath.Join(base, "restores")
	if err := os.MkdirAll(filepath.Join(project, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(restoreParent, 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("first version\n")
	if err := os.WriteFile(filepath.Join(project, "nested", "input.txt"), original, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "notes.txt"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	created := callCheckpoint(t, store, checkpointRequest{
		ProjectRoot: project,
		Files:       []string{filepath.Join("nested", "input.txt"), "notes.txt"},
	})
	if created.Files != 2 || created.Bytes != int64(len(original)+len("notes\n")) || created.SHA256 == "" {
		t.Fatalf("unexpected checkpoint response: %#v", created)
	}
	if err := os.WriteFile(filepath.Join(project, "nested", "input.txt"), []byte("changed after snapshot\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(restoreParent, "restored")
	restored := callRestore(t, store, restoreRequest{ID: created.ID, Destination: destination})
	expectedDir, err := os.Stat(destination)
	if err != nil {
		t.Fatal(err)
	}
	actualDir, err := os.Stat(restored.Destination)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(expectedDir, actualDir) || restored.Files != 2 || restored.SHA256 != created.SHA256 {
		t.Fatalf("unexpected restore response: %#v", restored)
	}
	got, err := os.ReadFile(filepath.Join(destination, "nested", "input.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatalf("restored content = %q, want snapshot %q", got, original)
	}
	got, err = os.ReadFile(filepath.Join(destination, "notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "notes\n" {
		t.Fatalf("restored notes = %q", got)
	}
	got, err = os.ReadFile(filepath.Join(project, "nested", "input.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "changed after snapshot\n" {
		t.Fatalf("restore changed live source content: %q", got)
	}
}

func TestCheckpointRejectsTraversalAndSensitiveFiles(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "safe.txt"), []byte("safe"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".env"), []byte("SAMPLE=placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, files := range [][]string{{"../outside.txt"}, {".env"}, {"safe.txt", "safe.txt"}} {
		if _, err := checkpointHandler(store, mustJSON(t, checkpointRequest{ProjectRoot: project, Files: files})); err == nil {
			t.Errorf("checkpoint accepted unsafe allowlist %q", files)
		}
	}
	ids, err := store.IDs(checkpointBucket)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("rejected requests wrote checkpoints: %v", ids)
	}
}

func TestCheckpointRejectsCredentialContentAndOversizedFiles(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := "-----BEGIN RSA PRIVATE KEY-----\nnot-a-real-key\n"
	if err := os.WriteFile(filepath.Join(project, "data.txt"), []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkpointHandler(store, mustJSON(t, checkpointRequest{ProjectRoot: project, Files: []string{"data.txt"}})); err == nil {
		t.Fatal("checkpoint accepted obvious private key content")
	}
	if err := os.WriteFile(filepath.Join(project, "data.txt"), make([]byte, checkpointMaxFile+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkpointHandler(store, mustJSON(t, checkpointRequest{ProjectRoot: project, Files: []string{"data.txt"}})); err == nil {
		t.Fatal("checkpoint accepted an oversized file")
	}
}

func TestCheckpointRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	outside := filepath.Join(base, "outside")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "outside.txt"), []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(project, "jump")); err != nil {
		t.Skipf("symlink creation unavailable on %s: %v", runtime.GOOS, err)
	}
	if _, err := checkpointHandler(store, mustJSON(t, checkpointRequest{ProjectRoot: project, Files: []string{filepath.Join("jump", "outside.txt")}})); err == nil {
		t.Fatal("checkpoint followed an escaping symlink")
	}
}

func TestRestoreRejectsExistingOrOverlappingDestination(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "input.txt"), []byte("snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := callCheckpoint(t, store, checkpointRequest{ProjectRoot: project, Files: []string{"input.txt"}})

	existing := filepath.Join(base, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(existing, "keep.txt")
	if err := os.WriteFile(marker, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreHandler(store, mustJSON(t, restoreRequest{ID: created.ID, Destination: existing})); err == nil {
		t.Fatal("restore accepted an existing directory")
	}
	got, err := os.ReadFile(marker)
	if err != nil || string(got) != "keep" {
		t.Fatalf("existing destination was changed: content=%q err=%v", got, err)
	}
	if _, err := restoreHandler(store, mustJSON(t, restoreRequest{ID: created.ID, Destination: filepath.Join(project, "restore")})); err == nil {
		t.Fatal("restore accepted a directory inside the live project root")
	}
}

func TestVerifyCheckpointDetectsManifestTampering(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "input.txt"), []byte("snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := callCheckpoint(t, store, checkpointRequest{ProjectRoot: project, Files: []string{"input.txt"}})
	var record checkpointRecord
	if err := store.Get(checkpointBucket, created.ID, &record); err != nil {
		t.Fatal(err)
	}
	record.Files[0].Data = "tampered"
	if _, _, err := verifyCheckpoint(record, created.ID); err == nil {
		t.Fatal("integrity check accepted tampered content")
	}
}

func TestRestoreRejectsStoreOverlap(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "input.txt"), []byte("snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := callCheckpoint(t, store, checkpointRequest{ProjectRoot: project, Files: []string{"input.txt"}})
	if _, err := restoreHandler(store, mustJSON(t, restoreRequest{ID: created.ID, Destination: filepath.Join(store.Root, "restored")})); err == nil {
		t.Fatal("restore accepted a destination inside the private store")
	}
}

func callCheckpoint(t *testing.T, store *Store, request checkpointRequest) checkpointResponse {
	t.Helper()
	result, err := checkpointHandler(store, mustJSON(t, request))
	if err != nil {
		t.Fatal(err)
	}
	response, ok := result.(checkpointResponse)
	if !ok {
		t.Fatalf("checkpoint response type = %T", result)
	}
	return response
}

func callRestore(t *testing.T, store *Store, request restoreRequest) restoreResponse {
	t.Helper()
	result, err := restoreHandler(store, mustJSON(t, request))
	if err != nil {
		t.Fatal(err)
	}
	response, ok := result.(restoreResponse)
	if !ok {
		t.Fatalf("restore response type = %T", result)
	}
	return response
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCheckpointRejectsContentOnlyAfterReadingAllowlistedFiles(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "clean.txt"), []byte("nothing secret here"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := checkpointHandler(store, mustJSON(t, checkpointRequest{ProjectRoot: project, Files: []string{"clean.txt"}})); err != nil {
		t.Fatalf("ordinary content was rejected: %v", err)
	}
}

func TestObviousSecretContentFindsAssignmentsAndAllowsPlaceholders(t *testing.T) {
	for _, content := range []string{
		"PASSWORD=supersecret123",
		`{"api_key":"abc123456789"}`,
		"clientSecret: n0t-a-placeholder",
	} {
		if !obviousSecretContent([]byte(content)) {
			t.Errorf("obviousSecretContent(%q) = false", content)
		}
	}
	for _, content := range []string{
		"API_KEY=YOUR_TOKEN_HERE",
		"password=${APP_PASSWORD}",
		"client_secret: placeholder",
	} {
		if obviousSecretContent([]byte(content)) {
			t.Errorf("obviousSecretContent(%q) = true for a placeholder", content)
		}
	}
}

func TestCheckpointPathValidation(t *testing.T) {
	invalid := []string{"", ".", "..", "../x", "a/../x", "/absolute", `C:\absolute`, "d:relative", "D:/absolute", "nested/file:stream", "a//b", "a/./b"}
	for _, raw := range invalid {
		if _, err := normalizeCheckpointPath(raw); err == nil {
			t.Errorf("normalizeCheckpointPath(%q) accepted unsafe path", raw)
		}
	}
	if runtime.GOOS == "windows" {
		if _, err := normalizeCheckpointPath(`CON.txt`); err == nil {
			t.Error("accepted reserved device filename")
		}
	}
}

func TestRestoreHandlerRejectsInvalidInputWithoutCreatingDestination(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "input.txt"), []byte("snapshot"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := callCheckpoint(t, store, checkpointRequest{ProjectRoot: project, Files: []string{"input.txt"}})
	destination := filepath.Join(base, "restored")
	for _, req := range []restoreRequest{
		{ID: "bad id", Destination: destination},
		{ID: created.ID, Destination: "relative"},
	} {
		if _, err := restoreHandler(store, mustJSON(t, req)); err == nil {
			t.Errorf("restore accepted invalid request %#v", req)
		}
	}
	if _, err := os.Lstat(destination); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid restore request created destination; lstat err=%v", err)
	}
}

func TestCheckpointRejectsUnlistedFilesByConstruction(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	store := &Store{Root: filepath.Join(base, "private-store")}
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "allowed.txt"), []byte("allowed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "unlisted.txt"), []byte("unlisted"), 0o644); err != nil {
		t.Fatal(err)
	}
	created := callCheckpoint(t, store, checkpointRequest{ProjectRoot: project, Files: []string{"allowed.txt"}})
	var record checkpointRecord
	if err := store.Get(checkpointBucket, created.ID, &record); err != nil {
		t.Fatal(err)
	}
	if len(record.Files) != 1 || record.Files[0].Path != "allowed.txt" {
		t.Fatalf("snapshot included unlisted files: %#v", record.Files)
	}
}

func TestObviousSecretPathCaseInsensitive(t *testing.T) {
	for _, path := range []string{".ENV.local", "config/credentials.json", "keys/server.PEM", "vars/API_SECRET.txt"} {
		if !obviousSecretPath(path) {
			t.Errorf("obviousSecretPath(%q) = false", path)
		}
	}
	if obviousSecretPath("src/tokenizer.go") || strings.Contains("tokenizer.go", "secret") {
		t.Fatal("ordinary source filename should remain allowlistable")
	}
}
