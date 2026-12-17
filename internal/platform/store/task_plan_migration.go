package store

// Keep rowids: a later admission supersedes an earlier one even when their timestamps tie.
var taskPlanMigration = sqliteMigration{
	version: 22,
	statements: []string{
		`ALTER TABLE service_instances DROP COLUMN pending_deploy_revision`,
		`ALTER TABLE tasks ADD COLUMN service_dir TEXT`,
		`ALTER TABLE tasks ADD COLUMN fingerprint TEXT`,
		`ALTER TABLE tasks ADD COLUMN rustic_infra INTEGER NOT NULL DEFAULT 0 CHECK (rustic_infra IN (0,1))`,
		`ALTER TABLE tasks ADD COLUMN stop_project TEXT`,
		`ALTER TABLE tasks ADD COLUMN source_node_id TEXT`,
		`ALTER TABLE tasks ADD COLUMN target_node_id TEXT`,
		`ALTER TABLE tasks ADD COLUMN image_check_batch_id TEXT`,
		`ALTER TABLE tasks ADD COLUMN prepared_fingerprint TEXT`,
		`ALTER TABLE tasks ADD COLUMN docker_project TEXT`,
		`CREATE TABLE task_restore_checkpoints (
			task_id TEXT PRIMARY KEY REFERENCES tasks(task_id), action TEXT NOT NULL,
			phase TEXT NOT NULL, sequence INTEGER NOT NULL CHECK (sequence BETWEEN 0 AND 4294967295),
			progress_json TEXT CHECK (json_valid(progress_json)), mutation_id TEXT, actor TEXT, restore_result TEXT
		)`,
		`CREATE TABLE task_migration_checkpoints (
			task_id TEXT PRIMARY KEY REFERENCES tasks(task_id),
			source_json TEXT CHECK (json_valid(source_json)), target_digest TEXT,
			restore_items_json TEXT CHECK (json_valid(restore_items_json)),
			evidence_json TEXT CHECK (json_valid(evidence_json)), reconciled_by TEXT, reconciled_at TEXT
		)`,
		`INSERT INTO task_restore_checkpoints(task_id,action,phase,sequence,progress_json,mutation_id,actor,restore_result)
			SELECT task_id, COALESCE(params_json->>'$.restore.action',''), COALESCE(params_json->>'$.restore.progress.phase',''),
				COALESCE(params_json->>'$.restore.progress.sequence',0), params_json->'$.restore.progress',
				params_json->>'restore_mutation_id', params_json->>'restore_actor', params_json->>'restore_result'
			FROM tasks WHERE json_type(params_json,'$.restore')='object'`,
		`INSERT INTO task_migration_checkpoints(task_id,source_json,target_digest,restore_items_json,evidence_json,reconciled_by,reconciled_at)
			SELECT task_id, params_json->'$.migration.source', params_json->>'$.migration.target_digest',
				params_json->'restore_items', params_json->'migration_evidence', params_json->>'reconciled_by', params_json->>'reconciled_at'
			FROM tasks WHERE json_type(params_json,'$.migration')='object'`,
		`UPDATE tasks SET service_dir=params_json->>'service_dir', fingerprint=params_json->>'fingerprint',
			rustic_infra=COALESCE(params_json->>'rustic_infra',0), stop_project=params_json->>'stop_project',
			source_node_id=params_json->>'source_node_id', target_node_id=params_json->>'target_node_id',
			image_check_batch_id=params_json->>'image_check_batch_id', docker_project=params_json->>'docker_project'
			WHERE params_json IS NOT NULL`,
		`UPDATE tasks SET params_json=json_remove(params_json,'$.restore.action','$.restore.progress',
			'$.restore_mutation_id','$.restore_actor','$.restore_result')
			WHERE task_id IN (SELECT task_id FROM task_restore_checkpoints)`,
		`UPDATE tasks SET params_json=json_remove(params_json,'$.migration.source','$.migration.target_digest',
			'$.restore_items','$.migration_evidence','$.reconciled_by','$.reconciled_at')
			WHERE task_id IN (SELECT task_id FROM task_migration_checkpoints)`,
		`UPDATE tasks SET params_json=json_remove(params_json,'$.docker_project') WHERE docker_project IS NOT NULL`,
		`ALTER TABLE tasks RENAME COLUMN params_json TO plan_json`,
		`CREATE INDEX tasks_image_batch ON tasks(service_name,image_check_batch_id,node_id,operation_round DESC,created_at DESC)
			WHERE type='image_check'`,
		`CREATE INDEX tasks_image_history ON tasks(service_name,node_id) WHERE type='image_check'`,
		`CREATE INDEX tasks_active_project ON tasks(stop_project,node_id) WHERE status IN ('pending','running')`,
		`CREATE INDEX tasks_container_project ON tasks(node_id,docker_project) WHERE type IN ('docker_start','docker_restart')`,
		`CREATE TRIGGER tasks_immutable_plan BEFORE UPDATE OF plan_json,service_dir,fingerprint,rustic_infra,
			stop_project,source_node_id,target_node_id,image_check_batch_id ON tasks
			BEGIN SELECT RAISE(ABORT, 'task plan is immutable'); END`,
	},
}
