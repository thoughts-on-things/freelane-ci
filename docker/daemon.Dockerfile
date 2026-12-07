# freelaned: listens for jobs on a runner scale set, runs one ephemeral runner container per job,
# and serves the dashboard on port 7878. Needs the Docker socket of the host that runs the runners.
FROM golang:1.27.3-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
COPY web/embed.go ./web/
COPY web/dist ./web/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /freelaned ./cmd/freelaned

FROM gcr.io/distroless/static-debian12
COPY --from=build /freelaned /freelaned
# The container's own network is private; publish the port to choose who can reach it.
ENV FREELANE_DASHBOARD_ADDR=:7878
EXPOSE 7878
ENTRYPOINT ["/freelaned"]
