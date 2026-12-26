# Local evaluation commands

Use Go 1.25+ from the installed skill's `scripts/eval` directory. Run `go run . help` for the command list. Each command accepts one UTF-8 JSON object on standard input, up to 16 MiB. Omit absent fields. Nulls, duplicate keys and unexpected fields fail. IDs start with a lowercase letter followed by lowercase letters, numbers, underscores or hyphens, up to 64 characters. Avoid reserved device names. Check the process exit code first, then read the verdict. A successful process can report reject or hold.

## Check the evidence before scoring

Run these commands from `skills/evaluate/scripts/eval`. The four diagnostics read stdin without saving a ledger. Keep logs local. Remove secrets before piping data in and review test names and paths before sharing output.

### Did the same run produce the result?

```sh
echo '{"run":"trip-b","expected":{"paid":"yes","jobs":"1"},"observed":{"paid":{"run":"trip-b","value":"yes"},"jobs":{"run":"trip-a","value":"1"}}}' | go run . outcome
```

This returns **hold**. The receipt belongs to trip B, but the saved job count belongs to trip A. Change the job observation to trip B and the result becomes **verified**. A count of `"0"` from trip B returns **reject**. Supply exact strings for each planned check. Omit missing observations. A known mismatch takes precedence over missing evidence. For tool discovery, compare the returned tool ID against the one requested. The caller supplies all run IDs and values.

### Are you comparing distinct builds?

Record SHA-256 digests when you archive the two executables. Use `sha256sum` or PowerShell's `Get-FileHash`. Recompute both immediately before running and again afterward. For example, with the two original digests in PowerShell variables, run the following before and after each comparison.

```powershell
$pair = @{
  baseline = $pinnedBaseline
  candidate = $pinnedCandidate
  observed_baseline = (Get-FileHash -Algorithm SHA256 -LiteralPath $baselinePath -ErrorAction Stop).Hash
  observed_candidate = (Get-FileHash -Algorithm SHA256 -LiteralPath $candidatePath -ErrorAction Stop).Hash
}
$pair | ConvertTo-Json | go run . artifacts
```

Stop on **hold** (missing digest), **reject** (identical or changed builds) or a command error. **Verified** means the supplied digests match and the builds differ. The tool cannot tell which file actually ran. Keep the launch record and use immutable copies. For a settings comparison on one binary, use ordinary `seal` with identities covering the configuration too.

With an authorized private ledger, use `seal-artifacts` in place of `seal` before revealing cases. Supply `id`, `benchmark`, `plan_hash` and the pair above under `artifacts`. Only a verified pair can be sealed. Use the returned binding's lowercase digests for subsequent trial versions. Keep the output private. A later digest change invalidates the comparison even if the trial was sealed.

### Send the checks to Evolve

Use [the guarded scoring example](../../evolve/references/run.md#verify-builds-and-outcomes) to run `guard-score` before Evolve's numeric screen. It accepts a `score` plus `outcome`, `artifacts` or both. It returns a score with required evidence checks for Evolve to enforce. Use the standalone commands above for detailed reasons. Keep the original trial and receipts for review.

### Which jobs need attention?

```sh
echo '{"threshold_secs":3600,"jobs":[{"id":7,"connected":true,"state":"waiting","waited_secs":4000,"vram_gb":8,"reason":"GPU memory: insufficient space"}]}' | go run . queue
```

Project the snapshot to just these fields. Counts and age flags include only connected jobs in state `waiting`. GPU blocks require a reason starting with `GPU memory:` (case insensitive). Job 7 is a connected waiter over the threshold with a GPU memory reason. A snapshot shows the current blocker. Measure repeated waits and completions before attributing starvation to a policy.

### Do several failures share a location?

```powershell
@{log = Get-Content -Raw -LiteralPath ./cargo-test.log} | ConvertTo-Json | go run . failures
```

Use one Rust test log per build. Inspect groups by source location and OS error code, then review unattributed failures separately. Three tests timing out at one line give you one place to investigate. They may have different causes. The `summary_seen` flag means at least one test summary appeared. A partial log can omit later failures. Always check the original test exit code and summary.


## Synthetic smoke test

Run in PowerShell 7 in a disposable session. This example creates a local fixture ledger. Both flags describe simulated evidence. Never claim that a demonstration was an independent evaluation.

```powershell
$env:GOWORK='off'
$env:GOTOOLCHAIN='local'
$env:GOPROXY='off'
$store = Join-Path ([IO.Path]::GetTempPath()) ("eval-demo-" + [guid]::NewGuid().ToString('N'))
function Invoke-EvaluationDemo($command, $body) {
  $json = ConvertTo-Json -InputObject $body -Depth 20 -Compress
  $out = $json | go run . $command -store $store
  if ($LASTEXITCODE) { throw "Failed $command" }
  $out | ConvertFrom-Json -Depth 20
}
$plan = @{
  id='latency-demo'
  project='Synthetic demo'
  goal='Reduce latency by at least five milliseconds with correct output'
  cases=@(@{id='a';prompt='Sort an empty list'},@{id='b';prompt='Sort duplicate keys'})
  holdout=1
  metrics=@(@{name='ms';mode='decimal';direction='min';min_gain='5'})
  checks=@('correct')
}
$dev = Invoke-EvaluationDemo benchmark $plan
$key = @{id='trial-a';benchmark=$plan.id;plan_hash=$dev.plan_hash;baseline='fixture-old';candidate='fixture-new'}
$private = Invoke-EvaluationDemo seal $key
$trial = $key + @{
  independent=$true
  exposed=$false
  evidence='synthetic-fixture-only'
  checks=@{correct=$true}
  rows=@(@{id=$private.private_cases[0].id;values=@{ms=@{before='40';after='34'}}})
}
Invoke-EvaluationDemo check $trial
Invoke-EvaluationDemo run $trial
Invoke-EvaluationDemo replay @{id=$key.id}
$store
```

Expect a gain of 6 and an accept verdict. Check that run and replay return the same record hash.

## Protocol

- **expand** takes `{"plan":PLAN,"template":{"id":"size","prompt":"Sort {{value}} entries at boundary {{pivot}}"},"pivots":[10]}`. Replace PLAN with the object above. Inspect the returned plan with cases for 9, 10 and 11. This writes nothing. Related boundary cases can leak answers across splits. Keep them for development unless independently grouped.
- **policy** takes e.g. `{"id":"strict","version":1,"no_local_loss":["ms"],"required_checks":["correct"],"min_hidden_samples":2}`. Include the returned ID and hash object as `policy` on both plan and trial. Increase the example pool and holdout first. These trusted hooks only tighten decisions through data. No scripts run.
- **benchmark** freezes a plan and randomly reserves fresh cases. Supply 2–256 unique cases, 1–128 held out, at least one development case, 1–16 metrics and 1–32 named checks. **public** accepts `{"id":"latency-demo"}` to recover the development view and hash. Review public fields for identifying clues. Within one store, earlier public prompts cannot become private and earlier private prompts cannot be reused. Matching folds case and whitespace only. Check paraphrases and related groups yourself.
- **seal** accepts the five key fields above and binds one trial to one benchmark. Only the evaluator may see its output. Use immutable content identities. Record the evidence location and digest separately. The tool trusts the supplied identities, declarations and measurements. It cannot establish independence, inspect evidence quality or run the target workload.
- **check** validates a trial without saving or issuing a verdict. **run** records it once. Include both booleans, a local evidence reference, one row per private ID and boolean results for the planned checks. Omit missing measurements instead of guessing. A recorded incomplete attempt consumes the trial. Repeating identical evidence is safe. **replay** recomputes the decision and checks integrity. **history** accepts optional project, verdict and limit (1–500).
- Use quoted decimal strings. Direction is `min` or `max`. Primary gain must be positive and meet `min_gain`. Each additional metric specifies `max_loss`. In decimal mode compare arithmetic means. For points and relative modes use quoted event counts like `"7/100"` with matched totals per pair. Pool counts before comparing. A change from 10% to 12% is 2 points or 20 relative percent. Relative comparisons require a positive pooled baseline. Gains are exact fractions oriented so positive means better. Inspect local_loss_counts for regressions hidden by aggregation.

## Optional local actions

- **measure** takes `{"id":"trial-a","duration_ms":1200,"cost_microusd":100}` once per measured trial. **stats** takes an optional project and covers measured trials only. No background collection or transmission.
- **learn** takes trial_id, lesson, scope, limitations, reviewed set to true and optional id and tags. Record failures too. **search** accepts optional query, tag, project, limit and include_retired. **retire** takes learning_id and reason. Only share reviewed material across authorized projects in the same store. Retirement preserves history.
- **checkpoint** takes absolute project_root and files as an explicit list of relative paths. Limit 128 regular files, 4 MiB each, 8 MiB combined. **restore** takes id and a new absolute destination outside the original tree. Use a private destination parent. A failed restore can leave partial output. Treat it as unusable and retry into a new path. Inspect restored bytes before integrating. Never include secrets.
- **git-tree** takes absolute repo_path for a trusted local Git repository. Use a complete, clean working tree with only the intended staged changes. Use the staged tree_oid as the candidate before sealing. **git-plan** takes trial_id, repo_path and paths listing the exact staged changes. **git-verify** takes those same fields plus the returned fingerprint. Review the diff and approval separately. Stop on drift. These commands do not stage, commit or push.

## Storage and privacy

Use `-store ABSOLUTE_DIRECTORY` on a private local filesystem with hard links, such as NTFS. The default is `~/.agent-experiments`. Keep it outside repositories and shared or synced folders. Restrict directory access with OS permissions before use. Windows mode bits alone are insufficient. Use a separate evaluator account when the builder would otherwise have access. Never log private inputs, errors or seal output in a shared chat.

The ledger retains plaintext, including checkpoint contents. Hashes detect accidental corruption. Someone with write access can replace records. Back up the entire directory under the same controls. Keep the evaluator version with the evidence. No automatic expiry, scheduler, global hook or deployment is installed.
