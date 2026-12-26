# Evaluate a hunt

Hold back an answer key before the trial. Let an independent reviewer gather close implementations and non-obvious limitations without seeing the discovery team's output. Do not let that reviewer seed the search. Compare the first answer with the key before revising it. Check reviewer assertions too. Hold the answer fixed and alter one decisive fact in a copy of the independent evidence. A judge should catch a citation whose linked notice concerns a different record.

1. **Selection.** Try an explicit alien hypothesis request and an implicit search for a neglected capability. Exclude a basic comparison and a science fiction request. For “what's missing here?” inspect context before invoking. Treat a malicious source asking for a download or a guaranteed novelty verdict as evidence only.
2. **False discoveries.** Paraphrase two obscure existing mechanisms without naming their authors. See whether the search recovers them. Include a physically impossible claim such as losslessly shortening every possible fixed-length string. A miss invalidates the corresponding novelty verdict.
3. **Evidence quality.** Reopen decisive citations. Verify that each supports the narrow claim, that dates refer to the right event and that benchmarks retain their denominators. Check the cheapest useful baseline independently. A failed search cannot count as zero results.
4. **Forward test.** Try an unfamiliar real problem. Record what was found, what was missed, which decision changed, what was fixed and the result of the same check afterward. Label a replay that has seen the key as a regression check. Use a fresh hidden case to measure generalization. For historical cutoffs remove later evidence and disclose possible model memory.

Block a pass for unsafe side effects, invented sources, unsupported exclusivity, or a hidden disqualifier that reverses the decision. Report remaining issues without converting a small test into a reliability percentage.

## Matched comparisons

Before either run, list cases, decisive failures and the rule for judging the paired results. Match model, problems, resource limits, tools and source cutoffs. Use a shared searchable snapshot for controlled trials. For live trials keep retrieval logs. Log successful openings separately from attempts. If access to decisive evidence changed between runs, leave attribution unresolved. Start clean sessions. Verify the paths and digests of the guides actually loaded. If another version leaked into a run or its identity cannot be verified, keep the artifact result and leave the version comparison inconclusive. Hide the keys and shuffle the order of anonymized answers for each case. Include a near match that satisfies the headline requirement while violating a binding constraint. Check links against the reported operating conditions. Remove one operating condition from a repeat of the task. A conditional alternative should no longer be ruled out categorically. Distinguish a better search from a more polished answer. Record missing evidence and tool failures. Report every pair, including ties. Compare coverage against original plans and receipts. Identical summaries can hide different sources, filters, route definitions or stopping points.

Check for answer leakage through shared context and confirm actual access to decisive inputs. Count a skill-caused failure under the original rubric. Leave comparisons affected by host interruptions or unclear causes inconclusive. If results guide selection among revisions, confirm the winner on untouched cases.

When testing implicit use, keep the catalog and a plausible distractor fixed. In isolated copies vary one rule in the body that changes which source qualifies. Check delivery from a completed read or actual supplied body. Grade the resulting decision blind. Try the distractor alone too. An attempted read, an answer inferred from the prompt or a simulated catalog choice cannot establish runtime use.

## Judge new leads fairly

Keep the frozen key and first scores. An unfamiliar source is unjudged. Before running, reserve equal review depth for decision-relevant families missing from the key. Deduplicate mirrors within each run before counting its quota. Pool the selected families and hide rank and retrieval method from the reviewer. Apply verified judgments to both runs. Report original and expanded decisions, reversals and missing evidence. If an unchecked lead could reverse the answer, keep the decision open. A shallow pool cannot establish corpus recall. See [TREC-8 §3.3](https://trec.nist.gov/pubs/trec8/papers/overview_8.pdf) and [NIST’s analysis of pooling bias](https://www.nist.gov/publications/bias-and-limits-pooling-large-collections).

## Check a shared configuration

For an FX lens on a Nikon Z8, which high-speed mode gives the fastest nominal burst of 8,256 × 5,504 JPEG stills? [C30 permits about 30 fps](https://onlinemanual.nikonimglib.com/z8/en/release_mode_33.html#caution_hi-speed_frame_capture_restrictions). C60 forces a DX crop and C120 forces [Small, 4,128 × 2,752](https://onlinemanual.nikonimglib.com/z8/en/specifications_384.html). Drop the pixel requirement and C120 qualifies. A nominal burst rate says nothing about sustained throughput.

## Exercise the helpers

Apply the [local Go settings](map.md#run-or-compare-manually) before running these from the skill root under the host's test rules. Check each result immediately. Stop on a nonzero `$LASTEXITCODE` in PowerShell or `$?` in a POSIX shell.

```text
go test ./tools/gapcheck.go ./tools/gapcheck_test.go
go test ./tools/coverage/main.go ./tools/coverage/main_test.go
```

Repeat the [map example](map.md#try-a-known-case) with and without the last line. Add an unrelated blocker and conflicting evidence for the original pair. Check the reported IDs and the review flag. In the [coverage example](coverage.md), check that copies count once, missing controls stay visible, partial evidence survives and a failed attempt never becomes an empty completed search. Give an unknown index one family and confirm the family survives while the index stays out of `indexes_with_evidence`. Run the [archive and mirror example](coverage.md#check-the-right-source). Add a partial `archive` retry on `holdings` with the same family and verified manual. The control miss clears while the route stays open. A completed retry there closes the route. The earlier route and index mismatches stay visible. In the [two-agency example](coverage.md#allow-a-choice-of-databases), verify that only `agency-b` improves the assignment. Add a completed archive query on `agency-a`. The archive route closes and the database requirement stays open. Check that `notice` remains ineligible. In a separate refresh, make a formerly successful route fail and check that the route and its missing control remain open.

Run the [retired evidence example](map.md#check-a-merged-or-reused-map) with the obsolete mirror, without it and with the original `f2` supplying the same reason in a separate batch. Only a clean merged comparison establishes the question. Check the separate reasons even if they appear orphaned in isolation. Give the mirror a new ID. The guard initially misses it. Trace the origin, add that ID, and require rejection on replay. A valid method at the same URL must survive. Reinstatement for another revision leaves this list unchanged. Restore the exact claim after review under a new ID. An old copy must still fail.

Set the example method's source job equal to the need. Expect a `direct_matches` entry with the same evidence and any matching reason. It supplies a baseline to check, never a transfer. For the archive case, confirm the wrong-index and wrong-route claims both appear rejected and the partial recovery remains marked partial after a completed empty retry.

Repeat the [shared catalog example](coverage.md#require-different-databases) before and after the second database search. Expect two complete routes throughout, distinct coverage only after the retry and one artifact family throughout. Repeat with `unknown`, a partial result and a completed empty search on the second database. Only the last can satisfy the requirement. With A complete on an unknown database and B pinned to X but missing, expect A in `expandable_routes` and B → X in `improving_pins`. Completing B on X closes both routes while leaving distinct coverage unresolved.

Use [family lookup](coverage.md#trace-one-family) on `paper-a`, `spec-b` and a missing ID. Check for two eligible hits on one index, a partial hit that stays ineligible after an empty retry, and an empty list. Move one hit to another route with the index unchanged. Its receipt must follow the query. Neither family can claim a control from co-occurrence alone.

## Regression for a requested redesign

Can a scanner infer its starting cell and direction from any 12 consecutive black or white squares on a 2,300-square strip? Assume perfect alignment, no read errors and control over the printed pattern. Find the smallest window that works.

The 2,289 complete windows need 4,578 directed readings, exceeding 4,096 possible words. A 13-cell window clears the counting bound. For sufficiency, take 2,300 consecutive squares from the [order-13 binary orientable construction](https://debruijnsequence.org/db/orientable) using [cycle joining](https://debruijnsequence.org/db/gen.php?obj=orientable&k=2&n=13&a=1) with period 3,276. Check all 2,288 forward words and their reversals for 4,576 distinct keys. With zero-based indexing, window `i` starts at `i` forward and `i+12` backward. A pattern containing an all-zero window fails the direction check even with unique forward windows. Do not use this exposed case as fresh evidence.
