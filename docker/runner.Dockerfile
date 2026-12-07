# Ephemeral GitHub Actions runner: gets one JIT config, runs one job, exits.
# Restart the container (restart: always) for a clean filesystem and a fresh registration per job.
FROM ghcr.io/actions/actions-runner:2.338.2
USER root
RUN apt-get update \
    && apt-get install -y --no-install-recommends openssl \
    && rm -rf /var/lib/apt/lists/*
COPY --chmod=755 docker/runner-entrypoint.sh /usr/local/bin/freelane-runner
USER runner
ENTRYPOINT ["/usr/local/bin/freelane-runner"]
