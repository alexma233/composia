package task

import "forgejo.alexma.top/alexma233/composia/internal/core/backup"

// Plan is the pinned input for a target. Reads overlay receipts without changing the admitted input.
type Plan struct {
	DockerMutation
	PruneTarget             string            `json:"target,omitempty"`
	Migration               *backup.Migration `json:"migration,omitempty"`
	TargetRusticRevision    string            `json:"target_rustic_revision,omitempty"`
	TargetRusticFingerprint string            `json:"target_rustic_fingerprint,omitempty"`
	TargetRusticDir         string            `json:"target_rustic_dir,omitempty"`
	StopProject             string            `json:"stop_project,omitempty"`
	RusticInfra             bool              `json:"rustic_infra,omitempty"`
	RusticRevision          string            `json:"rustic_revision,omitempty"`
	RusticFingerprint       string            `json:"rustic_fingerprint,omitempty"`
	RusticDir               string            `json:"rustic_dir,omitempty"`
	Fingerprint             string            `json:"fingerprint,omitempty"`
	AppliedRevision         string            `json:"applied_revision,omitempty"`
	AppliedFingerprint      string            `json:"applied_fingerprint,omitempty"`
	DiscoveryNodes          []string          `json:"discovery_nodes,omitempty"`
	ServiceDir              string            `json:"service_dir,omitempty"`
	RusticScope
	ServiceDirs           []string                       `json:"service_dirs,omitempty"`
	ExcludedServiceDir    string                         `json:"excluded_service_dir,omitempty"`
	DataNames             []string                       `json:"data_names,omitempty"`
	ImageNames            []string                       `json:"image_names,omitempty"`
	ImageCheckBatchID     string                         `json:"image_check_batch_id,omitempty"`
	SemverAllow           []string                       `json:"semver_allow,omitempty"`
	ForgeCandidates       map[string][]string            `json:"forge_candidates,omitempty"`
	ForgeCandidateSources map[string]map[string][]string `json:"forge_candidate_sources,omitempty"`
	FullRebuild           bool                           `json:"full_rebuild,omitempty"`
	SourceNodeID          string                         `json:"source_node_id,omitempty"`
	TargetNodeID          string                         `json:"target_node_id,omitempty"`
	Restore               *backup.RestorePlan            `json:"restore,omitempty"`
	RestoreItems          []RestoreItem                  `json:"restore_items,omitempty"`
	ComposeRecreateMode   string                         `json:"compose_recreate_mode,omitempty"`
	CaddyReloadDir        string                         `json:"caddy_reload_dir,omitempty"`
	SkipDNS               bool                           `json:"skip_dns,omitempty"`
	TunnelTargetNodes     []string                       `json:"tunnel_target_nodes,omitempty"`
	UpdateBackup          bool                           `json:"update_backup,omitempty"`
	UpdateRepoEdit        bool                           `json:"update_repo_edit,omitempty"`
	Preparation           *Update                        `json:"preparation,omitempty"`
}

type DockerMutation struct {
	ID            string `json:"id,omitempty"`
	Force         bool   `json:"force,omitempty"`
	RemoveVolumes bool   `json:"remove_volumes,omitempty"`
}

type RusticScope struct {
	ServiceName string `json:"service_name,omitempty"`
	DataName    string `json:"data_name,omitempty"`
	RepoWide    bool   `json:"repo_wide,omitempty"`
}

type RestoreItem struct {
	DataName     string `json:"data_name"`
	ArtifactRef  string `json:"artifact_ref"`
	SourceTaskID string `json:"source_task_id,omitempty"`
}

type Update struct {
	BackupData    []string      `json:"backup_data,omitempty"`
	Images        []ImageUpdate `json:"images,omitempty"`
	CommitMessage string        `json:"commit_message,omitempty"`
	TargetCount   int           `json:"target_count,omitempty"`
}

type ImageUpdate struct {
	ImageName  string `json:"image_name"`
	Tag        string `json:"tag"`
	Digest     string `json:"digest,omitempty"`
	RepoBacked bool   `json:"-"`
}
