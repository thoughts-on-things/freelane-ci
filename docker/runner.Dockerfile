# Ephemeral GitHub Actions runner: the Freelane agent starts one container per job with a
# single-use JIT config, and the container removes itself when the job ends.
# internal/runnerkit pins the same release, with checksums, for VM guests: bump both together.
FROM ghcr.io/actions/actions-runner:2.338.2
COPY --chmod=755 docker/runner-entrypoint.sh /usr/local/bin/freelane-runner
ENTRYPOINT ["/usr/local/bin/freelane-runner"]
