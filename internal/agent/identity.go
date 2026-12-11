package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"

	"connectrpc.com/connect"

	freelanev1 "github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1"
	"github.com/thoughts-on-things/freelane-ci/internal/api/freelane/v1/freelanev1connect"
)

// IdentityFile is where an agent keeps its credential, inside its state directory.
const IdentityFile = "identity.json"

// Identity is what enrollment gives an agent.
type Identity struct {
	AgentID    string `json:"agent_id"`
	Name       string `json:"name"`
	Credential string `json:"credential"`
}

// Enroller trades an enrollment token for an Identity.
type Enroller interface {
	Enroll(context.Context, *connect.Request[freelanev1.EnrollRequest]) (*connect.Response[freelanev1.EnrollResponse], error)
}

// LoadOrEnroll returns the identity saved in dir, or enrolls with token and
// saves the result readable only by the agent.
func LoadOrEnroll(ctx context.Context, enroller Enroller, dir, token string) (Identity, error) {
	path := filepath.Join(dir, IdentityFile)
	saved, err := os.ReadFile(path)
	switch {
	case err == nil:
		var id Identity
		if err := json.Unmarshal(saved, &id); err != nil || id.AgentID == "" || id.Credential == "" {
			return Identity{}, fmt.Errorf("%s is damaged; delete it and enroll again", path)
		}
		return id, nil
	case !errors.Is(err, fs.ErrNotExist):
		return Identity{}, fmt.Errorf("reading %s: %w", path, err)
	case token == "":
		return Identity{}, fmt.Errorf("no identity in %s: set FREELANE_ENROLLMENT_TOKEN to enroll this agent", dir)
	}

	resp, err := enroller.Enroll(ctx, connect.NewRequest(&freelanev1.EnrollRequest{Token: token}))
	if err != nil {
		return Identity{}, fmt.Errorf("enrolling: %w", err)
	}
	id := Identity{AgentID: resp.Msg.AgentId, Name: resp.Msg.Name, Credential: resp.Msg.Credential}
	encoded, err := json.Marshal(id)
	if err != nil {
		return Identity{}, fmt.Errorf("encoding identity: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Identity{}, fmt.Errorf("creating state directory: %w", err)
	}
	// Write then rename, so a crash never leaves half a credential behind.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return Identity{}, fmt.Errorf("saving identity: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return Identity{}, fmt.Errorf("saving identity: %w", err)
	}
	return id, nil
}

// NewClient returns an AgentService client that sends credential with every call.
func NewClient(client *http.Client, serverURL, credential string) freelanev1connect.AgentServiceClient {
	return freelanev1connect.NewAgentServiceClient(client, serverURL, connect.WithInterceptors(bearer(credential)))
}

// bearer adds the agent's credential to unary and streaming calls.
type bearer string

func (b bearer) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		req.Header().Set("Authorization", "Bearer "+string(b))
		return next(ctx, req)
	}
}

func (b bearer) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		conn.RequestHeader().Set("Authorization", "Bearer "+string(b))
		return conn
	}
}

func (b bearer) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
