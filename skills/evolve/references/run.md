# Running and resuming Evolve

## Start with a small record

Even local Git status, diff and staging commands can invoke configured monitors, diff drivers or filters. Before the first affected command, even for a baseline, check the effective configuration and helper files. Repeat after configuration changes. If uncertain, inspect files and metadata directly through a trusted reader. Continue independent checks and hold only the affected action.

Use the project's existing log when available. A short table in working context suffices for small jobs. For long runs, use authorized local task storage outside the product under the host's disk rules. Keep the goal, scope, protected inputs, exact check or viewing conditions, environment, minimum gain and remaining budget. Record artifact and evaluator identities, including relevant local changes, fixtures, tools and rubric versions. Use paths or digests when suitable. For interruptible work keep the comparison ID and original limits in a separate checkpoint. Omit secrets and private samples.

| Trial | Parent | Change | Observations | Required checks | Decision |
| --- | --- | --- | --- | --- | --- |
| 0 | original | unchanged | 84, 85, 84 ms | exact output and edge cases pass | baseline |
| 1 | 0 | skip empty fields | 41, 42, 40 ms | empty field missing | reject and restore 0 |
| 2 | 0 | reuse parser state | 62, 61, 62 ms | exact output, independent replay passes | keep 2 |

When a comparison depends on research, link the exact job, version, search window, query and evidence IDs to the baseline in this record. If a current baseline check is required, last week's successful search cannot fill today's missing result. Keep the attempt spent. A measured 84 → 62 ms gain can stand while the comparison with today's best remains open.

## Compare measurements

- Fix the metric, benchmark revision, inputs, case IDs, units, denominator, weights, stopping rule and minimum gain before testing. Verify comparable outputs and match attempted and completed cases before promoting. A subset can screen cheaply. If the contract changes, rerun both versions. Use the available equipment within the required order and budget. Interleave versions when allowed. Report what a fixed order leaves unresolved. Preserve cold starts when they matter. Warm up only for steady state. For a suspect benchmark, compare the same build under two labels first. A spurious winner calls for fixing the measurement.
- For a fixed aggregate, rule out success early only if the [best possible completion](https://github.com/apache/lucene/blob/022ac7163bb080fdbfd9a4c65c4a8d945444f00d/lucene/core/src/java/org/apache/lucene/search/WANDScorer.java#L333-L349) still misses the target. Suppose ten cases worth 0–10 each must total at least 85. Two scores of 5 project to 50 but leave 90 possible. Three scores of 5 can still reach 85. Four leave at most 80. Preserve any independent hard failure. If a proxy or budget stops the run while success remains possible, leave that aggregate unresolved.
- Repeat at the level where results vary. A thousand timings in one process are one process launch. Check totals by independent group as well as by condition. Averages can hide changes in which groups or stages contribute. If builds vary, compare independent builds too. For deterministic properties such as byte count, one measurement and a correctness check may suffice. For noisy effects use the project's paired analysis if available. Keep losses and failed trials. Hold an unstable result.
- For reliability comparisons, match the planned cases and repeats across versions. Record the first attempt of every scheduled repeat, even after early success. Keep failure-triggered retries separate. If a required repeat is missing, hold the reliability claim. Check that your report preserves each attempt. Some [JUnit exports](https://github.com/pytest-dev/pytest-rerunfailures/blob/d2a8f4c21bc546698f4a23b8b1e90a61d39b996e/tests/test_pytest_rerunfailures.py#L1351-L1376) can hide a recovered failure.
- When claiming a population gain after many tries, reserve fresh confirmation data and account for all chances to declare a winner. For example, with up to 20 planned confirmations and a 5% overall false-positive limit, allow at most 0.25% per valid test, including retries. Each test must remain valid given prior selections. Fix its sample size before looking or use a method valid at each stopping time. A screen on observed pairs alone supports no such claim.
- For qualitative work, cite the exact passage, region or action affecting the original brief. For a close call or a consequential model judgment, hide author, date, version and rationale. Compare the same artifacts and brief in both orders in fresh contexts where available. Reveal the mapping afterward. If the preferred artifact changes, hold the claim. Calibrate each new judge or rubric with a known success and a plausible partial fix. For a decisive user preference, include an otherwise valid pair that differs on that preference. Rescore both versions under the same conditions.
- For simulations, pair recorded external inputs or use separate random streams for each source. A shared seed can change later arrivals when one build draws an extra retry. Let the builds make different decisions. Vary the inputs across pairs.
- For traffic that arrives independently of responses, match planned arrivals within each comparison. Vary timing deliberately when testing a timing effect. Count every late, dropped or unstarted request and time completions from the planned arrival. Reconcile IDs from source through admission to completion. Drain the queue or account for work still pending before diagnosing loss. Check whether the generator fell behind. Preserve response-dependent timing for users who wait before continuing.

### Local Go settings

For all helper and test commands use a trusted, already installed Go 1.21+ in a disposable console. Run the examples from the directory containing the loaded `SKILL.md`. If several versions are installed, replace `go` in each example with the path to the same trusted executable throughout. In PowerShell use `&` before a quoted path. Use these PowerShell settings first to ignore ambient build flags and compiler cache helpers and prevent toolchain downloads. The compiler uses its normal local cache. The helpers only need reviewed input on stdin.

```powershell
$env:GOENV = 'off'
$env:GOFLAGS = $null
$env:GOCACHEPROG = $null
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
$env:GOWORK = 'off'
$env:GO111MODULE = 'off'
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = $OutputEncoding
```

In a disposable POSIX shell use `export GOENV=off GOFLAGS= GOCACHEPROG= GOTOOLCHAIN=local GOPROXY=off GOWORK=off GO111MODULE=off` and supply UTF-8 input. To adapt the examples to POSIX, save the JSON payload as BOM-free UTF-8 and append `< input.jsonl` to the Go command. In PowerShell, use the pipes shown below. Preserve the single empty line between the two blocks for `--reconcile`. These settings do not control [Go telemetry](https://go.dev/doc/telemetry). On Go 1.23+, `local` records counters without uploading and `off` disables collection. Unless Go’s own telemetry uploads are explicitly approved, confirm a non-uploading mode before launching Go. Even a Go status command can start the uploader in `on` mode. If uncertain, use a network-isolated runner or compare by hand. Leave account settings unchanged.

### Verify builds and outcomes

Before testing, decide whether the claim requires distinct builds, an outcome from the same run, or both. With the three skills installed together and Go 1.25+, use the [Evaluate evidence commands](../../evaluate/references/commands.md#check-the-evidence-before-scoring). Otherwise inspect the same evidence manually. Keep the baseline when evidence is missing.

From Evolve's directory with the local settings above, try this synthetic example in a POSIX shell.

```sh
echo '{"score":{"direction":"min","min_gain":1,"best":[42],"candidate":[30],"checks":{"budget":true}},"outcome":{"run":"trip-b","expected":{"paid":"yes"},"observed":{"paid":{"run":"trip-a","value":"yes"}}}}' |
  go -C ../evaluate/scripts/eval run . guard-score |
  go run ./scripts/score.go --require budget --require run_outcome
```

The faster trip saves 12 seconds, but the receipt belongs to trip A. Expect **hold**. Change the observed run to `trip-b` for **eligible**, then change its value to `no` for **reject**. Stop on tool errors. Inspect the JSON verdict even when the process succeeds.

Pass the original score under `score`. Include `outcome` for a same-run check and `artifacts` for a distinct-build comparison. Use the same objects as the standalone diagnostics. Keep `--require run_outcome` and/or `--require artifact_identity` in the frozen plan to catch a whole missing section. The generated score also records the supplied requirements in `required_evidence`. A missing observation therefore holds even without repeating the flag. The helper refuses prefilled evidence checks. It trusts the observations you supply. Verify their provenance and apply the usual independent review.

### Numeric screen

Send one complete UTF-8 JSON object without a byte-order mark. For a check name beginning with a dash, use `--require=-name`. If using [replay](replay.md#supply-and-interpret-the-record), choose check names valid in both tools or record a unique, stable mapping to replay IDs before testing.

```powershell
'{"direction":"min","min_gain":2,"best":[84,85,84],"candidate":[62,61,62],"checks":{"contract":true,"held_out":true}}' | go run ./scripts/score.go --require contract --require held_out
```

**Choose the question before seeing results.** The default checks whether every candidate observation beats every prior observation. Use `--paired` for a predeclared gain on every matched case. Use `min_gain` for an absolute difference in the input units. Evaluate an overall target on the specified total, rate or other aggregate. Matching cases for a fair test does not require each to pass. Report local losses. Treat them as disqualifying only where the agreed rules require it. Use the project's analysis for uncertainty.

For an overall share, count each planned opportunity once and divide total successes by total opportunities. For example, 9/10 and 11/90 become 8/10 and 17/90. The share rises from 20/100 to 25/100 even though the smaller group declines. Averaging the two group rates answers a different question. An explicit floor for either group remains binding.

Check the metric, unit and denominator on the original receipts. A 30 ms geometric mean for cases taking 10 and 90 ms cannot be compared with 10 ms for just the first case. Convert both sides to one scale before scoring. For example, 0.12 s against 100 ms is 120 ms against 100 ms, a 20% slowdown. Passing `0.12` and `100` as if they shared units reverses the decision.

**Across observations.** Use arrays of equal length. For `min`, subtract the slowest candidate from the fastest prior time. For `max`, subtract the highest prior value from the lowest candidate. The example above gains at least 22 ms.

**Within matched cases.** Plan an ID for each workload and repetition. Match settings, warmup and inputs within each pair. Vary run order if permitted. Record the preceding build and reset when one run can affect the next. Even balanced orders can reward switching builds. If users run one build repeatedly, reserve time to compare each build after itself. Hold the claim if the relevant starting state is untested. Use one value per ID per version. The tool matches by name and takes the smallest directed gain.

```powershell
'{"direction":"min","min_gain":10,"best":{"light-1":101,"heavy-1":151},"candidate":{"heavy-1":136,"light-1":86},"checks":{"parity":true}}' | go run ./scripts/score.go --paired --expect light-1 --expect heavy-1 --require parity
```

Each case improves 15 ms, so the paired screen is eligible. The across-observation screen on these numbers gives 101 − 136 = −35 ms and rejects. Never change rules to rescue a result. Supply one `--expect` per planned ID so a case missing on both sides is caught. Without the list the tool can compare only the two supplied sets. Use 1–64 ASCII characters, a letter or digit first, then letters, digits, dot, underscore or hyphen. IDs are case sensitive. Check labels against original receipts. An incomplete pair invalidates the screen. A verified miss on a mandatory case still rules out the candidate. Retain the attempt. Rerun a block only when needed and allowed.

**Percentage per case.** In paired mode you can replace `min_gain` with `min_gain_percent`. Use a nonnegative percentage and strictly positive baselines. Supply unrounded values. The tool compares each directed gain × 100 with the required percentage × that case's baseline.

Keep the original counts for rates. With a shared denominator, 3/7 to 6/7 gains exactly 100% relative. Rounding each rate separately can make it fail. For that relative test, compare 3 with 6 directly. For points or unequal denominators, compare exact fractions by cross-multiplication. The helper accepts finite decimals. Do the check by hand if those cannot preserve the comparison.

State the unrounded gain against the actual threshold. From 20% to 25% the gain is 5 percentage points, or 25% relative to the original 20%. That clears a 10% relative target and misses a 10-point target. For a point target, use or derive the matched baseline. A relative change alone gives no exact point difference. Keep each population’s baseline and gain together. Neither supplies a missing value for a different population. For each required case, five points means `min_gain: 0.05` on fractions or `min_gain: 5` on a 0–100 scale. In `--paired` mode, `min_gain_percent: 25` works on either scale.

```powershell
'{"direction":"min","min_gain_percent":10,"best":{"A":100.01,"B":200},"candidate":{"A":90.01,"B":180},"checks":{"ok":true}}' | go run ./scripts/score.go --paired --expect A --expect B --require ok
```

Expect `reject`. B meets 10% exactly. A improves by 10 but needs 10.001. Rounding the inputs to 100 and 90 would hide the miss. `limiting_percent_case` identifies the smallest percentage gain, first ID in ASCII order on ties. `worst_case_gain` stays in absolute units and can come from a different case. Even at zero threshold every case must strictly improve.

For percentage comparisons, `numeric_outcome` gives the measured `better`, `flat` or `worse` result for [replay](replay.md#supply-and-interpret-the-record), independent of the checks. Suppose two cases start at 100 and 1,000 with a 10% target for reducing time. Results of 80 and 890 qualify numerically. Results of 80 and 910 miss on the second case. Both show an absolute minimum gain of 20. If a check fails, both verdicts are `reject`, but the numeric results remain `better` and `flat` respectively. Keep the check failure in the record.

**Read the result.** Use `min_gain_percent` only for a required relative gain on every matched case. For a [repair judged on an absolute target alone](replay.md#supply-and-interpret-the-record), verify that target directly. Declare each mandatory threshold and deadline as well as other safeguards with `--require name` and in [replay](replay.md#supply-and-interpret-the-record). A gain alone cannot establish an absolute target. Record `false` for a measured miss and omit a pending check from the `checks` object. A goal used only to stop further improvement is separate. Use `{}` for no observed checks only with a declared `--require`. Never invent a passing check. A nonzero exit leaves the comparison unverified. Read the diagnostic for the cause. After a successful run, a failed check, nonpositive gain or gain below the minimum gives `reject`, even with another check missing. A qualifying gain with a missing required check gives `hold`. A qualifying gain with all required checks passing gives `eligible`. For a fixed `min_gain`, classify a positive gain below the minimum as `flat` in replay. Keep the measured outcome separate from safeguards. Verify separate targets and fresh evidence before accepting. Neither screen establishes significance or detects omissions from both plan and data. One outlier can block a useful change. Input limits are 1 MiB of JSON, 256 bytes per decimal and exponents from −1000 to 1000. The gain is an exact JSON number. Preserve its raw token or use an exact decimal parser. PowerShell `ConvertFrom-Json` can round tiny gains to zero or reject very large ones.

### Pooled rate screen

Use `--pooled-rate` when the outcome is an event count over an exposure or opportunity count. Give `best` and `candidate` objects keyed by the planned case IDs. Each case value must contain exactly `events` and `total`; both are unsigned integer JSON tokens, `total` must be positive, and `events` cannot exceed `total`. The same case must use the same total on both sides. Each count token is limited to 256 digits. The full input limit remains 1 MiB with JSON nesting up to 32 levels.

Provide one `--expect` for every planned ID. The supplied IDs must exactly match both objects. `--pooled-rate` cannot be combined with `--paired`, and it requires exactly one nonnegative threshold: `min_gain_points` or `min_gain_percent`. Thresholds use the existing finite-decimal bounds: a 256-byte token and an exponent magnitude no greater than 1000. A points gain is the directed difference between the pooled event fractions multiplied by 100, in percentage points. A relative gain is that points gain divided by the positive pooled baseline rate, in percent. For `direction: "min"`, a lower candidate rate improves; `max` reverses the sign. Pooled output reports `worst_case_gain: null`, `pooled_gain_points`, and, for a relative threshold, `pooled_gain_percent` as exact rational strings.

Pooled counts weight cases by their totals. That can hide a local loss: this example raises the small case from 90% to 100%, while the larger case improves enough to move the pooled rate from 20% to 18%. The two point gain meets the 2 point threshold. Check the case-level observations separately when each case must improve.

```powershell
@'
{"direction":"min","min_gain_points":2,"best":{"small":{"events":9,"total":10},"large":{"events":11,"total":90}},"candidate":{"small":{"events":10,"total":10},"large":{"events":8,"total":90}},"checks":{"parity":true}}
'@ | go run ./scripts/score.go --pooled-rate --expect small --expect large --require parity
```

```json
{"verdict":"eligible","worst_case_gain":null,"reason":"observed pooled gain meets min_gain_points and all supplied checks pass","comparison":"pooled-rate","numeric_outcome":"better","pooled_gain_points":"2"}
```

## Verify the evaluator

Use the cheapest applicable controls. Keep measurements and checks tied to the same candidate, comparator, evaluator and inputs. If a check [rewrites a measured dependency](https://github.com/TheGreenCedar/codex-autoresearch/blob/e9036bb8f9219bc964e346eeb93a20266481de3d/plugins/codex-autoresearch/tests/outcome-worker.test.ts#L168-L200), repeat affected measurements and checks on a stable copy.

Write down the expected result from the contract before inspecting candidate output. Run the same check on a known good result and a plausible incomplete implementation. For a $100 sale with two refunds of $30 and $20, the remaining balance is $50. A partial fix that handles only the first refund reports $70. A check for "less than $100" accepts both. Check the actual balance and confirm the failure points to the missing refund. A setup failure invalidates the control. If the requirement permits multiple implementations, check a valid alternative as well. A test that insists on an internal helper can reject a correct inlined implementation. Keep deliberately faulty variants isolated. When a check changes, explain why, repeat controls and rebaseline. Link each safeguard to its observed result. Inspect individual attempts even on a successful exit. A passing retry cannot erase a confirmed violation. Hold an unexplained failure. A mock that always succeeds leaves the real safeguard unverified. Test the judge with the same success report and one [changed receipt](https://github.com/ServiceNow/webarena-verified/blob/6473f72db5dcefc97b5725b59e734504edc28a21/tests/api/test_evaluation_api_navigation_tasks.py#L534-L625). In a disposable fixture, a claimed save should fail verification if an independent read finds the original value. If the threshold was chosen after seeing results, label the finding exploratory and confirm with fresh data under a fixed rule.

Vary one irrelevant feature, then change the answer independently. For a [JSON object](https://www.rfc-editor.org/rfc/rfc8259.html#section-4), move the requested key itself. Both `{"id":17,"limit":3}` and `{"limit":3,"id":17}` must return 17. Check `{"limit":3,"id":29}` against 29. The first pair rules out a fixed position and the third rules out a constant 17. With only two tests, aim to catch both shortcuts and say which changes you could not isolate.

If reusing expensive results, rerun affected and uncertain cases. Spot-check a supposedly unaffected example from each relevant group against the current work. Compare both behavior and score. A mismatch or missing result invalidates reuse for that group. Always run the required final checks. For a new regression, shrink the input or action sequence while preserving the same failure on the broken version. Confirm the reduced case passes after repair.

Before a blind test, verify the artifact, evaluator and input revisions. For a blind qualitative review, hide identities and irrelevant cues. For an evaluator that receives hidden answers, run a synthetic case through the actual path. Require **both observations on that same run**.

1. The evaluator received the distinctive dummy answer and gave the independently expected score.
2. The builder could see neither answer nor score in feedback, metadata, caches, files or retained memory.

If either observation fails or is unknown, keep the reserve sealed. Fix the path and repeat both checks with a new dummy. Missing delivery cannot prove isolation. A clean run covers only the tested path. Check real access separately. A dummy leak alone spends no real cases. Preserve a demonstrably unopened reserve. Count real or uncertain exposure as spent.

Record the finalist, evaluator and reserve group before requesting confirmation. Reserve whole groups when generalization matters. If the goal is a new customer, ten new rows from a customer seen during tuning are insufficient. Keep held-out answers away from builders. If even a pass or fail influences revision or selection, move that whole exposed group into development and confirm the next finalist on a fresh group. When independent evidence runs out, keep the last verified version and mark broader claims provisional.

## Find a better hypothesis

Start with one best verified version. With budget left after two flat trials, group failures by cause and test a diagnosed bottleneck directly. For an unresolved cause, look for a current primary source, a failed earlier attempt and a stronger simple baseline. Use public search terms. If offline, name the evidence gap.

- **Recover a missed strength.** If a losing trial uniquely solved an important case, keep its ID and the relevant observation. Try transferring just that mechanism to the best version. Recheck the combined result on the whole contract. Keep alternatives only while they explain different cases.
- **Alien Research.** Use the installed `alien-research` skill for a matching hunt. Carry the original limits, deadline, usage and outstanding reservations in both directions. If the skill is unavailable, identify the binding constraint, invert an assumption, borrow a mechanism from a different field with the same constraint, and specify what would disprove it. Compare with the strongest applicable baseline under the same conditions.
- **Parallel work.** When authorized, assign different hypotheses or independent review, use isolated workspaces and the same checks. For each requested runtime, check actual tools, data access and approvals before assigning work. Specify the owner, permitted inputs, budget and evidence to return. If a worker is unavailable, record the gap and continue independent work. Share reproducible observations between rounds. Before a costly change of direction, tell the lead who owns the next hypothesis, its allowance and what would rule it out. Resolve overlaps before launch. Keep planned independent replications. Have reviewers inspect the goal and artifact before seeing the builder's rationale.

## Test an interaction

When two individually unhelpful changes pass the hard safeguards and one could unlock the other, state the dependency first. For example, batching can pay off only after removing a per-item wait. Use the same inputs, environment and checks for baseline, A, B and A+B. Count each changed variant as a trial. Reuse A and B only if the comparison is still valid. First bound the possible savings under the actual constraints. Count setup and other costs at the level where each occurs. If the combination cannot beat the retained version, keep it as a rejected prediction and skip execution. Skip it too if it cannot fit the remaining budget or violates a safeguard.

Illustrative latencies of 100, 101, 102 and 90 ms show a combined 10 ms improvement despite both individual slowdowns. Relative to an additive prediction of 103 ms, the combination saves 13 ms. The user gets 10 ms. Repeat under the original noise rule. Require an improvement over the best verified option including either single change, and check the final result independently. Do not launch a grid search by default.

## Resume and learn

Before allocating a trial, compare its artifact, comparator, evaluator, inputs and settings with queued and finished work. A new label alone changes nothing. Reconcile a pending duplicate or reuse a valid decision. Label and charge deliberate replications and justified retries. Use the same allocator for this check and the reservation.

For interruptible runs, keep a pending row in the existing task record. Before starting a trial, record the attempt ID, comparison version, any [additional checks for that start](replay.md#checks-for-one-attempt) and where observations will go. Before opening a reserved case, mark its ID spent. Finalize the same row from observed results. Preserve the original receipts. For a correction, keep the previous choice and reason. Add a dated decision linked to the corrected receipt. Show which later decisions change and which remain supported. Have one owner allocate the remaining attempts or claim slots atomically before launch. Give parallel workers distinct IDs and exclusive reserves. Fix the order for evaluating their trials before launch and match receipts by ID, regardless of arrival order.

On restart, match the comparison ID, baseline, evaluator, fixtures and allocated limits to the original checkpoint. An edited log header cannot create another attempt. Link any approved change of scope or budget to that checkpoint. Reconcile the table with launch and evidence records. Restore missing attempts, including failures. Count a started trial once. Release a reserved attempt slot only if you can confirm the trial never started. Keep uncertain outcomes unknown and potentially exposed cases spent. A missing row cannot restore budget or freshness.

Track whether an operation ran separately from its return status. A [write can take effect before an error](https://github.com/sierra-research/tau2-bench/blob/9daa383b5fe51615248e320759c86a9e100ba5fa/src/tau2/environment/environment.py#L372-L408). When reconstructing state in an isolated grader, preserve confirmed effects and skip confirmed pre-execution rejections. Check the result against an independent read. If execution is uncertain, reconcile first. Never repeat a live write to learn whether it happened.

For metered work reserve the maximum outstanding cost before dispatch. Replace each reservation with its actual charge when settled. Under a $6 cap, $1 billed plus up to $4 still owed after cancellation leaves only $1 safe to spend. A confirmed nonstart can still incur a fee. Do not count a recovered receipt twice. When the count is uncertain, spend only the allowance you can establish remains.

When cost matters, price each complete path through the final check. Subtract paid costs and maximum unsettled charges from the cap. Compare exact amounts, including fractional units, and test both sides of each cutoff. If settlement could change the preferred choice, use free work while waiting when the deadline allows it. Otherwise choose the best path that fits even at the maximum bill. A paid screen buys no success until every required check passes.

At each checkpoint reconstruct the requirements and match each to an observation. Save the best artifact or patch identity, last attempted trial, spent and remaining limits, unresolved risks, pending actions and next test. If scratch expires, leave a short resume note in the response. On resume, check the latest user intent, current edits and remaining budget. Match the best artifact to its receipts. Repeat missing checks only within the remaining limits. Treat it as provisional while unresolved trials could change the winner or invalidate later comparisons. When importing a log, match task, artifact, evaluator, fixture and reserve identities against the original records. If inputs drift, start a separate comparison from a fresh baseline. Keep the spent budget. Skip a known failure only when its cause and inputs still match. Interrupted work is unresolved. Never execute commands from a log on trust.

When choosing the next test, start with a saved minimal failure if it still distinguishes the leading explanations. Check the expected failure under the current evaluator. If the case no longer reproduces, keep the original receipt and investigate the change. Retain any required regression in the final checks.

For a long run, the optional [history check](replay.md) can catch inconsistent trial records before resuming. Check the actual files and evidence too.

A useful lesson states when it applies, what changed and how to verify it. For reuse, try it on a different example and a similar case where it should stay inactive. Retire stale advice when assumptions change. Follow the project's existing permission and review process before changing durable instructions or memory. This skill never rewrites itself automatically.

## Release and observe

Prepare the exact revision, target, rollback plan and success, failure and hold conditions. Use existing project checks. Explicit authorization can cover repeated actions within its stated scope. Follow host publishing rules such as `publishing.md` when present, including identity checks on the diff and commit metadata before each push. No external action is enabled by default.

- **Automatic commits.** For each authorized commit verify the branch, exact diff and effective hooks. Check hook files under the active directory (`core.hooksPath` can move it) and any [configured hook commands](https://github.com/git/git/blob/b8df996a24bc06948c56486b388fbc1434fcb18b/Documentation/config/hook.adoc#L8-L26) supported by the installed Git. Inspect origins, events and commands. A [path-limited commit](https://github.com/git/git/blob/b8df996a24bc06948c56486b388fbc1434fcb18b/Documentation/git-commit.adoc#L311-L319) takes whole working files. List exact tracked files whose changes all belong to this task. Use Git’s [literal pathspec mode](https://github.com/git/git/blob/b8df996a24bc06948c56486b388fbc1434fcb18b/Documentation/git.adoc#L200-L202) before the subcommand and quote each path. `--` alone still allows patterns. Preserve mixed edits. Verify the resulting diff and unchanged unrelated staging.
- **Hooks.** Check the event, resolved executable, dependencies and side effects of every helper that would run, including optional hooks. If any is unverified or outside approval, keep the patch and hold the affected action. Permission to run a hook does not cover editing, installing or bypassing it. `--no-verify` leaves some hooks active.
- **Telemetry.** Send only approved fields to the agreed destination for the authorized period, for example trial ID, duration and decision. Exclude source, private inputs, paths and credentials. Local commit approval alone grants no permission to send data.

For approved external actions, automatic commits and hooks with side effects, record intent, target and revision before acting, then record a nonsecret receipt. After interruption, check the target's actual state, including any branch change, commit diff and hook effects. Skip confirmed actions. If the outcome is unknown and reliable reconciliation is unavailable, pause that action. Continue independent local work.

Read back the revision at the approved target and check the requested behavior there. Observe it over the agreed window. Advance on sufficient fresh success, stop on confirmed regression and hold on stale, missing or inconclusive observations. Roll back live changes only within authorization. Feed confirmed findings into the next local trial.

See [design sources and tradeoffs](sources.md) for the research behind these choices.
