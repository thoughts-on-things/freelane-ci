# Ephemeral GitHub Actions runner: fetches one JIT config from the jit-broker, runs one job, exits.
# Restart the container (restart: always) for a clean filesystem and a fresh registration per job.
FROM ghcr.io/actions/actions-runner:2.338.2
COPY --chmod=755 docker/runner-entrypoint.sh /usr/local/bin/freelane-runner
ENTRYPOINT ["/usr/local/bin/freelane-runner"]
