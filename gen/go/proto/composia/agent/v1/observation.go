package agentv1

import commonv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/common/v1"

// Keep existing Go clients source-compatible with the shared observation types.
type (
	ServiceConsistencyCheck   = commonv1.ServiceConsistencyCheck
	ServiceConsistencyOutcome = commonv1.ServiceConsistencyOutcome
)
