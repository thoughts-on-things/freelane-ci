# freelane-server: the control plane. Holds the GitHub App key, listens to every pool's scale set,
# places runners on agents and serves the API on port 8080. Needs Postgres.
FROM golang:1.27.3-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.buildVersion=${VERSION}" -o /freelane-server ./cmd/freelane-server

# The agent for every workstation platform, built once on the build machine. The control plane
# serves them, with install scripts, so a computer joins with one command and gets a matching agent.
FROM --platform=$BUILDPLATFORM golang:1.27.3-alpine AS agents
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN for target in darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do \
      os="${target%/*}"; arch="${target#*/}"; ext=""; [ "$os" = windows ] && ext=.exe; \
      CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -ldflags="-s -w -X main.buildVersion=${VERSION}" \
        -o "/agents/freelane-agent-$os-$arch$ext" ./cmd/freelane-agent || exit 1; \
    done

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /freelane-server /freelane-server
COPY --from=agents /agents /usr/share/freelane/agents
EXPOSE 8080
ENTRYPOINT ["/freelane-server"]
