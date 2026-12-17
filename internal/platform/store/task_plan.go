package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"forgejo.alexma.top/alexma233/composia/internal/core/backup"
	"forgejo.alexma.top/alexma233/composia/internal/core/task"
)

// Decisions, discovered artifacts and migration evidence are not admission inputs.
func encodeTaskPlan(p task.Plan) (string, error) {
	if p.Restore != nil {
		restore := *p.Restore
		restore.Action, restore.Progress = "", backup.RestoreProgress{}
		p.Restore = &restore
	}
	if p.Migration != nil {
		migration := *p.Migration
		migration.Source, migration.TargetDigest = backup.MigrationEvidence{}, ""
		p.Migration, p.RestoreItems = &migration, nil
	}
	raw, err := json.Marshal(p)
	return string(raw), err
}

func saveCheckpoints(ctx context.Context, tx *sql.Tx, id string, p task.Plan) error {
	if r := p.Restore; r != nil {
		progress, err := json.Marshal(r.Progress)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO task_restore_checkpoints
            (task_id,action,phase,sequence,progress_json) VALUES(?,?,?,?,?)`, id, r.Action, r.Progress.Phase, r.Progress.Sequence, string(progress)); err != nil {
			return err
		}
	}
	if m := p.Migration; m != nil {
		source, err := json.Marshal(m.Source)
		if err != nil {
			return err
		}
		items, err := json.Marshal(p.RestoreItems)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO task_migration_checkpoints
            (task_id,source_json,target_digest,restore_items_json) VALUES(?,?,?,?)`, id, string(source), nullableString(m.TargetDigest), string(items))
		return err
	}
	return nil
}

type taskCheckpoints struct {
	preparedFingerprint, action, targetDigest, reconciledBy *string
	progress, source, items, evidence                       []byte
}

func (c taskCheckpoints) apply(a *task.Attempt) error {
	p := &a.Plan
	if c.preparedFingerprint != nil {
		p.Preparation = nil
		if *c.preparedFingerprint != "" {
			p.Fingerprint = *c.preparedFingerprint
		}
	}
	if r := p.Restore; r != nil && c.action != nil {
		r.Action = *c.action
		if c.progress != nil {
			if err := json.Unmarshal(c.progress, &r.Progress); err != nil {
				return err
			}
		}
	}
	if m := p.Migration; m != nil {
		if c.source != nil {
			if err := json.Unmarshal(c.source, &m.Source); err != nil {
				return err
			}
		}
		if c.items != nil {
			if err := json.Unmarshal(c.items, &p.RestoreItems); err != nil {
				return err
			}
		}
		if c.evidence != nil {
			if err := json.Unmarshal(c.evidence, &a.Evidence); err != nil {
				return err
			}
		}
		if c.targetDigest != nil {
			m.TargetDigest = *c.targetDigest
		}
		if c.reconciledBy != nil {
			a.ReconciledBy = *c.reconciledBy
		}
	}
	return nil
}
