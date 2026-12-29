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
- Self-hosted pools: a control plane on Postgres and agents on amd64 and arm64
  machines, one ephemeral runner container per job through GitHub runner scale sets
- Live dashboard with GitHub or proxy sign-in, viewer and admin roles, an audit
  log, and its API, hardened for a public address
- Built-in Actions cache for self-hosted pools on S3-compatible storage
- Workstations: people's own Macs, Windows and Linux computers run their own
  jobs in a fresh container or VM, after GitHub's free minutes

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
