package main

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallTargetsAndIdenticalReruns(t *testing.T) {
	for _, test := range []struct {
		target string
		folder string
	}{
		{target: "codex", folder: ".agents"},
		{target: "claude", folder: ".claude"},
		{target: "antigravity", folder: ".agent"},
	} {
		t.Run(test.target, func(t *testing.T) {
			project := isolatedTempDir(t)
			output, stderr, err := runFromRepo(t, "-target", test.target, "-project", project)
			if err != nil {
				t.Fatalf("install failed: %v\nstderr: %s", err, stderr)
			}
			if !strings.Contains(output, "installed alien-research") ||
				!strings.Contains(output, "installed evaluate") ||
				!strings.Contains(output, "installed evolve") {
				t.Fatalf("install output does not list all skills: %s", output)
			}

			root := filepath.Join(project, test.folder, "skills")
			for _, skill := range []string{"alien-research", "evaluate", "evolve"} {
				matches, err := sameTree(mustSource(t), filepath.ToSlash(filepath.Join("skills", skill)), filepath.Join(root, skill))
				if err != nil || !matches {
					t.Fatalf("installed %s does not match source: matches=%v err=%v", skill, matches, err)
				}
			}

			// Evaluate contains a nested module. Verify it was not silently skipped.
			nestedModule := filepath.Join(root, "evaluate", "scripts", "eval", "go.mod")
			if _, err := os.Stat(nestedModule); err != nil {
				t.Fatalf("nested Evaluate module was not installed: %v", err)
			}

			const oldTimeUnix = int64(1_600_000_000)
			markedFile := filepath.Join(root, "evaluate", "SKILL.md")
			oldTime := time.Unix(oldTimeUnix, 0)
			if err := os.Chtimes(markedFile, oldTime, oldTime); err != nil {
				t.Fatalf("mark installed file: %v", err)
			}
			before, err := os.Stat(markedFile)
			if err != nil {
				t.Fatal(err)
			}

			output, stderr, err = runFromRepo(t, "-target", test.target, "-project", project)
			if err != nil {
				t.Fatalf("identical rerun failed: %v\nstderr: %s", err, stderr)
			}
			if !strings.Contains(output, "already installed evaluate") {
				t.Fatalf("identical rerun was not recognized: %s", output)
			}
			after, err := os.Stat(markedFile)
			if err != nil {
				t.Fatal(err)
			}
			if !before.ModTime().Equal(after.ModTime()) {
				t.Fatalf("identical rerun rewrote %s: mtime %v -> %v", markedFile, before.ModTime(), after.ModTime())
			}
		})
	}
}

func TestCustomDestinationDryRunAndInstall(t *testing.T) {
	dest := filepath.Join(isolatedTempDir(t), "custom-skills")
	output, stderr, err := runFromRepo(t, "-dest", dest, "-dry-run")
	if err != nil {
		t.Fatalf("dry run failed: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(output, "would install evaluate") {
		t.Fatalf("dry run output does not describe install: %s", output)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("dry run created destination: stat error=%v", err)
	}

	if _, stderr, err := runFromRepo(t, "-dest", dest); err != nil {
		t.Fatalf("custom install failed: %v\nstderr: %s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(dest, "evaluate", "scripts", "eval", "go.mod")); err != nil {
		t.Fatalf("custom install omitted nested module: %v", err)
	}
}

func TestRequiresExplicitDestinationAndValidOptionCombination(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"-project", t.TempDir()},
		{"-target", "codex", "-project", t.TempDir(), "-dest", t.TempDir()},
		{"-target", "codex", "-dest", t.TempDir()},
		{"-target", "unknown", "-project", t.TempDir()},
	} {
		if _, _, err := runFromRepo(t, args...); err == nil {
			t.Errorf("run(%q) succeeded, want validation error", args)
		}
	}
}

func TestConflictPreflightDoesNotPartiallyInstall(t *testing.T) {
	dest := isolatedTempDir(t)
	conflictDir := filepath.Join(dest, "evolve")
	if err := os.Mkdir(conflictDir, 0755); err != nil {
		t.Fatal(err)
	}
	conflictFile := filepath.Join(conflictDir, "SKILL.md")
	const userContent = "user-owned skill content\n"
	if err := os.WriteFile(conflictFile, []byte(userContent), 0644); err != nil {
		t.Fatal(err)
	}

	output, stderr, err := runFromRepo(t, "-dest", dest)
	if err == nil || !strings.Contains(err.Error(), "conflict") {
		t.Fatalf("run error = %v, want conflict\nstderr: %s", err, stderr)
	}
	if output != "" {
		t.Fatalf("installer started writing before preflight finished: %s", output)
	}
	for _, skill := range []string{"alien-research", "evaluate"} {
		if _, err := os.Lstat(filepath.Join(dest, skill)); !os.IsNotExist(err) {
			t.Fatalf("preflight conflict left partial %s install (err=%v)", skill, err)
		}
	}
	content, err := os.ReadFile(conflictFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != userContent {
		t.Fatalf("conflicting file was changed: %q", content)
	}
}

func TestRejectsDestinationSymlink(t *testing.T) {
	base := isolatedTempDir(t)
	actual := filepath.Join(base, "actual")
	if err := os.Mkdir(actual, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "linked")
	if err := os.Symlink(actual, link); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}

	_, stderr, err := runFromRepo(t, "-dest", filepath.Join(link, "skills"))
	if err == nil || !strings.Contains(err.Error(), "symlink or junction") {
		t.Fatalf("run error = %v, want symlink refusal\nstderr: %s", err, stderr)
	}
	if _, err := os.Lstat(filepath.Join(actual, "skills")); !os.IsNotExist(err) {
		t.Fatalf("installer wrote through destination symlink (err=%v)", err)
	}
}

func TestRejectsSymlinkInsideManagedSkill(t *testing.T) {
	dest := isolatedTempDir(t)
	target := filepath.Join(isolatedTempDir(t), "outside-skill")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dest, "evolve")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}

	_, stderr, err := runFromRepo(t, "-dest", dest)
	if err == nil || !strings.Contains(err.Error(), "symlink or junction") {
		t.Fatalf("run error = %v, want symlink refusal\nstderr: %s", err, stderr)
	}
	for _, skill := range []string{"alien-research", "evaluate"} {
		if _, err := os.Lstat(filepath.Join(dest, skill)); !os.IsNotExist(err) {
			t.Fatalf("symlink preflight left partial %s install (err=%v)", skill, err)
		}
	}
}

func TestRejectsWindowsJunction(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows junctions are only available on Windows")
	}
	base := isolatedTempDir(t)
	actual := filepath.Join(base, "actual")
	if err := os.Mkdir(actual, 0755); err != nil {
		t.Fatal(err)
	}
	junction := filepath.Join(base, "junction")
	command := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", junction, actual)
	if output, err := command.CombinedOutput(); err != nil {
		t.Skipf("could not create temporary junction: %v (%s)", err, bytes.TrimSpace(output))
	}
	t.Cleanup(func() { _ = os.Remove(junction) })

	_, stderr, err := runFromRepo(t, "-dest", filepath.Join(junction, "skills"))
	if err == nil || !strings.Contains(err.Error(), "symlink or junction") {
		t.Fatalf("run error = %v, want junction refusal\nstderr: %s", err, stderr)
	}
	if _, err := os.Lstat(filepath.Join(actual, "skills")); !os.IsNotExist(err) {
		t.Fatalf("installer wrote through destination junction (err=%v)", err)
	}
}

func TestRejectsDestinationInsideSourceSkillsTree(t *testing.T) {
	sourceRoot := sourceRootForTest(t)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relativeDest, err := filepath.Rel(cwd, filepath.Join(sourceRoot, "skills", "installer-output"))
	if err != nil {
		t.Fatal(err)
	}
	_, stderr, err := runFromRepo(t, "-dest", relativeDest)
	if err == nil || !strings.Contains(err.Error(), "inside the source skills tree") {
		t.Fatalf("relative destination error = %v, want source tree refusal\nstderr: %s", err, stderr)
	}
	if _, err := os.Lstat(filepath.Join(sourceRoot, "skills", "installer-output")); !os.IsNotExist(err) {
		t.Fatalf("installer created destination inside source tree (err=%v)", err)
	}

	if runtime.GOOS == "windows" {
		caseVariant := filepath.Join(strings.ToUpper(sourceRoot), "SKILLS", "case-variant")
		_, stderr, err = runFromRepo(t, "-dest", caseVariant)
		if err == nil || !strings.Contains(err.Error(), "inside the source skills tree") {
			t.Fatalf("case-variant destination error = %v, want source tree refusal\nstderr: %s", err, stderr)
		}
	}
}

func TestRejectsSourceSkillsSymlink(t *testing.T) {
	sourceRoot := isolatedTempDir(t)
	if err := os.Symlink(filepath.Join(sourceRootForTest(t), "skills"), filepath.Join(sourceRoot, "skills")); err != nil {
		t.Skipf("directory symlinks unavailable: %v", err)
	}
	dest := filepath.Join(isolatedTempDir(t), "destination")
	_, stderr, err := runFromRepo(t, "-source", sourceRoot, "-dest", dest)
	if err == nil || !strings.Contains(err.Error(), "symlink or junction") {
		t.Fatalf("run error = %v, want source symlink refusal\nstderr: %s", err, stderr)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("installer wrote from linked source (err=%v)", err)
	}
}

func TestRejectsMissingOrExtraSkillDirectories(t *testing.T) {
	for _, test := range []struct {
		name        string
		missing     string
		extra       string
		wantMessage string
	}{
		{name: "missing", missing: "evaluate", wantMessage: "missing bundled skill directories"},
		{name: "extra", extra: "unexpected", wantMessage: "unexpected bundled skill directory"},
	} {
		t.Run(test.name, func(t *testing.T) {
			sourceRoot := makeMinimalSource(t, test.missing, "", test.extra)
			dest := filepath.Join(isolatedTempDir(t), "destination")
			_, stderr, err := runFromRepo(t, "-source", sourceRoot, "-dest", dest)
			if err == nil || !strings.Contains(err.Error(), test.wantMessage) {
				t.Fatalf("run error = %v, want %q\nstderr: %s", err, test.wantMessage, stderr)
			}
			if _, err := os.Lstat(dest); !os.IsNotExist(err) {
				t.Fatalf("installer created destination from invalid source (err=%v)", err)
			}
		})
	}
}

func TestRejectsEveryMissingRequiredSourceFile(t *testing.T) {
	for _, missing := range requiredSkillFiles {
		t.Run(filepath.ToSlash(missing), func(t *testing.T) {
			sourceRoot := makeMinimalSource(t, "", missing, "")
			if _, err := openSource(sourceRoot); err == nil || !strings.Contains(err.Error(), "missing required bundled file") {
				t.Fatalf("openSource error = %v, want missing required file %q", err, missing)
			}
		})
	}
}

func runFromRepo(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	sourceRoot := sourceRootForTest(t)
	args = append([]string{"-source", sourceRoot}, args...)
	var stdout, stderr bytes.Buffer
	err := run(args, &stdout, &stderr)
	return stdout.String(), stderr.String(), err
}

func mustSource(t *testing.T) fs.FS {
	t.Helper()
	source, err := openSource(sourceRootForTest(t))
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func sourceRootForTest(t *testing.T) string {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate installer test source")
	}
	root, err := filepath.EvalSymlinks(filepath.Dir(sourceFile))
	if err != nil {
		t.Fatalf("resolve installer source root: %v", err)
	}
	return root
}

func isolatedTempDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve isolated temporary directory: %v", err)
	}
	return root
}

func makeMinimalSource(t *testing.T, missingSkill, missingFile, extraSkill string) string {
	t.Helper()
	root := isolatedTempDir(t)
	skillsRoot := filepath.Join(root, "skills")
	if err := os.Mkdir(skillsRoot, 0755); err != nil {
		t.Fatal(err)
	}
	for _, skill := range expectedSkillNames {
		if skill == missingSkill {
			continue
		}
		if err := os.Mkdir(filepath.Join(skillsRoot, skill), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if extraSkill != "" {
		if err := os.Mkdir(filepath.Join(skillsRoot, extraSkill), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, relativePath := range requiredSkillFiles {
		if relativePath == missingFile || (missingSkill != "" && strings.HasPrefix(relativePath, missingSkill+"/")) {
			continue
		}
		filePath := filepath.Join(skillsRoot, filepath.FromSlash(relativePath))
		if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filePath, []byte("fixture\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}
