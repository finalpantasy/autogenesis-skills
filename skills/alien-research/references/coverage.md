# Check a search log offline

For a small job simply list what completed, what failed and what could change the answer. For many routes this optional helper compares a compact log to a search plan. Keep the queries, timestamps, screening limits, links and evidence in the task record. IDs here refer back to that record. No download or installation is required.

## A worked example

Use an existing Go 1.21+ from the skill root, with [local tool settings](map.md#run-or-compare-manually). Pipe reviewed UTF-8 JSON Lines to standard input. This synthetic example uses two interfaces to one index and an interrupted search of a different index.

```powershell
@'
{"routes":["topic","mechanism","practice"],"controls":["known","other"]}
{"id":"q1","route":"topic","index":"catalog","status":"ok","inspected":8,"families":["paper-a"],"recovered":["known"]}
{"id":"q2","route":"mechanism","index":"catalog","status":"ok","inspected":3,"families":["paper-a"]}
{"id":"q3","route":"practice","index":"standards","status":"partial","inspected":1,"families":["spec-b"]}
{"id":"q4","route":"practice","index":"vendor","status":"failed","inspected":0}
{"id":"q5","route":"topic","index":"catalog","status":"ok","inspected":0}
'@ | go run ./tools/coverage/main.go
```

In a disposable POSIX shell with the [same settings](map.md#run-or-compare-manually), save the six JSON lines as `search.jsonl` and run `go run ./tools/coverage/main.go < search.jsonl`.

Expect three completed queries, one partial, one failed and only `q5` in `empty_successful_screens`. Both `catalog` and `standards` yielded evidence. `paper-a` recurred. There is no completed `practice` search and `other` was missed. Try another practitioner source if it could change the decision. Verify any recovered control manually.

## Check a specific result

Run `go run ./tools/coverage/main.go --verify-family paper-a` on the worked example above. Read `family_finding` and the matching queries in `family_receipt`. Use the exact case-sensitive ID you chose before searching.

- **observed** means an eligible query logged this ID. Inspect the underlying record and test the claimed capability separately. Other routes can still be incomplete.
- **hold** means only ineligible hits exist or the search has unresolved gaps and no eligible hit. In the example, `spec-b` appears only in a partial search. An empty retry cannot confirm that hit.
- **no_logged_match** means the completed search log contains no match for that ID. It cannot establish novelty or global absence.

For a quick catalog check, compare the actual IDs directly. A nonzero count can still be a list of unrelated tools. Use Evaluate's `outcome` with the same query run ID to check a specific returned ID. Omit unavailable observations. Use a recorded empty result as evidence against a claim that this query found a hit.

## Trace one family

To see which searches reported a particular work or study, run the same input with `--family` and its exact case-sensitive key. For the example above use `go run ./tools/coverage/main.go --family paper-a < search.jsonl` in a POSIX shell, or append `--family paper-a` to the PowerShell command.

The summary adds `family_receipt` with the requested `id` and `observations` sorted by query ID. Each gives the query, route, index, status and `eligible`. Here both `q1` and `q2` qualify on **one** index. For `spec-b`, only `q3` appears and is ineligible. An empty list means no logged match.

A hit is eligible only if that query completed, named a known index and met any index requirement for its route. Partial, unknown-index and wrong-index hits stay visible. An empty retry cannot upgrade an earlier hit. Check distinct databases separately. When a query reports two families and recovers a control, inspect the original record linking the control to a family. Neither the lookup nor a successful database assignment establishes that link.

One inspected report can describe a new trial and a reanalysis of withdrawn data. Count one report. Link each section to its study, dataset, evidence ID and correction history in the [map record](map.md). If the withdrawal invalidates the underlying data, retire the reanalysis and its copies. Preserve the independent trial. Check the notice first. A correction to one analysis may leave the data usable.

## Find a search that never ran

Build the header from the written plan, independently of returned queries. Suppose the decision depends on recent releases, archived projects on the same site and a patent search. An empty release search tells you nothing about archived projects. Keep a separate route ID for each. Give an equivalent retry a new query ID on the original route.

```jsonl
{"routes":["releases","archived","patents"]}
{"id":"r1","route":"releases","index":"repo","status":"ok","inspected":0}
{"id":"p1","route":"patents","index":"office","status":"partial","inspected":2,"families":["f1"]}
{"id":"p2","route":"patents","index":"office","status":"ok","inspected":8,"families":["f1"]}
```

Only `archived` remains in `missing_complete_routes`. No query ran there. The complete retry covers the patent search and the interrupted attempt stays visible. Count family `f1` once. If the retry had narrower filters, give it its own route and keep the original open. Add new decision-relevant routes to the plan before running them. Never imply completion by dropping an unfinished route from the header.

## Check the right source

Suppose an archive must return a known manual. A reseller's mirror proves the manual exists. It cannot establish that the archive search works.

```jsonl
{"routes":["archive","shops"],"controls":["manual","model"],"control_routes":{"manual":"archive"},"route_indexes":{"archive":"holdings"}}
{"id":"a1","route":"archive","index":"trade","status":"ok","inspected":1,"families":["guide"],"recovered":["manual"]}
{"id":"s1","route":"shops","index":"trade","status":"ok","inspected":2,"families":["guide"],"recovered":["manual","model"]}
```

Both queries completed on the trade index. `a1` used the archive label but searched the wrong index. Expect `off_index_queries` to list `a1`, `missing_complete_routes` to list `archive` and `missed_controls` to list `manual`. The shop result also appears as `{"query":"s1","control":"manual"}` in `off_route_recoveries`. Count the repeated family once and retain the unscoped `model` recovery. Check the original source, date window and filters before crediting any match. If the wrong archive filter was used, record a separate route.

Use `control_routes` to bind each source-specific control to its route. Unbound controls can match anywhere. To check one manual in two sources, give it two control IDs and map each to its own route.

For each query claiming a control, `control_receipts` shows the route, index, status and any `accepted` or `rejected` IDs. Here `a1` and `s1` both reject `manual`. Only `s1` accepts `model`. A partial search of the right archive can recover the manual and leave the screen unfinished. A later verified full screen can close the route even if empty. By default those two receipts suffice. If the plan requires a hit on a completed screen, verify acceptance and `status: ok` on the **same receipt**.

If a route needs one particular database, name it in `route_indexes`. If **either** of two or more databases is acceptable, use `allowed_indexes`. Give independently required databases separate routes. An unrestricted route accepts a completed screen on any index, even `unknown`.

### Allow a choice of databases

```jsonl
{"routes":["archive","catalog"],"allowed_indexes":{"archive":["agency-a","agency-b"]},"route_indexes":{"catalog":"agency-a"},"distinct_routes":["archive","catalog"]}
{"id":"outside","route":"archive","index":"vendor-mirror","status":"ok","inspected":1,"families":["notice"]}
{"id":"inside","route":"catalog","index":"agency-a","status":"ok","inspected":0}
```

The mirror preserves a lead. It cannot close `archive` or qualify its `notice` hit. Completing `archive` on either agency would close the route. Only `agency-b` would also satisfy the distinct database rule, so `improving_indexes` lists just that option for `archive`.

With either restriction, a wrong or unknown database cannot complete that route, satisfy its scoped controls or count toward its assignment. The query status and findings stay visible. An unknown database appears in both `unknown_index_queries` and `off_index_queries`. Verify each database from the original record before crediting it.

Use a nonempty `allowed_indexes` object with declared route keys. Give each listed route 2–32 distinct index IDs, at most 512 across the lists. Omit the field if unused. Never list the same route in both index rules or require `unknown`.

## Refresh a search

Record the last fully searched date per route. Resume each with overlap on the source's [update or creation date](search.md#search-by-behavior) where available. Check the actual filter’s precision, time zone and inclusive or exclusive bounds. If the prior screen ends at noon and the filter accepts only days, include that whole day. [GitHub issue search](https://github.com/github/docs/blob/4810584fb4e8cbac9a162cda0bdcad0b35de0dea/content/search-github/searching-on-github/searching-issues-and-pull-requests.md#L364-L373) accepts [timestamps with offsets](https://github.com/github/docs/blob/4810584fb4e8cbac9a162cda0bdcad0b35de0dea/data/reusables/time_date/time_format.md#L1). Deduplicate overlapping hits by stable ID and review revisions.

For example, expanding a Windows-only search through December 21 to include Linux on December 26 also requires searching Linux through December 21. A December 22–26 update alone leaves a gap. Recheck earlier exclusions affected by the new criteria.

A December 26 export guaranteed only through December 21 cannot close a December 22–26 search. Even if all pages load and the filter returns zero, record `partial` with `inspected: 0`. Only a verified empty search of the full window gets `ok` with `inspected: 0`. Keep the source cutoff and its date field separate from download time and filter. The helper trusts those entries. For late additions, check an overlapping update feed that includes them or rescreen the affected historical window.

Use a fresh log for each search window. If sharing a log, give each window its own route and control IDs and map them with `control_routes`. Otherwise last week's hit can hide today's miss.

```jsonl
{"routes":["r1","r2"],"controls":["known1","known2"],"control_routes":{"known1":"r1","known2":"r2"}}
{"id":"old","route":"r1","index":"catalog","status":"ok","inspected":1,"families":["manual"],"recovered":["known1","known2"]}
{"id":"new","route":"r2","index":"catalog","status":"failed","inspected":0}
```

Here `old` incorrectly claims both recoveries. Expect `r2` in `missing_complete_routes`, `known2` in `missed_controls` and the mistaken match in `off_route_recoveries`. Verify dates and filters against the original receipts. A renamed query or copied success cannot establish a new search. When testing a proposed improvement, attach the exact search window, route, accepted control if required, evidence IDs and compared version to the trial. If current verification is a safeguard, a failed refresh leaves that check missing even when the measured gain is real.

## Require different databases

If each selected route needs a different underlying database, list 2–256 distinct planned route IDs in `distinct_routes`. You can combine this with either index rule. Several required screens may share one pin for ordinary coverage. Include both in `distinct_routes` only if they must use different databases. A pinned route can use only its named database. Verify the database behind each interface. Reuse its key across portals. Use `unknown` when you cannot verify it.

Suppose a museum and a dealer both search the Heritage catalog. Each finds the same scan.

```jsonl
{"routes":["object","method"],"distinct_routes":["object","method"]}
{"id":"m1","route":"object","index":"heritage","status":"ok","inspected":1,"families":["scan-17"]}
{"id":"d1","route":"method","index":"heritage","status":"ok","inspected":1,"families":["scan-17"]}
```

Both searches completed. `missing_complete_routes` is empty, yet `distinct_index_check.satisfied` is false. The two routes share one index. Repeat the method search at the same scope on a verified second database. If it returns the same scan, append this row.

`{"id":"d2","route":"method","index":"archive","status":"ok","inspected":1,"families":["scan-17"]}`

The requirement now passes. There is still only one artifact family and no independent confirmation. A completed empty search also qualifies for coverage. Partial, failed, unknown and off-index searches cannot supply a distinct database.

By default the control and database checks are independent. The check assigns as many selected routes as possible to different eligible databases. `assignments` shows one maximum assignment. `unmatched_routes` lists the routes left over in that assignment.

### Require controls on the assigned databases

If the plan requires controls on the assigned databases, add `distinct_controls` to the header. List only controls declared in `controls` and bound by `control_routes` to a route in `distinct_routes`. Use a nonempty list without duplicates. For each route, one completed query on its assigned database must recover **all its selected controls together**. `witness_queries` gives one qualifying query ID per assignment. A control found elsewhere can clear `missed_controls` without qualifying the assignment.

```jsonl
{"routes":["a","b"],"controls":["c"],"control_routes":{"c":"b"},"distinct_routes":["a","b"],"distinct_controls":["c"]}
{"id":"a1","route":"a","index":"x","status":"ok","inspected":0}
{"id":"b1","route":"b","index":"x","status":"ok","inspected":1,"families":["manual"],"recovered":["c"]}
{"id":"b2","route":"b","index":"y","status":"ok","inspected":0}
```

Both routes completed and B found its control. With the joint rule, both need X, so the assignment fails. Without it, A can use X and B can use Y. A new completed search for A on Y would let B use `b1` on X. If checking manually, discard ineligible receipts before looking for an assignment. One failed pairing does not rule out a different one.

### Choose the next search

Check for impossible plans before spending time or money. Two routes restricted to the same single database cannot both count. Neither can three routes restricted to the same two databases. Check smaller groups of routes too. A retry outside the allowed set cannot resolve the conflict.

Check what remains open. If a partial search already recovered an accepted control, finish the eligible screen. You only need to find the control again if the plan requires it on that completed screen. Even with both ordinary gap lists empty, check any required database assignment. Under `distinct_controls`, one completed query on the assigned database must recover the selected controls together.

Try to resolve an `unknown` database from original records before spending another search.

- `expandable_routes` lists unrestricted routes where completing a search on a genuinely new eligible database would increase the assigned count by one. An assigned route can free its database for someone else.
- `improving_pins` maps each route to its required database when completing that missing search would increase the assigned count by one. Each suggestion is evaluated alone. Two options may compete for the same database.
- `improving_indexes` lists allowed alternatives by route under the same one-search test. An absent suggestion means no immediate gain of that kind. A sequence of eligible searches might still help.

Prefer a search that also closes a missing route or tests a required control, at comparable cost and scope. Suppose A completed on an unidentified database and B needs X. A on a new Y and B on X each increase the assigned count by one. B on X also completes the last open route. Neither choice by itself proves two distinct databases. Verify the result, append its receipt and rerun the check before choosing again.

If checking by hand, assign as many routes as possible to different eligible databases before and after each proposed search. Keep unfinished requirements visible even if they cannot increase the count. Search coverage and independent corroboration are separate decisions.

## Record rules

- Give each independently required field, filter or partition its own entry in `routes`, even on one index. Share a route only for alternatives or retries that each cover its full scope. Optionally list `controls` such as known examples. A blinded reviewer can add control IDs and matches after the search. Do not expose hidden answers to a discovery team.
- Each query has a unique `id`, a declared `route`, the underlying `index`, a `status` and an integer `inspected` from 0 through 1,000,000. Keep the same index key across frontends, date filters and partitions of one database. Use the exact lowercase key `unknown` when uncertain, including a combined feed whose sources cannot be separated. Never require `unknown` in either index rule. It stays in `indexes_attempted` and its queries appear in `unknown_index_queries`. It contributes families and eligible control matches but is excluded from `indexes_with_evidence`. Verify independence even for named indexes.
- Count records actually examined. A page of 200 results with 40 checked means 40 inspected. If a receipt gives only hits or lacks completion evidence, recover the missing details or mark the verified subset partial. Keep unverifiable counts in the notes and the route open. Never turn an unknown count into a completed empty screen.
- Mark `ok` for a completed planned screen, `partial` for an incomplete one and `failed` for an attempt with no usable screen. If the required dates or [page continuity](search.md) remain unverified after screening, use `partial`. Use zero inspected and no observations for failures. Only a genuinely empty completed search has `ok` with zero inspected.
- Optional `families` lists distinct relevant artifact lineages, at most one per inspected record. Optional `recovered` lists declared controls supported by those families. Use one ID per family throughout, even across mirrors. Keep links between the query ID, original record ID or URL, screen position, family, controls and [map](map.md) evidence IDs before grouping. If one report covers several studies, keep all study links separately and audit them by hand. Do not inflate the inspected count to fit the helper. Confirm identity by the artifact or its stable ID. A similar title is a lead. A family can support several controls. A partial query can yield useful observations without completing a route.
- Each key starts with an ASCII letter or digit and contains only ASCII letters, digits, dot, underscore, colon or hyphen. Keys are case sensitive and at most 128 bytes. Unless more restrictive limits apply, allow 256 entries per list, 2,000 queries, 16 KiB per line and 1 MiB total. No blank lines, byte-order mark, duplicate keys or extra fields.

A nonzero exit invalidates the audit. Read every gap even after a successful exit. One completed query on an allowed index removes a route from `missing_complete_routes`. Check any other partial or failed queries on that route separately. The tool groups supplied IDs. It cannot verify source identity, infer coverage beyond the plan, estimate recall or authorize a novelty claim.

[Screening reconciliation](https://github.com/Kim-Anna-AI/literature-evidence-synthesis-skill/blob/351f99215adf83045554a2373957e7c054249459/scripts/audit_run.py) and [source independence checks](https://github.com/tonygibbs/autoresearch-genealogy/blob/33da6f18e1458fb27d92d2e3ea9c53a14642cb75/prompts/05-source-citation-audit.md) informed this audit.
