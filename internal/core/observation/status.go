// Package observation defines the facts a node can report independently of task outcomes.
package observation

const (
	ServiceRuntimeRunning = "running"
	ServiceRuntimeStopped = "stopped"
	ServiceRuntimeError   = "error"
	ServiceRuntimeUnknown = "unknown"
)

const (
	ImageCheckStatusUnknown = "unknown"
	ImageCheckStatusOK      = "ok"
	ImageCheckStatusError   = "error"
)

const (
	ConsistencyUnknown       = "unknown"
	ConsistencyConsistent    = "consistent"
	ConsistencyDrifted       = "drifted"
	ConsistencyError         = "error"
	ConsistencyNotApplicable = "not_applicable"
)
