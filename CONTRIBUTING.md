# Contributing to Autogenesis

Start with a small example where the current instructions or tools make the wrong decision. Describe what you expected and why. Use invented inputs so anyone can reproduce the result without private prompts or project files.

## Changing a skill

Keep the trigger and first action in `SKILL.md`. Put longer procedures in the matching references folder. Check a prompt that should activate the skill and one that should leave it alone. For test ideas, see the [Evolve cases](skills/evolve/references/evaluate.md) and [Alien Research cases](skills/alien-research/references/evaluate.md).

## Changing a tool

Use an installed Go 1.25 or newer with telemetry local or off. Review the [local Go settings](skills/evolve/references/run.md#local-go-settings) before testing. Leave GO111MODULE unset for Evaluate so Go reads its go.mod. Run the relevant command in a POSIX shell from the repository root.

```sh
go test install.go install_test.go
(cd skills/evolve/scripts && go test score.go score_test.go)
(cd skills/evolve/scripts/replay && go test main.go main_test.go)
(cd skills/alien-research/tools && go test gapcheck.go gapcheck_test.go)
(cd skills/alien-research/tools/coverage && go test main.go main_test.go)
(cd skills/evaluate/scripts/eval && go test ./...)
```

Include a passing example and a counterexample. For threshold changes, check equality and the closest practical miss. If a check depends on the operating system, report what ran and what was skipped.

## Sharing results

State the baseline, candidate, budget and decision rule. Show individual losses alongside any aggregate gain. Label simulations clearly. Keep private evaluation cases, client data, machine paths, logs and experiment stores out of patches and screenshots.
