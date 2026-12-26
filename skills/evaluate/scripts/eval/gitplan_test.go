package main

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestStagedTreeOIDUsesGitTreeEncoding(t *testing.T) {
	fileOID := strings.Repeat("1", 40)
	nestedOID := strings.Repeat("2", 40)
	entries := []gitIndexEntry{
		{mode: "100644", oid: fileOID, path: "a.txt"},
		{mode: "100755", oid: nestedOID, path: "dir/run.sh"},
	}
	got, err := stagedTreeOID(entries, "sha1")
	if err != nil {
		t.Fatal(err)
	}
	dirBody := append([]byte("100755 run.sh\x00"), decodeOIDForTest(t, nestedOID)...)
	dirOID := gitObjectOIDForTest("sha1", "tree", dirBody)
	rootBody := append([]byte("100644 a.txt\x00"), decodeOIDForTest(t, fileOID)...)
	rootBody = append(rootBody, []byte("40000 dir\x00")...)
	rootBody = append(rootBody, decodeOIDForTest(t, dirOID)...)
	want := gitObjectOIDForTest("sha1", "tree", rootBody)
	if got != want {
		t.Fatalf("tree OID = %s, want %s", got, want)
	}

	sha256Entries := []gitIndexEntry{{mode: "100644", oid: strings.Repeat("3", 64), path: "file"}}
	got, err = stagedTreeOID(sha256Entries, "sha256")
	if err != nil {
		t.Fatal(err)
	}
	body := append([]byte("100644 file\x00"), decodeOIDForTest(t, sha256Entries[0].oid)...)
	want = gitObjectOIDForTest("sha256", "tree", body)
	if got != want {
		t.Fatalf("SHA-256 tree OID = %s, want %s", got, want)
	}
}

func TestGitTreePlanAndVerifyStayReadOnlyAndBindFingerprint(t *testing.T) {
	repo, blobOID := gitPlanTestRepo(t)
	before := gitObjectFilesForTest(t, repo)
	rawTree, _ := json.Marshal(gitTreeRequest{RepoPath: repo})
	result, err := gitTreeHandler(nil, rawTree)
	if err != nil {
		t.Fatal(err)
	}
	tree, ok := result.(gitTreeResponse)
	if !ok {
		t.Fatalf("git-tree returned %T, want gitTreeResponse", result)
	}
	wantTree := testGitTreeOID(t, blobOID, "file.txt")
	if tree.TreeOID != wantTree {
		t.Fatalf("tree_oid = %s, want %s", tree.TreeOID, wantTree)
	}
	if after := gitObjectFilesForTest(t, repo); !equalStringSlices(before, after) {
		t.Fatalf("git-tree wrote Git objects: before %v, after %v", before, after)
	}

	store, trialID := gitAcceptedTrialStore(t, tree.TreeOID)
	planRaw, _ := json.Marshal(gitPlanRequest{TrialID: trialID, RepoPath: repo, Paths: []string{"file.txt"}})
	planned, err := gitPlanHandler(store, planRaw)
	if err != nil {
		t.Fatal(err)
	}
	proposal, ok := planned.(gitProposal)
	if !ok {
		t.Fatalf("git-plan returned %T, want gitProposal", planned)
	}
	if proposal.TreeOID != tree.TreeOID || proposal.HeadOID == "" || !isDigest(proposal.Fingerprint) {
		t.Fatalf("git-plan response is incomplete: %+v", proposal)
	}
	verifyRaw, _ := json.Marshal(gitVerifyRequest{
		TrialID: trialID, RepoPath: repo, Paths: []string{"file.txt"}, Fingerprint: proposal.Fingerprint,
	})
	verified, err := gitVerifyHandler(store, verifyRaw)
	if err != nil {
		t.Fatal(err)
	}
	response, ok := verified.(gitVerifyResponse)
	if !ok || !response.Verified || response.Fingerprint != proposal.Fingerprint {
		t.Fatalf("git-verify response = %#v", verified)
	}

	if err := os.WriteFile(filepath.Join(repo, "file.txt"), []byte("unstaged edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := gitVerifyHandler(store, verifyRaw); err == nil || !strings.Contains(err.Error(), "unstaged") {
		t.Fatalf("git-verify with a dirty worktree error = %v, want unstaged-change error", err)
	}
}

func TestGitPlanRequiresCandidateMatchAndRejectsExternalFilters(t *testing.T) {
	repo, blobOID := gitPlanTestRepo(t)
	tree := testGitTreeOID(t, blobOID, "file.txt")
	store, trialID := gitAcceptedTrialStore(t, "different-tree")
	request, _ := json.Marshal(gitPlanRequest{TrialID: trialID, RepoPath: repo, Paths: []string{"file.txt"}})
	if _, err := gitPlanHandler(store, request); err == nil || !strings.Contains(err.Error(), "candidate") {
		t.Fatalf("candidate mismatch error = %v, want candidate mismatch", err)
	}
	if err := gitTestGit(t, repo, "config", "filter.demo.clean", "echo external-filter"); err != nil {
		t.Fatal(err)
	}
	if err := rejectExternalFilters(repo); err == nil {
		t.Fatal("configured external filter was not rejected")
	}
	if candidateMatches("git-tree:"+tree, tree) == false {
		t.Fatal("git-tree: candidate form did not match")
	}
}

func TestGitTreeRejectsIntentToAdd(t *testing.T) {
	repo, _ := gitPlanTestRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "intent.txt"), []byte("not staged yet\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := gitTestGit(t, repo, "add", "-N", "--", "intent.txt"); err != nil {
		t.Fatal(err)
	}
	request, _ := json.Marshal(gitTreeRequest{RepoPath: repo})
	if _, err := gitTreeHandler(nil, request); err == nil || !strings.Contains(err.Error(), "unstaged") {
		t.Fatalf("git-tree with intent-to-add error = %v, want dirty-worktree error", err)
	}
}

func TestGitIndexRejectsConflictAndSpecialFlags(t *testing.T) {
	if err := rejectIndexConflicts([]gitIndexEntry{{mode: "100644", oid: strings.Repeat("a", 40), stage: 2, path: "file"}}); err == nil {
		t.Fatal("unresolved index stage was accepted")
	}
	if err := rejectSpecialIndexFlags([]string{"S:file"}); err == nil {
		t.Fatal("skip-worktree entry was accepted")
	}
	if err := rejectSpecialIndexFlags([]string{"h:file"}); err == nil {
		t.Fatal("assume-unchanged entry was accepted")
	}
	if _, err := stagedTreeOID([]gitIndexEntry{{mode: "100644", oid: strings.Repeat("0", 40), path: "intent"}}, "sha1"); err == nil {
		t.Fatal("intent-to-add zero object was accepted")
	}
}

func gitPlanTestRepo(t *testing.T) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable is unavailable")
	}
	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := gitTestGit(t, repo, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	emptyTree := gitTestGitInput(t, repo, nil, "hash-object", "-w", "-t", "tree", "--stdin")
	commit := fmt.Sprintf("tree %s\nauthor Fixture <fixture@example.invalid> 1 +0000\ncommitter Fixture <fixture@example.invalid> 1 +0000\n\nfixture base\n", emptyTree)
	commitOID := gitTestGitInput(t, repo, []byte(commit), "hash-object", "-w", "-t", "commit", "--stdin")
	ref := gitTestGitInput(t, repo, nil, "symbolic-ref", "HEAD")
	if err := gitTestGit(t, repo, "update-ref", ref, commitOID); err != nil {
		t.Fatal(err)
	}
	content := []byte("staged candidate\n")
	blobOID := gitTestGitInput(t, repo, content, "hash-object", "-w", "--stdin")
	if err := os.WriteFile(filepath.Join(repo, "file.txt"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := gitTestGit(t, repo, "update-index", "--add", "--cacheinfo", "100644,"+blobOID+",file.txt"); err != nil {
		t.Fatal(err)
	}
	return repo, blobOID
}

func gitAcceptedTrialStore(t *testing.T, candidate string) (*Store, string) {
	t.Helper()
	store := &Store{Root: t.TempDir()}
	benchmark := regressFixtureBenchmark()
	benchmark.Plan.Project = "Git plan test"
	benchmark.Plan.Goal = "Verify a staged tree proposal"
	trial := regressFixtureTrial()
	trial.Candidate = candidate
	trial.PlanHash = digest(benchmark)
	if err := store.Put("benchmarks", benchmark.Plan.ID, benchmark); err != nil {
		t.Fatal(err)
	}
	binding := binding{
		ID: trial.ID, Benchmark: trial.Benchmark, PlanHash: trial.PlanHash,
		Baseline: trial.Baseline, Candidate: trial.Candidate,
	}
	if _, err := sealTrial(store, mustJSONForGitTest(t, binding)); err != nil {
		t.Fatalf("seal accepted trial fixture: %v", err)
	}
	if _, err := process(store, mustJSONForGitTest(t, trial), true); err != nil {
		t.Fatalf("save accepted trial fixture: %v", err)
	}
	return store, trial.ID
}

func mustJSONForGitTest(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func gitTestGit(t *testing.T, repo string, args ...string) error {
	t.Helper()
	_, err := gitTestGitOutput(t, repo, nil, args...)
	return err
}

func gitTestGitInput(t *testing.T, repo string, input []byte, args ...string) string {
	t.Helper()
	out, err := gitTestGitOutput(t, repo, input, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func gitTestGitOutput(t *testing.T, repo string, input []byte, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = gitEnvironment()
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func gitObjectFilesForTest(t *testing.T, repo string) []string {
	t.Helper()
	var files []string
	root := filepath.Join(repo, ".git", "objects")
	if err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	slicesSortStringsForGitTest(files)
	return files
}

func slicesSortStringsForGitTest(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func decodeOIDForTest(t *testing.T, oid string) []byte {
	t.Helper()
	data, err := hex.DecodeString(oid)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func gitObjectOIDForTest(format, kind string, content []byte) string {
	object := append([]byte(fmt.Sprintf("%s %d\x00", kind, len(content))), content...)
	if format == "sha256" {
		sum := sha256.Sum256(object)
		return hex.EncodeToString(sum[:])
	}
	sum := sha1.Sum(object)
	return hex.EncodeToString(sum[:])
}

func testGitTreeOID(t *testing.T, blobOID, path string) string {
	t.Helper()
	body := append([]byte("100644 "+path+"\x00"), decodeOIDForTest(t, blobOID)...)
	return gitObjectOIDForTest("sha1", "tree", body)
}
