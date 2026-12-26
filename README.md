![Autogenesis — Experiments for coding agents.](assets/banner.svg)

<p align="center">
  <a href="https://github.com/finalpantasy/autogenesis-skills/archive/refs/heads/main.zip">Download ZIP</a> &nbsp; · &nbsp;
  <a href="#install">Install</a> &nbsp; · &nbsp;
  <a href="#try-the-experiment">Demos</a> &nbsp; · &nbsp;
  <a href="benchmarks/README.md">Benchmark</a> &nbsp; · &nbsp;
  <a href="#use-the-skills">Use the skills</a> &nbsp; · &nbsp;
  <a href="skills/evaluate/references/commands.md">CLI guide</a> &nbsp; · &nbsp;
  <a href="skills/evolve/references/sources.md">Research notes</a>
</p>

Autogenesis gives coding agents three skills to find an idea, test a change, and decide whether to keep it. You pick what counts as a win before the agent starts editing.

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
