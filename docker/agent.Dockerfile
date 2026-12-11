# freelane-agent: runs one node's runner containers for the control plane. Needs the node's Docker
# socket and an outbound connection to the control plane; it opens no port unless the cache is on.
FROM golang:1.27.3-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.buildVersion=${VERSION}" -o /freelane-agent ./cmd/freelane-agent

# Root, because the Docker socket usually belongs to root. Whoever reaches that socket owns the
# host anyway, so the agent's safety comes from running nothing but runner containers.
FROM gcr.io/distroless/static-debian12
COPY --from=build /freelane-agent /freelane-agent
VOLUME /var/lib/freelane
ENTRYPOINT ["/freelane-agent"]
