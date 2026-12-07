module github.com/thoughts-on-things/freelane-ci

go 1.27.3

require (
	connectrpc.com/connect v1.21.1
	github.com/actions/scaleset v0.5.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/golang-jwt/jwt/v5 v5.3.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
)

tool (
	connectrpc.com/connect/cmd/protoc-gen-connect-go
	google.golang.org/protobuf/cmd/protoc-gen-go
)
