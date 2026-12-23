# Pkg 12 Multi-Room Books Transfer & Scaling Report

- Schema: `cogitamus/resilience/transfer/books-scale-report/v1`
- Fixture source: `Catena/memoria` @ `976a8608c854c69241d1e5c9379972cc8aee5a7a`
- Real connect queries loaded: `30`
- Fixed reader context budget: `max_context_bytes=2048`, `max_input_tokens=768`, `max_output_tokens=256`, `max_candidates=6`

## Scaling Summary (1 -> 1,000 -> 10,000 Books)

| Scale | Passed | Corpus Bytes | Index Bytes | Index Build (ms) | Max Ctx Bytes (Cap) | Avg Visits | Avg Latency (ms) | Citations (Valid/Total) | Audit Calls (OK/Total) |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 35/35 | 10860 | 17452 | 0.236 | 868 (2048) | 2.34 | 0.073 | 77/77 (100.0%) | 35/35 |
| 1000 | 35/35 | 191346 | 181560 | 6.541 | 874 (2048) | 2.34 | 0.108 | 77/77 (100.0%) | 35/35 |
| 10000 | 35/35 | 1817346 | 1381952 | 47.147 | 877 (2048) | 2.34 | 0.079 | 77/77 (100.0%) | 35/35 |

## Workload Categories

| Scale | Category | Passed | Total | Pass Rate |
| ---: | :--- | ---: | ---: | ---: |
| 1 | `connect_real` | 30 | 30 | 100.0% |
| 1 | `ambiguous_name` | 2 | 2 | 100.0% |
| 1 | `two_room_join` | 1 | 1 | 100.0% |
| 1 | `contradictory_edition` | 1 | 1 | 100.0% |
| 1 | `retraction` | 1 | 1 | 100.0% |
| 1000 | `connect_real` | 30 | 30 | 100.0% |
| 1000 | `ambiguous_name` | 2 | 2 | 100.0% |
| 1000 | `two_room_join` | 1 | 1 | 100.0% |
| 1000 | `contradictory_edition` | 1 | 1 | 100.0% |
| 1000 | `retraction` | 1 | 1 | 100.0% |
| 10000 | `connect_real` | 30 | 30 | 100.0% |
| 10000 | `ambiguous_name` | 2 | 2 | 100.0% |
| 10000 | `two_room_join` | 1 | 1 | 100.0% |
| 10000 | `contradictory_edition` | 1 | 1 | 100.0% |
| 10000 | `retraction` | 1 | 1 | 100.0% |
