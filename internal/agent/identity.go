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
	id, err := LoadIdentity(dir)
	switch {
	case err == nil:
		return id, nil
	case !errors.Is(err, fs.ErrNotExist):
		return Identity{}, err
	case token == "":
		return Identity{}, fmt.Errorf("no identity in %s: set FREELANE_ENROLLMENT_TOKEN to enroll this agent", dir)
	}

	resp, err := enroller.Enroll(ctx, connect.NewRequest(&freelanev1.EnrollRequest{Token: token}))
	if err != nil {
		return Identity{}, fmt.Errorf("enrolling: %w", err)
	}
	id = Identity{AgentID: resp.Msg.AgentId, Name: resp.Msg.Name, Credential: resp.Msg.Credential}
	return id, SaveIdentity(dir, id)
}

// LoadIdentity returns the identity saved in dir, or fs.ErrNotExist.
func LoadIdentity(dir string) (Identity, error) {
	path := filepath.Join(dir, IdentityFile)
	saved, err := os.ReadFile(path)
	if err != nil {
		return Identity{}, err
	}
	var id Identity
	if err := json.Unmarshal(saved, &id); err != nil || id.AgentID == "" || id.Credential == "" {
		return Identity{}, fmt.Errorf("%s is damaged; delete it and enroll again", path)
	}
	return id, nil
}

// SaveIdentity saves id in dir, readable only by the agent.
func SaveIdentity(dir string, id Identity) error {
	encoded, err := json.Marshal(id)
	if err != nil {
		return fmt.Errorf("encoding identity: %w", err)
	}
	return WriteFile(filepath.Join(dir, IdentityFile), encoded)
}

// WriteFile writes a file readable only by its owner, creating its directory.
// It writes then renames, so a crash never leaves half a file behind.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("saving %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("saving %s: %w", path, err)
	}
	return nil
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
