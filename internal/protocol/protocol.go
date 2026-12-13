// Package protocol holds the facts the control plane and the agent must agree
// on, so each is defined once.
package protocol

import (
	"regexp"
	"time"
)

var (
	// PoolName is a valid pool name. It becomes the runs-on label and the
	// prefix of runner names. schemas/pools.schema.json repeats it for
	// editors, and a test keeps the two in step.
	PoolName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	// RunnerName is a valid runner name: a pool name, a dash and a random
	// suffix. Agents check it before using a name in a Docker API path.
	RunnerName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}-[a-z0-9]{8}$`)
	// Host is a computer's host name, as a workstation names itself.
	Host = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,62}$`)
	// Login is a GitHub login, such as a workstation's owner.
	Login = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,38}$`)
)

const (
	// ReportEvery is how often agents report their containers.
	ReportEvery = 15 * time.Second
	// UploadTTL bounds how long a cache upload may take: presigned bucket
	// URLs, the agent's own upload URLs and unfinished reservations all
	// expire after it.
	UploadTTL = 6 * time.Hour
)
