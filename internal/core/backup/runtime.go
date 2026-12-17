package backup

type RuntimeConfig struct {
	Rustic *RusticConfig `json:"rustic,omitempty"`
	Items  []RuntimeItem `json:"items"`
}

const (
	ModeBackupConfig = "backup_config"
	ModeDataOnly     = "data_only"
	ActionApply      = "apply"
	ActionConfirm    = "confirm"
	ActionRollback   = "rollback"
	ActionImport     = "import"
	ActionMigration  = "migration"
	TargetStaged     = "staged"
	PhaseStaging     = "staging"
	PhaseCutover     = "cutover"
	PhaseSwitched    = "switched"
	PhaseRollingBack = "rolling_back"
	PhaseRecovered   = "recovered"
	PhaseCleaning    = "cleaning"
)

// The task revision is the configuration selected for the result, not necessarily the source.
type RestorePlan struct {
	Mode                string          `json:"mode"`
	Action              string          `json:"action,omitempty"`
	BackupIDs           []string        `json:"backup_ids,omitempty"`
	SourceRevision      string          `json:"source_revision,omitempty"`
	SourceFingerprint   string          `json:"source_fingerprint,omitempty"`
	SourceNodeID        string          `json:"source_node_id,omitempty"`
	PreviousRevision    string          `json:"previous_revision,omitempty"`
	PreviousFingerprint string          `json:"previous_fingerprint,omitempty"`
	Includes            []string        `json:"includes,omitempty"`
	Progress            RestoreProgress `json:"progress,omitzero"`
}

// Decisions are checkpoint-specific; starting cleanup makes the selected outcome irreversible.
func (p RestorePlan) Decisions() []string {
	switch p.Action {
	case ActionApply, ActionConfirm, ActionRollback:
	default:
		return nil
	}
	switch p.Progress.Phase {
	case PhaseSwitched:
		return []string{ActionRollback, ActionConfirm}
	case PhaseCutover, PhaseRollingBack, PhaseRecovered:
		return []string{ActionRollback}
	case PhaseCleaning:
		if p.Action == ActionConfirm || p.Action == ActionRollback {
			return []string{p.Action}
		}
	}
	return nil
}

type RestoreProgress struct {
	Sequence        uint32            `json:"sequence"`
	Phase           string            `json:"phase"`
	WasRunning      bool              `json:"was_running"`
	Targets         map[string]string `json:"targets,omitempty"`
	RollbackRefs    map[string]string `json:"rollback_refs,omitempty"`
	ExistingVolumes []string          `json:"existing_volumes,omitempty"`
}

type RestoreConfig struct {
	Plan   *RestorePlan  `json:"plan,omitempty"`
	Rustic *RusticConfig `json:"rustic,omitempty"`
	Items  []RestoreItem `json:"items"`
}

type RusticConfig struct {
	ServiceName    string `json:"service_name"`
	ServiceDir     string `json:"service_dir"`
	ComposeService string `json:"compose_service"`
	Profile        string `json:"profile,omitempty"`
	DataProtectDir string `json:"data_protect_dir,omitempty"`
	NodeID         string `json:"node_id"`
}

type RuntimeItem struct {
	RestartBlocked bool     `json:"restart_blocked,omitempty"`
	Name           string   `json:"name"`
	Strategy       string   `json:"strategy"`
	Service        string   `json:"service,omitempty"`
	User           string   `json:"user,omitempty"`
	Include        []string `json:"include,omitempty"`
	Provider       string   `json:"provider"`
	Tags           []string `json:"tags,omitempty"`
}

type RestoreItem struct {
	Name        string   `json:"name"`
	Strategy    string   `json:"strategy"`
	Service     string   `json:"service,omitempty"`
	User        string   `json:"user,omitempty"`
	Include     []string `json:"include,omitempty"`
	Provider    string   `json:"provider"`
	ArtifactRef string   `json:"artifact_ref"`
}

// The target manifest is rendered against the pinned revision, not a speculative Git commit.
type Migration struct {
	VerifyReady         bool              `json:"verify_ready,omitempty"`
	Resume              bool              `json:"resume,omitempty"`
	Step                string            `json:"step,omitempty"`
	FinalNodes          []string          `json:"final_nodes,omitempty"`
	PreviousRevision    string            `json:"previous_revision,omitempty"`
	PreviousFingerprint string            `json:"previous_fingerprint,omitempty"`
	Items               []RestoreItem     `json:"items,omitempty"`
	Source              MigrationEvidence `json:"source,omitzero"`
	TargetDigest        string            `json:"target_digest,omitempty"`
}

type MigrationEvidence struct {
	WasRunning   bool              `json:"was_running"`
	RepositoryID string            `json:"repository_id,omitempty"`
	VolumeBytes  map[string]uint64 `json:"volume_bytes,omitempty"`
	Digest       string            `json:"digest,omitempty"`
}
