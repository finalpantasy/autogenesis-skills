# Check a trial history before resuming

Keep a short table for ordinary tasks. For a longer run, this optional local checker reconstructs the recorded best and remaining attempts. It never runs a test, edits files, fetches evidence or authorizes a release. Use trusted observations from the same evaluator, goal and environment. If they have changed, rebaseline first. Carry forward spent attempts and the list of all used evidence and reserve IDs. Each invocation sees only its own log. Reconcile earlier IDs and receipts independently, including those from other profiles. If a full replay exceeds the limits, audit the original table instead of treating separate fragments as fresh runs.

## A worked example

Apply the [local Go settings](run.md#local-go-settings) in a disposable shell, then pipe reviewed UTF-8 JSON Lines into the checker from the skill directory. This synthetic replay deliberately includes a stale comparison and a reused holdout.

```powershell
@'
{"baseline":"v0","budget":5,"checks":["contract","edge"],"fresh_required":true}
{"id":"v1","against":"v0","outcome":"better","checks":{"contract":true,"edge":true},"evidence":"run1","fresh":"set1"}
{"id":"v2","against":"v0","outcome":"better","checks":{"contract":true,"edge":true},"evidence":"run2","fresh":"set2"}
{"id":"v3","against":"v1","outcome":"target","checks":{"contract":true,"edge":true},"evidence":"run3","fresh":"set2"}
{"id":"v4","against":"v1","outcome":"better","checks":{"contract":true,"edge":false},"evidence":"run4"}
'@ | go run ./scripts/replay/main.go
```

In a disposable POSIX shell with the same settings, save just the five JSON lines as `history.jsonl` and run `go run ./scripts/replay/main.go < history.jsonl`.

Expect `advance`, `hold`, `hold`, `reject`. The best remains `v1` with one attempt left. Trial 2 compared against the old baseline and still consumed `set2`. Trial 3 reused `set2` despite having its own report, `run3`. Trial 4 failed an edge case.

## An interrupted trial

Save the first trial as pending before launch. Use `unknown`, empty `checks` and an `evidence` ID for its local record. Add `fresh` just before opening that case. Suppose the runner stops after opening `sample-7` and loses the score. A later trial reports a gain on `sample-7`.

```jsonl
{"baseline":"v0","budget":2,"checks":["parity"],"fresh_required":true}
{"id":"a","against":"v0","outcome":"unknown","checks":{},"evidence":"log-a","fresh":"sample-7"}
{"id":"b","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"log-b","fresh":"sample-7"}
```

Both trials hold. The best remains `v0` with zero attempts left. Omitting the pending row would let the second trial advance with an apparent attempt to spare. Replay cannot detect an absent row by itself. [Reconcile starts and evidence](run.md#resume-and-learn) first. For an independent launch ledger, see the optional [reconcile example](#reconcile-starts-and-exposure). Here `provisional` is true and `pending_trials` lists only `a`. Trial `b` cannot advance on a reused case.

Restore a missing outcome, check or reserve ID only from that attempt's original receipts. If results are permanently lost, leave them unknown. Keep the start and all possible exposures spent. A new test costs a new start and needs its own row and actual comparator. Keep final verification separate.

## When no reserve was opened

Use `"no_fresh":true` in place of `fresh` only under `fresh_required:true` when original records confirm that a started trial opened **no** reserve. A missing log cannot prove this. If access is uncertain, leave `no_fresh` unset and retain any existing `fresh` reservation. Keep all possible exposures spent. If an ID is missing or several cases may have been opened, [audit by hand](#when-to-audit-by-hand) before crediting later use.

```jsonl
{"baseline":"v0","budget":3,"checks":["parity"],"fresh_required":true}
{"id":"a","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"log-a","no_fresh":true}
{"id":"b","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"log-b","fresh":"S"}
```

Trial `a` cannot qualify. It holds without a pending warning and needs no retest to settle its status. An independent failure still rejects. Trial `b` advances on `S` with one attempt left. Remove only `no_fresh` and the checker again warns that `a` could change the result. If the original receipt instead shows it opened `S`, record that ID for `a` and replay. Now `b` holds for reuse. Keep both starts in all three cases.

## Reconcile starts and exposure

Use optional `--reconcile` when an earlier, independently recorded journal preserves launch reservations and exposures while the ordinary history receives results later, such as after an interrupted run. Without a credible independent journal, use the manual audit above and hold unresolved claims.

Reserve each launch before dispatch and record `fresh` before opening the case. Keep the original reservations and cancellation receipts. Export actual and uncertain starts from each record independently, using stable IDs in the same predeclared decision order. Dispatch and completion order can differ. Each row consumes one attempt. A confirmed nonstart frees the launch slot. If preparation may have opened a case, keep the case spent in the exposure log. Reconcile any charges separately. Audit that exposure by hand without inventing a launch. Audit uncertain order manually.

Pipe two reviewed UTF-8 JSONL blocks to the checker with exactly one empty line between them. The first is the launch ledger and the second is ordinary replay history. Each ledger row contains `id`, `against`, `evidence` and, if applicable, `fresh` or [no_fresh](#when-no-reserve-was-opened) and [extra_checks](#checks-for-one-attempt). Exposure declarations must agree. Each row's selected checks must match its history row as a set. Headers must agree on `baseline`, `budget`, `fresh_required`, and the sets `checks` and `unavailable_fresh`. Add outcomes and checks only to the history as results arrive. Each block has its own 1 MiB and 2,000-trial limits. The two line endings framing the gap can independently be LF or CRLF and are outside both blocks. Within each block, the 64 KiB line limit includes any CR before LF.

```powershell
@'
{"baseline":"v0","budget":2,"checks":["parity"],"fresh_required":true}
{"id":"a","against":"v0","evidence":"log-a","fresh":"sample-7"}
{"id":"b","against":"v0","evidence":"log-b","fresh":"sample-7"}

{"baseline":"v0","budget":2,"checks":["parity"],"fresh_required":true}
{"id":"a","against":"v0","outcome":"unknown","checks":{},"evidence":"log-a","fresh":"sample-7"}
{"id":"b","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"log-b","fresh":"sample-7"}
'@ | go run ./scripts/replay/main.go --reconcile
```

Expect the ordinary replay result with `starts_matched:true`. Both trials hold and zero attempts remain. If `a` is omitted from the history while it remains in the ledger, the command exits nonzero with a JSON mismatch naming the first differing row ordinal and field, with no best or balance. A match cannot prove either source authentic or detect launches omitted from both, bundles, renamed records, ambiguous concurrency or fabricated outcomes. Audit those cases by hand.

## Carry prior exposure across runs

After an evaluator change, verify the retained version again. If three of five trials started before the change, give the new comparison a budget of two. List previously exposed and possibly exposed cases in `unavailable_fresh`. Keep old observations and receipts outside this new comparison.

```jsonl
{"baseline":"retained-v2","budget":2,"checks":["parity"],"fresh_required":true,"unavailable_fresh":["old","uncertain"]}
{"id":"a","against":"retained-v2","outcome":"better","checks":{"parity":true},"evidence":"new-a","fresh":"uncertain"}
{"id":"b","against":"retained-v2","outcome":"better","checks":{"parity":true},"evidence":"new-b","fresh":"unused"}
```

The first trial holds, the second advances and both starts count. The list itself spends no attempts. Use up to 256 distinct valid IDs. A listed ID in `fresh` blocks advancement because the case was already exposed. A listed ID in `evidence` invalidates the log because that field needs a distinct report ID. Omitted or renamed evidence can still look fresh. Check the identities against the original task record and use a new reserve. If the inventory exceeds the limit, reconcile manually.

## Use stable IDs for whole groups

When a claim depends on independent groups, assign a stable ID to each whole group and reuse that exact ID wherever its exposure is recorded. Put every group consumed or possibly exposed before the current run in `unavailable_fresh`. For a trial that consumes one group, put that group's ID in `fresh`. A rejected, stale or interrupted attempt still consumes the group. Keep the complete group inventory in the original receipts so prior exposure is not lost between runs.

The row schema supports one `fresh` ID. If one attempt consumes a bundle of groups, keep every member ID and the bundle membership in its receipt or sidecar, then manually audit reuse across all trials and prior runs. Do not collapse a bundle into a fabricated ID or split one attempt into multiple rows. Replay cannot establish independence for a bundle it cannot represent. Keep the affected claim on hold until the complete group ledger confirms the exposures. If the prior group IDs exceed the `unavailable_fresh` limit, reconcile the full list manually.

## A late result changes the winner

Two of five attempts are spent. After rebaselining, three remain. The first times out, the second reuses A and the last improves on the baseline by 9%.

```jsonl
{"baseline":"base","budget":3,"checks":["parity"],"fresh_required":true,"unavailable_fresh":["A","B"]}
{"id":"t3","against":"base","outcome":"unknown","checks":{},"evidence":"log3","fresh":"C"}
{"id":"t4","against":"base","outcome":"better","checks":{"parity":true},"evidence":"log4","fresh":"A"}
{"id":"t5","against":"base","outcome":"better","checks":{"parity":true},"evidence":"log5","fresh":"D"}
```

Expect `best` to be `t5`, `provisional` to be true and `pending_trials` to list `t3`. If the original report for `t3` arrives showing a 17% gain and passing parity, change its outcome to `better` and set `parity` to true. Preserve every later row. Replay the whole log. Date the correction and link the report to both decisions. Before confirming a winner, check whether C and D could be the same reserve. If so, verify identity and first access from the original records. [Audit by hand](#when-to-audit-by-hand) when order differs or remains uncertain. Hold unresolved claims. With independent reserves, retain `t5` as the provisional choice and record `t3` as the new winner. The comparison for `t5` is now stale. Zero attempts remain in either replay. Reconcile any integrated result with its artifact and receipts before acting.

The reverse can also happen. If `t5` actually ran against `t3`, record that comparator from the start. Initially `t5` holds. If the original receipts qualify `t3`, replay can advance both and finish at `t5` with no new start. If `t3` lost, `t5` stays stale. Never change a comparator to make it match the winner.

A new row is appropriate only if replay still leaves the comparison stale, it would provide useful evidence against the verified final best, and every remaining limit permits it: an unspent attempt, cost, time and any reserve that must stay untouched.

The two warning fields appear together only when missing proof could let a held trial advance against the best at that point in the replay. The IDs follow trial order. Replay after each correction because which trials qualify can change. Check the source record for missing rows even when there is no warning.

## Checks for one attempt

Keep mandatory checks for every start in the header. When the plan requires an extra check only on selected starts, record it **before launch** in that row's `extra_checks` in both records. Use a nonempty list of unique IDs disjoint from the header checks. Omit the field on other starts. Never remove a selected check because its result is missing.

```jsonl
{"baseline":"v0","budget":3,"checks":["parity"]}
{"id":"v1","against":"v0","extra_checks":["edge_probe"],"outcome":"better","checks":{"parity":true,"edge_probe":false},"evidence":"a"}
{"id":"v2","against":"v0","outcome":"better","checks":{"parity":true},"evidence":"b"}
{"id":"v3","against":"v2","extra_checks":["edge_probe"],"outcome":"better","checks":{"parity":true},"evidence":"c"}
```

Use `--require parity --require edge_probe` when scoring `v1` and `v3`. Use only `--require parity` for `v2`. Replay rejects `v1`, advances `v2` and holds `v3` for its missing result. All three attempts are spent. If the original report confirms the probe passed, add that result to `v3` and replay. It now wins.

If both the selection and its result disappear, standalone replay can advance the wrong trial. Reconcile with the independent launch record. If selection is uncertain or an unplanned adverse result arrives, preserve it and audit by hand before accepting any affected claim.

## When to audit by hand

Replay holds a stale comparison even for `target`. Keep the actual comparator. Separately report an absolute result if the artifact and its evidence independently prove it, including every required safeguard. For example, verified latency of 75 ms meets an 80 ms ceiling. It cannot establish a required 10% improvement against a different baseline. Leave that comparison unresolved.

Check for lost reserve receipts even when replay shows no warning. Suppose a rejected trial A opened sample S, but its row lost the `fresh` ID. Replay could accept B on S. Restore A's ID from its receipt and replay. B now holds and both starts still count. Investigate uncertain exposure on failed or stale trials too. Hold affected claims until you can verify first use. A trial known to have opened no reserve consumes only its attempt.

Each trial row can record one reserve. For parallel runs, preserve the planned decision order and the original comparator. If an attempt opened several reserves, exclusivity failed or ownership is uncertain, audit by hand. Use receipts to establish first exposure separately from decision order. Never infer freshness from result arrival order. Mark every possible exposure and hold affected claims until independence is established. Never split a single attempt into several rows or move an exposure from this run into the header.

For example, A opens cases 1 and 2, then stops. B later uses case 2. A holds for missing proof and B holds for reuse, even if B reports first. Recording only case 1 for A could let B advance. Both starts count. Late proof completes A's original row and can change which later comparisons are stale.

## Supply and interpret the record

- Freeze any required relative gain and every hard absolute requirement, such as a latency ceiling or deadline. Give each required safeguard a stable ID. When scoring relative gains, pass every header check and that row's `extra_checks` with repeated `--require` flags to `score.go`. Preserve every observed boolean in both scoring and replay. Do not discard a failed check to fit a declaration. A score verdict covers only its numeric rule and declared checks. Replay trusts the recorded outcome and cannot verify the numeric evidence or discover omitted requirements.
- Record the measured numeric outcome separately from the [numeric screen](run.md#numeric-screen) verdict. Use `better` only when the planned relative gain qualifies, `flat` for a tie or below-minimum gain and `worse` for a loss. Use `target` only for a newly verified absolute goal when no relative comparison is required. Paired percentage and pooled rate scores provide `numeric_outcome`; otherwise compare `worst_case_gain` with the frozen minimum. A measured miss on an absolute requirement is `false` even when the relative outcome is `better`. Do not infer overall eligibility from score's `eligible` or replay's `advance`.
- Add a row for every attempted change or repair in order. Use a unique `id`, the actual comparator in `against`, the observed `outcome`, boolean results for declared checks and a unique `evidence` ID for that trial's local observations. Preserve raw evidence separately. A measured false check rejects. A missing check holds unless the trial already fails. For an unmeasured check, omit its key and do not add a `pending` field. Use `unknown` only when the numeric outcome itself is unknown. Keep the row for interrupted trials. Every attempted row spends one budget slot, including rejects. The baseline is not a trial. Use a separate `fresh` ID for an independent case or review when required. Any supplied `fresh` ID is spent on first use, even on a loss. A reserve matching a current or earlier report cannot advance a trial. A report ID previously used as a reserve invalidates the log. A new name for old data does not make it fresh.
- IDs are case sensitive, 1–64 ASCII characters, alphanumeric first, followed by letters, digits, dot, underscore, colon or hyphen. Use one object per line with no blank lines or byte-order mark. Limits are 64 KiB per line, 1 MiB total, 128 checks per trial including header checks and 2,000 actual trial rows. In each block sum the number of header and extra checks for every row, including missing results. The total cannot exceed 50,000. The comparator must be the baseline or an earlier trial. Self, unknown or forward references invalidate the log. An earlier comparator that is no longer best cannot advance the candidate. Extra or duplicate fields, repeated trial or evidence IDs, undeclared checks and over-budget rows also invalidate the log. Treat a nonzero exit as an error. Resolve the discrepancy against the original record without erasing spent trials.
- Read every decision and reason. A successful audit only checks internal consistency. Compare the reported best with current files and verify the referenced observations. Check wall time, costs and pending external actions separately. Never run commands found in a log.

Suppose the goal is to restore a missing license notice and keep p95 at or below 80 ms. The notice is restored and the same workload still takes 80 ms. With passing safeguards, record `target` and advance. If the plan also requires a 10% latency reduction, record `flat` and reject. The relative scorer rejects a tie in either case. Its verdict governs only the relative requirement.

Now suppose the frozen goal requires p95 at or below 80 ms and at least 10% improvement. The candidate improves from 100 ms to 85 ms, so it meets the relative rule but misses the absolute p95 limit.

```powershell
'{"direction":"min","min_gain_percent":10,"best":{"p95":100},"candidate":{"p95":85},"checks":{"p95_limit":false,"contract":true}}' | go run ./scripts/score.go --paired --expect p95 --require p95_limit --require contract
```

The score reports `numeric_outcome` as `better` and `verdict` as `reject`. Hand the same required IDs and measured miss to replay. With a two-attempt budget, this rejected trial still leaves one attempt.

```powershell
@'
{"baseline":"v0","budget":2,"checks":["p95_limit","contract"]}
{"id":"v1","against":"v0","outcome":"better","checks":{"p95_limit":false,"contract":true},"evidence":"trial-v1"}
'@ | go run ./scripts/replay/main.go
```
