package docker

import (
	"context"
	"fmt"
	"net"
	"strings"

	"github.com/Microsoft/go-winio"
)

// dialer reaches Docker Desktop's named pipe, or a unix socket, which Windows
// has too.
func dialer(host string) (func(context.Context) (net.Conn, error), error) {
	if pipe, ok := strings.CutPrefix(host, "npipe://"); ok && pipe != "" {
		pipe = strings.ReplaceAll(pipe, "/", `\`)
		return func(ctx context.Context) (net.Conn, error) { return winio.DialPipeContext(ctx, pipe) }, nil
	}
	if socket, ok := strings.CutPrefix(host, "unix://"); ok && socket != "" {
		return unixDialer(socket), nil
	}
	return nil, fmt.Errorf("DOCKER_HOST must be an npipe:// or unix:// address, got %q", host)
}
