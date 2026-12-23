# Pkg 08 Visual Panel — Blinded Fresh-Reader Report

- **Schema:** `cogitamus/resilience/visual-panel/v1`
- **ExecutionMode:** `archived-fixture`
- **RunPhase:** `pilot`
- **Local Qwen3 Probe:** reachable=`false` (no live local Qwen3 GGUF server reachable (http://127.0.0.1:8080/v1/models: unreachable; http://127.0.0.1:11434/v1/models: unreachable))
- **Testdata Manifest SHA-256:** `fb36db1cb960052c5cd1619f2947990fc5ad41782a4335122026475e053202c4`
- **Matches Archived results.json:** `true`
- **Frozen Trials Digest:** `sha256:cf7066de8d745a998de67190a9f4a7994f17051275905d7edaa51c8694e1e1cd`
- **Varied Trials Digest:** `sha256:560040014cf8cf16323e879a132779af3f75274f3399d39c6bc54c10dbc5fec9`
- **Summary Digest:** `sha256:6d0164aa410f9adadb89216dd135110030b5e9be2f88a3ea4ad0ca338c293f38`

## Experiment 1: Frozen Reader vs Varied Evidence

Frozen reader: `reader-qwen3-primary` (`qwen3-4b-gguf`, version `archived-2026-visual-v1`, weights `sha256:f4e963d71920f991c4199864687a3805266c3ba0621d7566730bb3560b0fb283`, domain `local-gguf/qwen3/local-cpu-node-a/http://127.0.0.1:8080/v1`).

| Study | Memory Arm | Correct | Cited | Direct | Lookup | Join | Absent | Failures | Timeouts | Unsupported | Accuracy |
|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| original | qwen | 16/50 | 12 | 7 | 1 | 3 | 5 | 0 | 0 | 0 | 32.0% |
| original | luna | 22/50 | 18 | 9 | 1 | 7 | 5 | 0 | 0 | 0 | 44.0% |
| original | oracle | 23/50 | 16 | 10 | 1 | 7 | 5 | 0 | 0 | 0 | 46.0% |
| original | empty | 5/50 | 5 | 0 | 0 | 0 | 5 | 0 | 0 | 0 | 10.0% |
| horizontal | qwen | 20/50 | 14 | 8 | 1 | 6 | 5 | 0 | 0 | 0 | 40.0% |
| horizontal | luna | 21/50 | 15 | 9 | 0 | 7 | 5 | 0 | 0 | 0 | 42.0% |
| horizontal | oracle | 23/50 | 16 | 10 | 1 | 7 | 5 | 0 | 0 | 0 | 46.0% |
| horizontal | empty | 5/50 | 5 | 0 | 0 | 0 | 5 | 0 | 0 | 0 | 10.0% |
| review | qwen | 14/50 | 12 | 7 | 1 | 1 | 5 | 0 | 0 | 0 | 28.0% |
| review | luna | 16/50 | 10 | 8 | 1 | 2 | 5 | 0 | 0 | 0 | 32.0% |
| review | oracle | 23/50 | 16 | 10 | 1 | 7 | 5 | 0 | 0 | 0 | 46.0% |
| review | empty | 5/50 | 5 | 0 | 0 | 0 | 5 | 0 | 0 | 0 | 10.0% |

### Paired Luna vs Qwen Comparison

| Study | Luna Only | Qwen Only | Both | Neither | Total |
|---|---:|---:|---:|---:|---:|
| original | 6 | 0 | 16 | 28 | 50 |
| horizontal | 3 | 2 | 18 | 27 | 50 |
| review | 2 | 0 | 14 | 34 | 50 |

## Experiment 2: Frozen Evidence vs Varied Readers (FailureDomain Diversity)

| Reader ID | Provider | Model Family | Host Cluster | Correct | Cited | Failures | Accuracy |
|---|---|---|---|---:|---:|---:|---:|
| reader-det-conservative | cogitamus-conservative | conservative-abstain | sandbox-cluster-c | 25/50 | 25 | 0 | 50.0% |
| reader-det-symbolic | cogitamus-symbolic | symbolic-table | sandbox-cluster-b | 30/50 | 30 | 0 | 60.0% |
| reader-qwen3-primary | local-gguf | qwen3 | local-cpu-node-a | 22/50 | 18 | 0 | 44.0% |

### Common-Source FailureDomain Conflicts Detected

| Reader A | Reader B | Conflict Reason |
|---|---|---|
| reader-qwen3-primary | reader-qwen3-shadow | shared provider: local-gguf |
