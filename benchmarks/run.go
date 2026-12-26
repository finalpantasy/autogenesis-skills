// Run from the repository root with go run benchmarks/run.go.
// This executes the bundled Go test submissions. Review them before running.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type fault struct{ label, before, after string }
type task struct {
	name, dir, file string
	faults          []fault
}

var tasks = []task{
	{"score", "skills/evolve/scripts", "score.go", []fault{
		{"equality", "if metric.Cmp(minimum.value) < 0", "if metric.Cmp(minimum.value) <= 0"},
		{"direction", "points.Sub(bestRate, candidateRate)", "points.Sub(candidateRate, bestRate)"},
		{"relative", "new(big.Rat).Quo(points, bestRate)", "new(big.Rat).Quo(points, candidateRate)"},
		{"denominator", "if prior.total.Cmp(current.total) != 0", "if false && prior.total.Cmp(current.total) != 0"},
		{"flat", "if points.Sign() <= 0", "if points.Sign() < 0"},
	}},
	{"decision", "skills/evaluate/scripts/eval", "regress.go", []fault{
		{"exposure", "if t.Exposed || !t.Independent", "if !t.Independent"},
		{"independence", "if t.Exposed || !t.Independent", "if t.Exposed"},
		{"identity", "else if t.Candidate == t.Baseline", "else if false"},
		{"reference", "if strings.TrimSpace(t.Evidence) == \"\"", "if false"},
		{"checks", "if !passed {", "if false && !passed {"},
	}},
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func read(path string) []byte     { b, err := os.ReadFile(path); must(err); return b }
func write(path string, b []byte) { must(os.WriteFile(path, b, 0600)) }

func main() {
	root, err := os.MkdirTemp("", "autogenesis-")
	must(err)
	defer os.RemoveAll(root)
	write(filepath.Join(root, "go.mod"), []byte("module trial\n\ngo 1.25.0\n"))
	var names []string
	for _, t := range tasks {
		files, err := filepath.Glob(filepath.Join(t.dir, "*.go"))
		must(err)
		for _, arm := range []string{"a", "b"} {
			test := read(filepath.Join("benchmarks", "cases", t.name+"-"+arm+".txt"))
			for _, f := range append([]fault{{label: "clean"}}, t.faults...) {
				name := t.name + "-" + arm + "-" + f.label
				names = append(names, name)
				dir := filepath.Join(root, name)
				must(os.Mkdir(dir, 0700))
				found := false
				for _, p := range files {
					base := filepath.Base(p)
					if strings.HasSuffix(base, "_test.go") || (t.name == "score" && base != t.file) {
						continue
					}
					data := read(p)
					if base == t.file {
						found = true
						if f.label != "clean" {
							if bytes.Count(data, []byte(f.before)) != 1 {
								panic("source drift: " + name)
							}
							data = bytes.Replace(data, []byte(f.before), []byte(f.after), 1)
						}
					}
					write(filepath.Join(dir, base), data)
				}
				if !found {
					panic("missing source: " + t.file)
				}
				write(filepath.Join(dir, "submission_test.go"), test)
			}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-p", "4", "-count=1", "-timeout=30s", "-json", "./...")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOENV=off", "GOFLAGS=", "GOCACHEPROG=", "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GO111MODULE=on")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	failed := map[string]bool{}
	ran := map[string]bool{}
	status := map[string]string{}
	logs := map[string]string{}
	for _, line := range bytes.Split(out, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var e struct{ Action, Package, ImportPath, Test, Output string }
		must(json.Unmarshal(line, &e))
		if e.Package == "" {
			e.Package = strings.Split(e.ImportPath, " ")[0]
		}
		n := strings.TrimPrefix(e.Package, "trial/")
		logs[n] += e.Output
		if e.Test != "" {
			if e.Action == "run" {
				ran[n] = true
			}
			if e.Action == "fail" {
				failed[n] = true
			}
		} else if e.Action == "pass" || e.Action == "fail" {
			status[n] = e.Action
		}
	}
	for _, n := range names {
		clean := strings.HasSuffix(n, "-clean")
		control := n[:strings.LastIndex(n, "-")] + "-clean"
		if status[control] == "fail" && (failed[control] || strings.Contains(logs[control], "submission_test.go:")) {
			if clean {
				fmt.Println(n, "failed-control")
				fmt.Fprint(os.Stderr, logs[n])
			} else {
				fmt.Println(n, "unscored")
			}
			continue
		}
		switch {
		case status[n] == "pass" && ran[n] && clean:
			fmt.Println(n, "pass")
		case status[n] == "pass" && ran[n]:
			fmt.Println(n, "miss")
		case !clean && status[n] == "fail" && failed[n] && ran[n] && !strings.Contains(logs[n], "panic:"):
			fmt.Println(n, "caught")
		default:
			panic(fmt.Sprintf("invalid result for %s (%v)\n%s", n, err, logs[n]))
		}
	}
	if ctx.Err() != nil {
		panic(ctx.Err())
	}
	if err != nil && len(failed) == 0 && !bytes.Contains(out, []byte("submission_test.go:")) {
		panic(err)
	}
}
