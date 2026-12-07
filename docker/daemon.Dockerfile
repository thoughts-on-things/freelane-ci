# freelaned: listens for jobs on a runner scale set and runs one ephemeral runner container per job.
# Needs the Docker socket of the host that runs the runners.
FROM golang:1.27.3-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /freelaned ./cmd/freelaned

FROM gcr.io/distroless/static-debian12
COPY --from=build /freelaned /freelaned
ENTRYPOINT ["/freelaned"]
