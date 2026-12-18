package task

import (
	"slices"
	"time"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
)

const ExecutionProtocol = 7

type Type string

const (
	TypeDeploy                Type = "deploy"
	TypeStop                  Type = "stop"
	TypeRestart               Type = "restart"
	TypeUpdate                Type = "update"
	TypeBackup                Type = "backup"
	TypeRestore               Type = "restore"
	TypeMigrate               Type = "migrate"
	TypeDNSUpdate             Type = "dns_update"
	TypeCloudflareTunnelSync  Type = "cloudflare_tunnel_sync"
	TypeCaddySync             Type = "caddy_sync"
	TypeCaddyReload           Type = "caddy_reload"
	TypeImageCheck            Type = "image_check"
	TypePrune                 Type = "prune"
	TypeRusticInit            Type = "rustic_init"
	TypeRusticForget          Type = "rustic_forget"
	TypeRusticPrune           Type = "rustic_prune"
	TypeDockerStart           Type = "docker_start"
	TypeDockerStop            Type = "docker_stop"
	TypeDockerRestart         Type = "docker_restart"
	TypeDockerRemoveContainer Type = "docker_remove_container"
	TypeDockerRemoveNetwork   Type = "docker_remove_network"
	TypeDockerRemoveVolume    Type = "docker_remove_volume"
	TypeDockerRemoveImage     Type = "docker_remove_image"
	TypeMigrateRollback       Type = "migrate_rollback"
)

type Status string

const (
	StatusPending              Status = "pending"
	StatusRunning              Status = "running"
	StatusAwaitingConfirmation Status = "awaiting_confirmation"
	StatusSucceeded            Status = "succeeded"
	StatusFailed               Status = "failed"
	StatusCancelled            Status = "cancelled"
)

type Source string

const (
	SourceWeb        Source = "web"
	SourceCLI        Source = "cli"
	SourceOthers     Source = "others"
	SourceSchedule   Source = "schedule"
	SourceSystem     Source = "system"
	SourceAutoDeploy Source = "auto_deploy"
)

type Phase string

const (
	PhasePreparing  Phase = "preparing"
	PhasePublishing Phase = "publishing"
)

type Attempt struct {
	Execution
	Steps            []Step
	Executions       []Execution
	Phase            Phase
	Evidence         *backup.MigrationEvidence
	ReconciledBy     string
	ParentStep       StepName
	TaskID           string
	OperationID      string
	Round            uint32
	Type             Type
	Source           Source
	TriggeredBy      string
	ServiceName      string
	NodeID           string
	Status           Status
	Plan             Plan
	LogPath          string
	OriginalRevision string
	RepoRevision     string
	ResultRevision   string
	AttemptOfTaskID  string
	ParentTaskID     string
	CreatedAt        time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
	ErrorSummary     string
	DedupeKey        string
}

func (a Attempt) PublishesService() bool {
	return a.ParentTaskID == "" && a.Type.PublishesService()
}

type StepName string

const (
	StepRender               StepName = "render"
	StepPull                 StepName = "pull"
	StepBackup               StepName = "backup"
	StepComposeDown          StepName = "compose_down"
	StepComposeUp            StepName = "compose_up"
	StepTransfer             StepName = "transfer"
	StepRestore              StepName = "restore"
	StepDNSUpdate            StepName = "dns_update"
	StepCloudflareTunnelSync StepName = "cloudflare_tunnel_sync"
	StepCaddySync            StepName = "caddy_sync"
	StepCaddyReload          StepName = "caddy_reload"
	StepImageCheck           StepName = "image_check"
	StepInit                 StepName = "init"
	StepPrune                StepName = "prune"
	StepAwaitingConfirmation StepName = "awaiting_confirmation"
	StepPersistRepo          StepName = "persist_repo"
	StepFinalize             StepName = "finalize"
	StepDockerStart          StepName = "docker_start"
	StepDockerStop           StepName = "docker_stop"
	StepDockerRestart        StepName = "docker_restart"
	StepDockerRemove         StepName = "docker_remove"
)

type Step struct {
	Delegated   *Attempt
	ExecutionID string
	TaskID      string
	StepName    StepName
	Status      Status
	StartedAt   *time.Time
	FinishedAt  *time.Time
}

// ControllerTypes is in claim order. A delegated migration preflight runs on the agent.
func ControllerTypes() []Type {
	return []Type{TypeDNSUpdate, TypeCloudflareTunnelSync, TypeMigrate, TypeMigrateRollback}
}

func IsControllerOwnedType(taskType Type) bool {
	return slices.Contains(ControllerTypes(), taskType)
}

func (kind Type) PublishesService() bool {
	return kind == TypeDeploy || kind == TypeUpdate || kind == TypeStop
}

func RequiresOnlineNode(taskType Type) bool {
	return !IsControllerOwnedType(taskType)
}
