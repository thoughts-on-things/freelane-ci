//go:build !windows

package docker

import (
	"context"
	"fmt"
	"net"
	"strings"
)

func dialer(host string) (func(context.Context) (net.Conn, error), error) {
	socket, ok := strings.CutPrefix(host, "unix://")
	if !ok || socket == "" {
		return nil, fmt.Errorf("DOCKER_HOST must be a unix:// socket, got %q", host)
	}
	return unixDialer(socket), nil
}
