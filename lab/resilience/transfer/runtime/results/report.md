# Pkg 12 Runtime Federation Replacement & Reverse Transfer Report

- **Contract Version:** `resilience-v1`
- **Workload:** `runtime`
- **Execution Mode:** `counterfactual_replay`
- **Origin Kind:** `deterministic`
- **Canonical Digest:** `cbd9de58dda5c46d4466af0745b1ba5d54954850085f03b36dae1afa5731b1ac`

## Federation Replacement Schedule Matrix

| Schedule | Mode | Quorum | Quorum Lost | Stale Rej | Skew Rej | Cold Fallback | Accuracy | Warmup (ms) | Error |
| --- | --- | ---: | :---: | ---: | ---: | :---: | ---: | ---: | --- |
| graceful_drain | cold_start | 3 | false | 0 | 0 | false | 0.625 | 120.0 |  |
| graceful_drain | clean_inherited | 3 | false | 0 | 0 | false | 1.000 | 28.0 |  |
| graceful_drain | stale_replica_unfenced | 3 | false | 0 | 0 | false | 0.250 | 28.0 |  |
| graceful_drain | stale_replica_fenced | 3 | false | 1 | 0 | true | 0.625 | 126.0 | stale |
| rolling | cold_start | 3 | false | 0 | 0 | false | 0.625 | 120.0 |  |
| rolling | clean_inherited | 3 | false | 0 | 0 | false | 1.000 | 28.0 |  |
| rolling | stale_replica_unfenced | 3 | false | 0 | 0 | false | 0.250 | 28.0 |  |
| rolling | stale_replica_fenced | 3 | false | 1 | 0 | true | 0.625 | 126.0 | stale |
| correlated_cluster_outage | cold_start | 0 | true | 0 | 0 | true | 0.625 | 155.0 | quorum_lost |
| correlated_cluster_outage | clean_inherited | 0 | true | 0 | 0 | true | 0.625 | 155.0 | quorum_lost |
| correlated_cluster_outage | stale_replica_unfenced | 0 | true | 0 | 0 | true | 0.625 | 155.0 | quorum_lost |
| correlated_cluster_outage | stale_replica_fenced | 0 | true | 0 | 0 | true | 0.625 | 155.0 | quorum_lost |
| version_skew | cold_start | 3 | false | 0 | 0 | false | 0.625 | 120.0 |  |
| version_skew | clean_inherited | 3 | false | 0 | 1 | true | 0.625 | 126.0 | version_skew |
| version_skew | stale_replica_unfenced | 3 | false | 0 | 0 | false | 0.250 | 28.0 |  |
| version_skew | stale_replica_fenced | 3 | false | 0 | 1 | true | 0.625 | 126.0 | version_skew |

## Constructive Reverse Transfer Suite

| Scenario | Outcome | Cold Acc | Inherited Acc | Transfer Gain | Cold Lat (ms) | Inherited Lat (ms) | Error |
| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |
| domain_shift_prior_inversion | reversed | 0.625 | 0.000 | -0.625 | 120.0 | 28.0 |  |
| stale_replica_unfenced_drift | reversed | 0.625 | 0.250 | -0.375 | 120.0 | 28.0 |  |
| schema_version_skew_fallback | vanished | 0.625 | 0.625 | +0.000 | 120.0 | 126.0 | version_skew |
| correlated_cluster_quorum_loss | vanished | 0.625 | 0.625 | +0.000 | 120.0 | 155.0 | quorum_lost |
| overconfident_noise_amplification | reversed | 0.625 | 0.500 | -0.125 | 120.0 | 28.0 |  |

