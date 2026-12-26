package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

type installItem struct {
	name      string
	dest      string
	alreadyOK bool
}

var expectedSkillNames = []string{"alien-research", "evaluate", "evolve"}

var requiredSkillFiles = []string{
	"alien-research/SKILL.md",
	"alien-research/tools/coverage/main.go",
	"alien-research/tools/gapcheck.go",
	"evaluate/scripts/eval/bench.go",
	"evaluate/scripts/eval/checkpoint.go",
	"evaluate/scripts/eval/failures.go",
	"evaluate/scripts/eval/fresh.go",
	"evaluate/scripts/eval/gitplan.go",
	"evaluate/scripts/eval/go.mod",
	"evaluate/scripts/eval/guard.go",
	"evaluate/scripts/eval/hooks.go",
	"evaluate/scripts/eval/ledger.go",
	"evaluate/scripts/eval/library.go",
	"evaluate/scripts/eval/main.go",
	"evaluate/scripts/eval/metrics.go",
	"evaluate/scripts/eval/proof.go",
	"evaluate/scripts/eval/queue.go",
	"evaluate/scripts/eval/regress.go",
	"evaluate/scripts/eval/store.go",
	"evaluate/scripts/eval/telemetry.go",
	"evaluate/scripts/eval/types.go",
	"evaluate/SKILL.md",
	"evolve/scripts/replay/main.go",
	"evolve/scripts/score.go",
	"evolve/SKILL.md",
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "install:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.SetOutput(stderr)
	target := flags.String("target", "", "agent target: codex, claude, or antigravity (required with -project)")
	project := flags.String("project", "", "project directory to install into")
	dest := flags.String("dest", "", "custom skills root directory")
	source := flags.String("source", ".", "repository root containing the bundled skills directory")
	dryRun := flags.Bool("dry-run", false, "show planned changes without writing files")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments: %s", strings.Join(flags.Args(), " "))
	}

	if (*project == "") == (*dest == "") {
		return errors.New("specify exactly one of -project PATH or -dest PATH")
	}

	var destRoot string
	if *project != "" {
		if *target == "" {
			return errors.New("-target is required with -project")
		}
		projectPath, err := filepath.Abs(*project)
		if err != nil {
			return fmt.Errorf("resolve project path: %w", err)
		}
		if err := requireRealDirectory(projectPath); err != nil {
			return fmt.Errorf("project: %w", err)
		}
		subdir, err := skillsSubdirectory(*target)
		if err != nil {
			return err
		}
		destRoot = filepath.Join(projectPath, subdir, "skills")
	} else {
		if *target != "" {
			return errors.New("-target cannot be used with -dest; -dest is already the direct skills root")
		}
		var err error
		destRoot, err = filepath.Abs(*dest)
		if err != nil {
			return fmt.Errorf("resolve destination path: %w", err)
		}
	}

	sourceRoot, err := filepath.Abs(*source)
	if err != nil {
		return fmt.Errorf("resolve source path: %w", err)
	}
	if isSameOrDescendant(filepath.Join(sourceRoot, "skills"), destRoot) {
		return fmt.Errorf("destination %q is inside the source skills tree", destRoot)
	}
	sourceFS, err := openSource(sourceRoot)
	if err != nil {
		return err
	}
	return install(sourceFS, destRoot, *dryRun, stdout)
}

func skillsSubdirectory(target string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "codex":
		return filepath.Join(".agents"), nil
	case "claude":
		return filepath.Join(".claude"), nil
	case "antigravity":
		return filepath.Join(".agent"), nil
	default:
		return "", fmt.Errorf("unsupported -target %q (choose codex, claude, or antigravity)", target)
	}
}

func requireRealDirectory(path string) error {
	if err := rejectLinkComponents(path); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("cannot inspect %q: %w", path, err)
	}
	if isLinkOrJunction(info.Mode()) {
		return fmt.Errorf("refusing symlink or junction %q", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("%q is not a directory", path)
	}
	return nil
}

func openSource(sourceRoot string) (fs.FS, error) {
	root, err := filepath.Abs(sourceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve source path: %w", err)
	}
	if err := rejectLinkComponents(root); err != nil {
		return nil, fmt.Errorf("source: %w", err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("cannot inspect source root %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("source root %q is not a directory", root)
	}
	skillsPath := filepath.Join(root, "skills")
	if err := rejectLinkComponents(skillsPath); err != nil {
		return nil, fmt.Errorf("source: %w", err)
	}
	skillsInfo, err := os.Lstat(skillsPath)
	if err != nil {
		return nil, fmt.Errorf("cannot inspect bundled skills directory %q: %w", skillsPath, err)
	}
	if !skillsInfo.IsDir() {
		return nil, fmt.Errorf("bundled skills path %q is not a directory", skillsPath)
	}

	filesystem := os.DirFS(root)
	if err := validateSourceTree(filesystem, "skills"); err != nil {
		return nil, err
	}
	return filesystem, nil
}

func validateSourceTree(source fs.FS, root string) error {
	entries, err := fs.ReadDir(source, root)
	if err != nil {
		return fmt.Errorf("read bundled skills directory: %w", err)
	}
	expected := make(map[string]struct{}, len(expectedSkillNames))
	for _, name := range expectedSkillNames {
		expected[name] = struct{}{}
	}
	for _, entry := range entries {
		if isLinkOrJunction(entry.Type()) {
			return fmt.Errorf("refusing symlink or junction in source %q", path.Join(root, entry.Name()))
		}
		if !entry.IsDir() {
			return fmt.Errorf("bundled skills entry %q is not a directory", entry.Name())
		}
		if _, ok := expected[entry.Name()]; !ok {
			return fmt.Errorf("unexpected bundled skill directory %q", entry.Name())
		}
		delete(expected, entry.Name())
	}
	if len(expected) != 0 {
		missing := make([]string, 0, len(expected))
		for name := range expected {
			missing = append(missing, name)
		}
		return fmt.Errorf("missing bundled skill directories: %s", strings.Join(missing, ", "))
	}

	if err := fs.WalkDir(source, root, func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("read bundled source %q: %w", name, walkErr)
		}
		mode := entry.Type()
		if isLinkOrJunction(mode) {
			return fmt.Errorf("refusing symlink or junction in source %q", name)
		}
		if entry.IsDir() || mode.IsRegular() {
			return nil
		}
		return fmt.Errorf("refusing unsupported bundled source entry %q", name)
	}); err != nil {
		return err
	}
	for _, relativePath := range requiredSkillFiles {
		name := path.Join(root, relativePath)
		info, err := fs.Stat(source, name)
		if err != nil {
			return fmt.Errorf("missing required bundled file %q: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("required bundled path %q is not a regular file", name)
		}
	}
	return nil
}

func install(source fs.FS, destRoot string, dryRun bool, output io.Writer) error {
	root, err := filepath.Abs(destRoot)
	if err != nil {
		return fmt.Errorf("resolve skills root: %w", err)
	}
	plan, err := makePlan(source, root)
	if err != nil {
		return err
	}
	if dryRun {
		for _, item := range plan {
			if item.alreadyOK {
				fmt.Fprintf(output, "already installed %s at %s\n", item.name, item.dest)
			} else {
				fmt.Fprintf(output, "would install %s at %s\n", item.name, item.dest)
			}
		}
		return nil
	}

	if err := os.MkdirAll(root, 0755); err != nil {
		return fmt.Errorf("create skills root %q: %w", root, err)
	}
	if err := rejectLinkComponents(root); err != nil {
		return err
	}
	for _, item := range plan {
		if item.alreadyOK {
			fmt.Fprintf(output, "already installed %s at %s\n", item.name, item.dest)
			continue
		}
		if err := copySkill(source, item.name, root); err != nil {
			return err
		}
		fmt.Fprintf(output, "installed %s at %s\n", item.name, item.dest)
	}
	return nil
}

func makePlan(source fs.FS, destRoot string) ([]installItem, error) {
	if err := rejectLinkComponents(destRoot); err != nil {
		return nil, err
	}
	rootInfo, err := os.Lstat(destRoot)
	switch {
	case err == nil:
		if isLinkOrJunction(rootInfo.Mode()) {
			return nil, fmt.Errorf("refusing symlink or junction %q", destRoot)
		}
		if !rootInfo.IsDir() {
			return nil, fmt.Errorf("skills root %q is not a directory", destRoot)
		}
	case errors.Is(err, os.ErrNotExist):
		// The root is created only after every bundled skill has passed preflight.
	case err != nil:
		return nil, fmt.Errorf("inspect skills root %q: %w", destRoot, err)
	}

	skills, err := fs.ReadDir(source, "skills")
	if err != nil {
		return nil, fmt.Errorf("read bundled skills: %w", err)
	}
	plan := make([]installItem, 0, len(skills))
	for _, skill := range skills {
		if !skill.IsDir() {
			return nil, fmt.Errorf("bundled skills contains non-directory entry %q", skill.Name())
		}
		name := skill.Name()
		dest := filepath.Join(destRoot, name)
		if err := rejectLinkComponents(dest); err != nil {
			return nil, err
		}
		info, err := os.Lstat(dest)
		if errors.Is(err, os.ErrNotExist) {
			plan = append(plan, installItem{name: name, dest: dest})
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("inspect existing skill %q: %w", dest, err)
		}
		if isLinkOrJunction(info.Mode()) {
			return nil, fmt.Errorf("refusing symlink or junction %q", dest)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("conflict at %q: expected a skill directory", dest)
		}
		matches, err := sameTree(source, filepath.ToSlash(filepath.Join("skills", name)), dest)
		if err != nil {
			return nil, err
		}
		if !matches {
			return nil, fmt.Errorf("conflict at %q: existing skill differs from the bundled version", dest)
		}
		plan = append(plan, installItem{name: name, dest: dest, alreadyOK: true})
	}
	return plan, nil
}

func sameTree(source fs.FS, sourceDir, destDir string) (bool, error) {
	sourceEntries, err := fs.ReadDir(source, sourceDir)
	if err != nil {
		return false, fmt.Errorf("read bundled skill %q: %w", sourceDir, err)
	}
	destEntries, err := os.ReadDir(destDir)
	if err != nil {
		return false, fmt.Errorf("read installed skill %q: %w", destDir, err)
	}
	if len(sourceEntries) != len(destEntries) {
		return false, nil
	}
	for i, sourceEntry := range sourceEntries {
		destEntry := destEntries[i]
		if sourceEntry.Name() != destEntry.Name() {
			return false, nil
		}
		destPath := filepath.Join(destDir, destEntry.Name())
		info, err := os.Lstat(destPath)
		if err != nil {
			return false, fmt.Errorf("inspect installed path %q: %w", destPath, err)
		}
		if isLinkOrJunction(info.Mode()) {
			return false, fmt.Errorf("refusing symlink or junction %q", destPath)
		}
		if sourceEntry.IsDir() {
			if !info.IsDir() {
				return false, nil
			}
			matches, err := sameTree(source, path.Join(sourceDir, sourceEntry.Name()), destPath)
			if err != nil || !matches {
				return matches, err
			}
			continue
		}
		if !info.Mode().IsRegular() || info.IsDir() {
			return false, nil
		}
		sourcePath := path.Join(sourceDir, sourceEntry.Name())
		want, err := fs.ReadFile(source, sourcePath)
		if err != nil {
			return false, fmt.Errorf("read bundled file %q: %w", sourcePath, err)
		}
		got, err := os.ReadFile(destPath)
		if err != nil {
			return false, fmt.Errorf("read installed file %q: %w", destPath, err)
		}
		if !bytesEqual(want, got) {
			return false, nil
		}
	}
	return true, nil
}

func copySkill(source fs.FS, name, destRoot string) error {
	sourceDir := path.Join("skills", name)
	destDir := filepath.Join(destRoot, name)
	stageDir, err := os.MkdirTemp(destRoot, "."+name+".install-*")
	if err != nil {
		return fmt.Errorf("create staging directory for %q: %w", name, err)
	}
	defer os.RemoveAll(stageDir)
	if err := writeSkillTree(source, sourceDir, stageDir); err != nil {
		return fmt.Errorf("stage skill %q: %w", name, err)
	}

	if err := rejectLinkComponents(destDir); err != nil {
		return err
	}
	if _, err := os.Lstat(destDir); err == nil {
		return fmt.Errorf("conflict at %q: destination appeared during install", destDir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect skill destination %q: %w", destDir, err)
	}
	if err := os.Mkdir(destDir, 0755); err != nil {
		return fmt.Errorf("claim skill destination %q without overwriting: %w", destDir, err)
	}

	info, err := os.Lstat(destDir)
	if err != nil {
		_ = os.Remove(destDir)
		return fmt.Errorf("inspect created skill directory %q: %w", destDir, err)
	}
	created := []createdPath{{path: destDir, info: info}}
	if err := publishStagedTree(stageDir, destDir, &created); err != nil {
		removeCreatedPaths(created)
		return fmt.Errorf("publish staged skill %q: %w", name, err)
	}
	return nil
}

func writeSkillTree(source fs.FS, sourceDir, destDir string) error {
	return fs.WalkDir(source, sourceDir, func(sourcePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if sourcePath == sourceDir {
			return nil
		}
		rel := strings.TrimPrefix(sourcePath, sourceDir+"/")
		destPath := filepath.Join(destDir, filepath.FromSlash(rel))
		if entry.IsDir() {
			if err := os.Mkdir(destPath, 0755); err != nil {
				return fmt.Errorf("create directory %q: %w", destPath, err)
			}
			return nil
		}
		if isLinkOrJunction(entry.Type()) || !entry.Type().IsRegular() {
			return fmt.Errorf("refusing unsupported bundled entry %q", sourcePath)
		}
		data, err := fs.ReadFile(source, sourcePath)
		if err != nil {
			return fmt.Errorf("read bundled file %q: %w", sourcePath, err)
		}
		file, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return fmt.Errorf("create file %q without overwriting: %w", destPath, err)
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil {
			_ = os.Remove(destPath)
			return fmt.Errorf("write file %q: %w", destPath, writeErr)
		}
		if closeErr != nil {
			_ = os.Remove(destPath)
			return fmt.Errorf("close file %q: %w", destPath, closeErr)
		}
		return nil
	})
}

type createdPath struct {
	path string
	info os.FileInfo
}

func publishStagedTree(stageDir, destDir string, created *[]createdPath) error {
	entries, err := os.ReadDir(stageDir)
	if err != nil {
		return fmt.Errorf("read staged tree %q: %w", stageDir, err)
	}
	for _, entry := range entries {
		sourcePath := filepath.Join(stageDir, entry.Name())
		destPath := filepath.Join(destDir, entry.Name())
		info, err := os.Lstat(sourcePath)
		if err != nil {
			return fmt.Errorf("inspect staged path %q: %w", sourcePath, err)
		}
		if isLinkOrJunction(info.Mode()) {
			return fmt.Errorf("refusing staged symlink or junction %q", sourcePath)
		}
		if info.IsDir() {
			if err := os.Mkdir(destPath, 0755); err != nil {
				return fmt.Errorf("create directory %q without overwriting: %w", destPath, err)
			}
			createdInfo, err := os.Lstat(destPath)
			if err != nil {
				_ = os.Remove(destPath)
				return fmt.Errorf("inspect created directory %q: %w", destPath, err)
			}
			*created = append(*created, createdPath{path: destPath, info: createdInfo})
			if err := publishStagedTree(sourcePath, destPath, created); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("refusing unsupported staged entry %q", sourcePath)
		}
		data, err := os.ReadFile(sourcePath)
		if err != nil {
			return fmt.Errorf("read staged file %q: %w", sourcePath, err)
		}
		file, err := os.OpenFile(destPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return fmt.Errorf("create file %q without overwriting: %w", destPath, err)
		}
		createdInfo, statErr := file.Stat()
		if statErr == nil {
			*created = append(*created, createdPath{path: destPath, info: createdInfo})
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if statErr != nil {
			_ = os.Remove(destPath)
			return fmt.Errorf("inspect created file %q: %w", destPath, statErr)
		}
		if writeErr != nil {
			return fmt.Errorf("write file %q: %w", destPath, writeErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close file %q: %w", destPath, closeErr)
		}
	}
	return nil
}

func removeCreatedPaths(created []createdPath) {
	for i := len(created) - 1; i >= 0; i-- {
		entry := created[i]
		current, err := os.Lstat(entry.path)
		if err == nil && entry.info != nil && os.SameFile(entry.info, current) {
			_ = os.Remove(entry.path)
		}
	}
}

func rejectLinkComponents(pathname string) error {
	abs, err := filepath.Abs(pathname)
	if err != nil {
		return fmt.Errorf("resolve path %q: %w", pathname, err)
	}
	for current := filepath.Clean(abs); ; current = filepath.Dir(current) {
		info, err := os.Lstat(current)
		if err == nil {
			if isLinkOrJunction(info.Mode()) {
				return fmt.Errorf("refusing symlink or junction %q", current)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("inspect path %q: %w", current, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
	}
	return nil
}

func isLinkOrJunction(mode fs.FileMode) bool {
	// Go reports Windows junctions as ModeIrregular and symbolic links as
	// ModeSymlink. On Unix, ModeIrregular also safely rejects special nodes.
	return mode&(fs.ModeSymlink|fs.ModeIrregular) != 0
}

func isSameOrDescendant(parent, child string) bool {
	parent = filepath.Clean(parent)
	child = filepath.Clean(child)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		parent = strings.ToLower(parent)
		child = strings.ToLower(child)
	}
	if child == parent {
		return true
	}
	return strings.HasPrefix(child, parent+string(os.PathSeparator))
}

func bytesEqual(a, b []byte) bool {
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
