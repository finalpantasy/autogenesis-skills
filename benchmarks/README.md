# Can an agent write tests that catch regressions?

We asked four fresh coding agents to write tests for two production functions in this repository. Two received the [Evolve instructions](../skills/evolve/SKILL.md). Two worked from the source alone.

**Three submissions passed on unchanged code. One Evolve submission failed to compile.** The only pair with two runnable submissions tied. This pilot gives us no evidence of a benefit from adding Evolve to a single drafting pass.

| Task | Source alone | With Evolve |
| --- | --- | --- |
| [Pooled scoring](../skills/evolve/scripts/score.go) | [A](cases/score-a.txt) passed, caught 2 of 5 | [B](cases/score-b.txt) failed to compile, unscored |
| [Trial integrity](../skills/evaluate/scripts/eval/regress.go) | [B](cases/decision-b.txt) passed, caught 2 of 5 | [A](cases/decision-a.txt) passed, caught 2 of 5 |

[![The pooled scoring demo shows why weighting changes the decision](../assets/demo.png)](../examples/index.html)

The [interactive example](../examples/index.html) illustrates the pooled scoring task with synthetic data.

## What failed

The compiler caught a comparison between `json.RawMessage` and a string on line 14 of score B. That same test also uses different totals for the large group before and after the change. The scorer requires matching totals. We kept the original submission so the failure is reproducible.

Score A caught a reversed optimization direction and a missing denominator check. It missed changes to threshold equality, relative gain and zero improvement. Both trial integrity submissions caught exposed evidence and lack of independence. Both missed a reused version, a blank evidence reference and an ignored failed check.

The practical lesson is to let the agent compile and run its tests before handing them off. A follow-up should give **both** groups the same execution and repair budget, then grade the final submissions against new faults.

## Replay the grading

Review the [four submissions](cases/) first. They are executable Go test code. With Go 1.25 or newer, run from the repository root.

```sh
go run benchmarks/run.go
```

Compare standard output with [the recorded results](results.txt). Expect a compiler diagnostic on standard error. A successful replay means the grading process completed, even if a submission failed. The runner prepares temporary copies of production files, excludes the existing tests, and runs each submission against clean code and five one-change variants. It removes its temporary directory on exit. No model calls are involved.

## How we ran it

- We chose the ten source changes before dispatch. The [runner](run.go) lists every replacement. Agents received the task and production source scope, without the fault list. They shared a filesystem and were instructed to avoid peers and existing tests. One worker saw existing tests during setup and was replaced with a fresh worker before scoring.
- Each submission came from a separate Codex session using the same gpt-6-luna executor configuration at maximum reasoning effort. Each had at most six tool calls, a 100-line limit after gofmt, standard library only, and no network. The parent ran all tests centrally. We did not measure tokens or match elapsed time.
- The task prompts were “Write Go regression tests for pooled rate scoring and its safeguards” and “Write Go regression tests for decide's trial integrity safeguards.” The first allowed only score.go, the second only production Go files in the eval package. The treatment added “Read and apply skills/evolve/SKILL.md within these limits.” The comparison used “No skill instructions.”
- A submission must pass on unchanged code before its faults count. A passing test suite on altered code is a miss. A failing test on altered code counts as caught. We exclude the entire pair from head-to-head fault comparisons if either control fails and report the failure separately.
- Replay host was Windows with Go 1.27.5. The checked-in submissions and faults are visible to anyone with this package. Use fresh tasks and private faults for future comparisons.

One attempt per condition on two related functions cannot establish general agent quality. The pilot measures first drafts, excludes the normal edit–test–repair loop, and does not test Alien Research or the combined workflow.
