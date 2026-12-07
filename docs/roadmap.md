# Roadmap

## Now

- Deterministic config-based routing
- GitHub Action outputs
- CLI resolver
- Built-in runner labels for GitHub, Blacksmith, Ubicloud, WarpBuild, Namespace
- GitHub usage collection from workflow job history
- CLI-generated GitHub Actions workflows
- GitHub Actions workflow migration
- Config schema docs and examples
- Self-hosted providers with capacity routing and public-repo guards
- Ephemeral runner image and JIT broker for self-hosted pools
- `freelaned` autoscaler: one runner container per job through GitHub runner scale sets
- Live dashboard and API for the autoscaled pool
- Built-in Actions cache for autoscaled pools, on disk or S3-compatible storage

## Next

- Provider status checks
- Better queue-risk scoring
- Provider-native usage adapters where APIs exist
- Slack/webhook alerts
- Stuck-run monitor workflow

## Later

- GitHub App for org-wide routing
- CircleCI/GitLab/Azure/Travis external pipeline adapters
- Provider metadata registry
- Release automation
