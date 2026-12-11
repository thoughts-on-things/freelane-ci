package token

import (
	"bytes"
	"strings"
	"testing"
)

func TestNew(t *testing.T) {
	a, b := New(Agent), New(Agent)
	if a == b || !strings.HasPrefix(a, Agent) || len(a) != len(Agent)+52 {
		t.Fatalf("tokens %q and %q", a, b)
	}
	if !bytes.Equal(Hash(a), Hash(a)) || bytes.Equal(Hash(a), Hash(b)) {
		t.Fatal("Hash is not a stable digest")
	}
}
