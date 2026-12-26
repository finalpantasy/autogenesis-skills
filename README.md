![Autogenesis — Experiments for coding agents.](assets/banner.svg)

<p align="center">
  <a href="https://github.com/finalpantasy/autogenesis-skills/archive/refs/heads/main.zip">Download ZIP</a> &nbsp; · &nbsp;
  <a href="#install">Install</a> &nbsp; · &nbsp;
  <a href="#four-checks-from-real-projects">Field examples</a> &nbsp; · &nbsp;
  <a href="#try-the-experiment">Demos</a> &nbsp; · &nbsp;
  <a href="benchmarks/README.md">Benchmark</a> &nbsp; · &nbsp;
  <a href="#use-the-skills">Use the skills</a> &nbsp; · &nbsp;
  <a href="skills/evaluate/references/commands.md">CLI guide</a> &nbsp; · &nbsp;
  <a href="skills/evolve/references/sources.md">Research notes</a>
</p>

**Autogenesis helps coding agents decide which changes to keep.** Use Alien Research to find an approach, Evolve to try it and Evaluate to check the result on fresh cases.

Start with [a scheduler that cut the longest wait by eight minutes](#four-checks-from-real-projects). Would you keep the change if it also raised the median wait from zero to 30 seconds?

## Install

Download the ZIP above and open a terminal in the extracted folder. With Go 1.25 or later installed, run this command using the path to your existing project.

```sh
go run install.go -target codex -project "../my-project"
```

Add `-dry-run` to preview changes. The installer checks for conflicts first and skips identical copies. It only touches the selected skills directory.

| Target | Project folder |
| --- | --- |
| `-target codex` | `.agents/skills/` |
| `-target claude` | `.claude/skills/` |
| `-target antigravity` | `.agent/skills/` |

If your client uses another path, use `go run install.go -dest "../my-project/custom/skills"` instead. Restart the client and check that all three skills appear. To uninstall, remove only the three folders you added, after saving any local edits.

Review the [local Go settings](skills/evolve/references/run.md#local-go-settings) before running Go if your environment restricts downloads or telemetry.

## Four checks from real projects

These examples come from local QA. The scheduler numbers are from a simulation. The other observations come from a game save, a tool catalog and an editor test. Try the [local evidence checks](skills/evaluate/references/commands.md#check-the-evidence-before-scoring) to catch a replaced binary, a receipt from the wrong run or a cluster of timeouts. The prompts below show how to repeat each kind of check in your own project.

### A scheduler cut the longest wait by eight minutes. Would you ship it?

In a replay of 32 GPU jobs, a scheduling change helped the job that waited longest. The median wait rose from zero to 30 seconds.

| Wait for a GPU | Baseline | Candidate |
| --- | ---: | ---: |
| Median | 0 s | 30 s |
| 95th percentile | 0 s | 180 s |
| Longest | 849 s | 369 s |

For this walkthrough, require the longest wait to fall by at least one second, the same number of completed jobs and no increase in the 95th percentile. **Reject.** The longest wait fell by 480 seconds, but the 95th percentile rose by three minutes. We chose this rule after reviewing the logs. A release decision needs a fresh run with the rule fixed in advance.

Run the [queue example](examples/queue.json) from the repository root with Go 1.25 or later.

```sh
go run ./skills/evolve/scripts/score.go --require same_job_count --require p95_no_worse < examples/queue.json
```

<details>
<summary>PowerShell command</summary>

```powershell
Get-Content -Raw examples/queue.json | go run ./skills/evolve/scripts/score.go --require same_job_count --require p95_no_worse
```

</details>

The scorer returns `reject` with `worst_case_gain: 480`. It trusts the supplied checks. You can verify the failed check from the table above. Remove the `p95_no_worse` line and the preceding comma in a copy of the file. Keep the command unchanged. The verdict becomes `hold` because the evidence is missing. Both commands exit successfully, so automation must read the verdict.

> $evolve Replay the same jobs against both schedulers. Record the executable hash for each run. Stop if both runs used the same binary. Compare the longest wait, median, 95th percentile, completed job count and time over the memory budget. Keep the baseline if the 95th percentile rises, fewer jobs finish or the longest wait falls by less than one second.

### A truck drove nearly 18 km. Did the player get paid?

One run produced 737 samples and a screenshot near the destination. The save still showed $600. There was no completion record. **Hold.** An earlier build on a different route had a $310 payment, a saved balance of $910 and a completed job in the ledger. That proves the earlier route worked. It leaves the new route open.

> $evaluate Check the completion event, balance change and saved job count for the same build, route and run. Separate missing evidence from a confirmed failure. Tell me which observation would settle the question.

### The search succeeded. Did it find a tool?

A catalog returned success for three searches with **1, 9 and 0 matches**. The exact lookup for the absent tool failed as expected. A script that checked only the exit code would have reported a hit for all three.

> $alien-research Find an existing tool for this job. Search by operation and by name. Try a known tool and a deliberately absent name to check the search. Verify the best match against its implementation before proposing anything new.

[Check a specific search result](skills/alien-research/references/coverage.md#check-a-specific-result) or [try a faster trip with the wrong receipt](skills/evolve/references/run.md#verify-builds-and-outcomes). Both examples run locally.

### A model exported cleanly. What else moved?

After a 7.5 mm edit, two intended groups moved and the other nine stayed geometrically identical. Both exports passed validation. The group comparison checked for unintended movement that an export check alone could miss.

> $evolve Change the requested clearance. Compare each part with the original, check the displacement of both moving parts and verify that the nine fixed groups stay put. Run the geometry checks on both exports. Report any unintended movement.


## Would you ship a 25.5-point improvement?

Say you changed an agent's instructions. You agreed to keep the change if it solved at least two percentage points more tasks across your whole test set.

| Synthetic test set | Before | After | Gain |
| :--- | ---: | ---: | ---: |
| Small | 1 / 10 | 6 / 10 | +50 points |
| Large | 100 / 1,000 | 110 / 1,000 | +1 point |
| **All tasks** | **101 / 1,010** | **116 / 1,010** | **+1.49 points** |

Averaging the two rows gives each **group** the same weight. That answers a useful question if each group matters equally. Our rule gave each **task** the same weight. The agent solved 15 extra tasks out of 1,010. **Keep the original.**

## Try the experiment

Extract the [ZIP](https://github.com/finalpantasy/autogenesis-skills/archive/refs/heads/main.zip) and open either HTML file in your browser. Both demos work offline without Go.

1. [examples/index.html](examples/index.html) Move the large group from 110 to 116 successes and watch the decision change.
2. [examples/decision.html](examples/decision.html) See how the verdict changes when a faster candidate has a failed check or exposed test cases.

[![Interactive comparison of group and pooled gains](assets/demo.png)](examples/index.html)

To check the same numbers with the scorer, use an installed Go 1.25 or newer. First review the [local Go settings](skills/evolve/references/run.md#local-go-settings) in a fresh shell and confirm Go telemetry is local or off. Run the command from the repo root.

```sh
go run ./skills/evolve/scripts/score.go --pooled-rate --expect small --expect large --require same_tasks < examples/uneven.json
```

<details>
<summary>PowerShell command</summary>

```powershell
Get-Content -Raw examples/uneven.json | go run ./skills/evolve/scripts/score.go --pooled-rate --expect small --expect large --require same_tasks
```

</details>

Look for `"verdict":"reject"` and `"pooled_gain_points":"150/101"`. The scorer compares the exact fraction before rounding. In [the fixture](examples/uneven.json), change 110 to 116 and try again. The result becomes `eligible`. You still need fresh evidence before adopting the change.

## Use the skills

| When you need to… | Start here | What you get |
| :--- | :--- | :--- |
| Find an overlooked approach | [Alien Research](skills/alien-research/SKILL.md) | Prior work, evidence against the idea, and a cheap test |
| Improve a specific result | [Evolve](skills/evolve/SKILL.md) | A baseline, bounded trials, and the best verified version |
| Decide whether a change holds up | [Evaluate](skills/evaluate/SKILL.md) | An independent comparison with an accept, reject, or hold decision |

After installation, start a fresh Codex session in your project. Try this on a project with a test suite.

> $evolve Find the slowest repeatable test in this project. Try up to two changes. Keep one only if its median runtime over five runs falls by at least 10% with every original assertion intact. Show the timings and stop before committing.

For a stronger check, have a separate evaluator use [Evaluate](skills/evaluate/references/commands.md) on tasks the builder never saw. The local tools record your observations. You supply the independent evaluator and control who can see the test cases.

## What happened when we tested it?

Four agents wrote regression tests for this codebase. Three submissions passed on the original code. One Evolve-guided submission failed to compile. In the one task where both submissions ran, each caught two of five deliberately introduced faults.

[Read the pilot and replay the grading](benchmarks/README.md) before drawing conclusions. We tested first drafts only. We have no evidence yet that the full workflow improves agent performance.

## What stays private

The example uses invented counts. It shows how the scoring rule works. It says nothing about how much faster or more accurate a particular agent will be.

Evaluate stores experiment records in plaintext under `~/.agent-experiments` by default. Keep those records outside the repo, restrict access, and leave secrets out of prompts and logs. See [the evaluation guide](skills/evaluate/SKILL.md) for when to withhold a verdict.

---

[How the loop works](skills/evolve/references/run.md) · [Search strategy](skills/alien-research/references/search.md) · [Replay a run](skills/evolve/references/replay.md) · [Contributing](CONTRIBUTING.md) · [Apache 2.0](LICENSE)
