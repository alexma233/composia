//nolint:goconst
package cli

import (
	"strings"
	"time"

	controllerv1 "forgejo.alexma.top/alexma233/composia/gen/go/proto/composia/controller/v1"
	"forgejo.alexma.top/alexma233/composia/internal/platform/rpcutil"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func taskStatusText(value controllerv1.TaskStatus) string {
	return rpcutil.EnumName(value, controllerv1.TaskStatus_name)
}

func taskTypeText(value controllerv1.TaskType) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "TASK_TYPE_"))
}

func taskSourceText(value controllerv1.TaskSource) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "TASK_SOURCE_"))
}

func taskStepNameText(value controllerv1.TaskStepName) string {
	return strings.ToLower(strings.TrimPrefix(value.String(), "TASK_STEP_NAME_"))
}

func capabilityReasonText(value controllerv1.CapabilityReasonCode) string {
	if value == controllerv1.CapabilityReasonCode_CAPABILITY_REASON_CODE_UNSPECIFIED {
		return ""
	}
	return strings.ToLower(strings.TrimPrefix(value.String(), "CAPABILITY_REASON_CODE_"))
}

var (
	encodeTaskStatus = rpcutil.EnumEncoder[string, controllerv1.TaskStatus](controllerv1.TaskStatus_name)
	encodeTaskType   = rpcutil.EnumEncoder[string, controllerv1.TaskType](controllerv1.TaskType_name)
)

func taskStatusesFromTexts(values []string) []controllerv1.TaskStatus {
	return taskFilters(values, encodeTaskStatus)
}

func taskTypesFromTexts(values []string) []controllerv1.TaskType {
	return taskFilters(values, encodeTaskType)
}

func taskFilters[E ~int32](values []string, encode func(string) E) []E {
	filters := make([]E, 0, len(values))
	for _, value := range values {
		if filter := encode(strings.TrimSpace(strings.ToLower(value))); filter != 0 {
			filters = append(filters, filter)
		}
	}
	return filters
}

func taskDecisionFromText(value string) controllerv1.TaskConfirmationDecision {
	switch strings.TrimSpace(strings.ToLower(value)) {
	case "approve":
		return controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_APPROVE
	case "rollback":
		return controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ROLLBACK
	case "acknowledge-migration-reconciled":
		return controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_ACKNOWLEDGE_MIGRATION_RECONCILED
	case "reject":
		return controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_REJECT
	default:
		return controllerv1.TaskConfirmationDecision_TASK_CONFIRMATION_DECISION_UNSPECIFIED
	}
}

func formatProtoTimestamp(value *timestamppb.Timestamp) string {
	if value == nil {
		return ""
	}
	return value.AsTime().UTC().Format(time.RFC3339)
}
