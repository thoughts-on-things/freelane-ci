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

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /freelane-server /freelane-server
EXPOSE 8080
ENTRYPOINT ["/freelane-server"]
