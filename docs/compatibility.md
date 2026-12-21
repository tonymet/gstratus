# Compatibility Matrix

Coverage percentages below measure progress against each group's **target scope** for that tier (not the entire `gcloud` surface). Unimplemented commands fail fast with exit code `2`.

## Tier 1 — Core Daily Ops & CI/CD

| Command Group | Tier 1 Coverage | Implemented Today | Remaining for Tier 1 |
|---|---:|---|---|
| `secrets` | 75% | `list`, `describe`, `create`, `delete`, `versions list`, `versions access` | `versions add`, `disable`, `enable`, `destroy`, IAM bindings |
| `run` | 70% | `deploy`, `services list/describe/delete`, `jobs list/describe/execute/delete`, `jobs executions list/describe` | `services update-traffic`, `jobs create/update`, `jobs executions cancel` |
| `auth` | 60% | `list`, `print-access-token`, `print-identity-token` | `application-default print-access-token`, `activate-service-account` |
| `compute` | 55% | `instances list/describe/start/stop/delete`, plus 29 spec-driven `list`/`describe` commands (`addresses`, `backend-services`, `disks`, `firewall-rules`, `forwarding-rules`, `health-checks`, `images`, `machine-types`, `networks`, `networks subnets`, `project-info`, `regions`, `routers`, `snapshots`, `zones`) | `instances create/reset/get-serial-port-output`, `ssh`, `create`/`delete` for `disks`/`firewall-rules`/`addresses`/`snapshots` |
| `config` | 45% | `get`, `list`, `set` | `unset`, `configurations list/create/activate/delete` |
| `storage` | 45% | `ls`, `cp` (streaming), `rm`, `buckets list` | `cp -r`, `mv`, `cat`, `buckets create/delete/describe` |
| `projects` | 40% | `list`, `describe` | `get-iam-policy`, `add/remove-iam-policy-binding` |
| `iam` | 35% | `service-accounts list/describe`, `roles list` | `service-accounts create/delete`, `roles describe`, shared IAM policy helper |
| `services` | 25% | `list` | `enable`, `disable`, `describe` |
| `builds` | 0% | — | `list`, `describe`, `log`, `submit` |
| `artifacts` | 0% | — | `repositories list/describe`, `docker images list/delete`, `print-settings` |

## Tier 2 — Platform & Automation

| Command Group | Tier 2 Coverage | Implemented Today | Remaining for Tier 2 |
|---|---:|---|---|
| `pubsub` | 30% | `topics list/describe`, `subscriptions list/describe` | `topics create/delete/publish`, `subscriptions create/delete/pull/ack` |
| `container` | 0% | — | `clusters list/describe/get-credentials`, `node-pools list/describe` |
| `logging` | 0% | — | `read`, `logs list`, `sinks list` |
| `dns` | 0% | — | `managed-zones list/describe`, `record-sets list/create/delete` |
| `sql` | 0% | — | `instances list/describe`, `databases list`, `backups list` |
| `scheduler` / `tasks` | 0% | — | `jobs list/describe/run/pause/resume` |

## Tier 3 — Long-Tail / Specialized

TBD (`spanner`, `dataproc`, `dataflow`, `ai`, `alpha`/`beta`, etc.).
