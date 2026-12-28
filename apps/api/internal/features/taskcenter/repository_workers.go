package taskcenter

import (
	"context"
	"errors"
	"time"

	"heyblog-api/internal/platform/apperror"

	"heyblog.local/taskprotocol"

	"github.com/jackc/pgx/v5"
)

func protocolMismatch() error {
	return apperror.New(apperror.KindConflict, taskprotocol.CodeWorkerProtocolMismatch, "unsupported worker protocol")
}

func registrationLost() error {
	return apperror.New(apperror.KindConflict, taskprotocol.CodeWorkerRegistrationLost, "worker must register again")
}

func savePlatforms(ctx context.Context, tx pgx.Tx, id string, platforms []string) error {
	if platforms == nil {
		platforms = []string{}
	}
	seen := map[string]bool{}
	for _, p := range platforms {
		if (p != "CF" && p != "EO") || seen[p] {
			return conflict()
		}
		seen[p] = true
	}
	_, err := tx.Exec(ctx, `INSERT INTO runtime_cache.worker_platforms(worker_id,platforms)
		VALUES($1,$2) ON CONFLICT(worker_id) DO UPDATE SET platforms=EXCLUDED.platforms`, id, platforms)
	return err
}

func (r *Repository) Register(ctx context.Context, in taskprotocol.Instance) (taskprotocol.Worker, error) {
	var result taskprotocol.Worker
	if in.Protocol != taskprotocol.ProtocolVersion {
		return result, protocolMismatch()
	}
	if len(in.Version) < 1 || len(in.Version) > 120 {
		return result, conflict()
	}
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO operations.workers AS w(id,protocol,version,registered_at,heartbeat_at,draining)
		VALUES($1,$2,$3,$4,$4,EXISTS(SELECT FROM operations.worker_pauses WHERE worker_id=$1))
		ON CONFLICT(id) DO UPDATE SET heartbeat_at=EXCLUDED.heartbeat_at,version=EXCLUDED.version,
			registered_at=CASE WHEN EXISTS(SELECT FROM runtime_cache.worker_platforms WHERE worker_id=w.id)
				THEN w.registered_at ELSE EXCLUDED.registered_at END
		WHERE w.protocol=EXCLUDED.protocol AND (w.version=EXCLUDED.version
			OR NOT EXISTS(SELECT FROM runtime_cache.worker_platforms WHERE worker_id=w.id))
		RETURNING id::text,protocol,version,registered_at,heartbeat_at,draining`,
			in.InstanceID, in.Protocol, in.Version, r.now()).Scan(&result.InstanceID, &result.Protocol, &result.Version,
			&result.RegisteredAt, &result.HeartbeatAt, &result.Draining)
		if err != nil {
			return err
		}
		return savePlatforms(ctx, tx, in.InstanceID, in.Platforms)
	})
	result.Platforms = in.Platforms
	result.Online = err == nil
	return result, taskLookup(err)
}

func (r *Repository) worker(ctx context.Context, in taskprotocol.WorkerInput, claiming bool) error {
	if in.Protocol != taskprotocol.ProtocolVersion {
		return protocolMismatch()
	}
	var valid bool
	err := r.db.QueryRow(ctx, `SELECT p.platforms=COALESCE($5::text[],ARRAY[]::text[])
		AND heartbeat_at>$3 AND (NOT $4 OR NOT draining)
		FROM operations.workers w JOIN runtime_cache.worker_platforms p ON p.worker_id=w.id
		WHERE w.id=$1 AND protocol=$2`,
		in.InstanceID, in.Protocol, r.now().Add(-time.Minute), claiming, in.Platforms).Scan(&valid)
	if noRows(err) {
		return registrationLost()
	}
	if err != nil {
		return err
	}
	if !valid {
		return conflict()
	}
	return nil
}

func (r *Repository) WorkerHeartbeat(ctx context.Context, in taskprotocol.WorkerInput) (taskprotocol.Worker, error) {
	if in.Protocol != taskprotocol.ProtocolVersion {
		return taskprotocol.Worker{}, protocolMismatch()
	}
	var item taskprotocol.Worker
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE operations.workers SET heartbeat_at=$3 WHERE id=$1 AND protocol=$2
			AND EXISTS(SELECT FROM runtime_cache.worker_platforms WHERE worker_id=$1)
			RETURNING id::text,protocol,version,registered_at,heartbeat_at,draining`, in.InstanceID, in.Protocol, r.now()).
			Scan(&item.InstanceID, &item.Protocol, &item.Version, &item.RegisteredAt, &item.HeartbeatAt, &item.Draining)
		if noRows(err) {
			return registrationLost()
		}
		if err != nil {
			return err
		}
		if err := taskLock(ctx, tx); err != nil {
			return err
		}
		if err := savePlatforms(ctx, tx, in.InstanceID, in.Platforms); err != nil {
			return err
		}
		return r.sweep(ctx, tx)
	})
	item.Platforms = in.Platforms
	item.Online = err == nil
	return item, err
}

func (r *Repository) Workers(ctx context.Context) ([]taskprotocol.Worker, error) {
	rows, err := r.db.Query(ctx, `SELECT w.id::text,w.protocol,w.version,w.registered_at,w.heartbeat_at,w.draining,p.platforms,
		(SELECT count(*) FROM operations.targets t WHERE t.worker_id=w.id AND t.state='running' AND lease_until>$1)
		FROM operations.workers w LEFT JOIN runtime_cache.worker_platforms p ON p.worker_id=w.id ORDER BY heartbeat_at DESC LIMIT 100`, r.now())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []taskprotocol.Worker{}
	for rows.Next() {
		var item taskprotocol.Worker
		if err := rows.Scan(&item.InstanceID, &item.Protocol, &item.Version, &item.RegisteredAt, &item.HeartbeatAt, &item.Draining, &item.Platforms, &item.Active); err != nil {
			return nil, err
		}
		item.Online = item.Protocol == taskprotocol.ProtocolVersion && item.Platforms != nil && item.HeartbeatAt.After(r.now().Add(-time.Minute))
		if item.Platforms == nil {
			item.Platforms = []string{}
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *Repository) Drain(ctx context.Context, actor Actor, id string, draining bool) error {
	if !actor.System {
		return adminRequired()
	}
	return r.transaction(ctx, func(tx pgx.Tx) error {
		if err := requireUpdated(tx.Exec(ctx, `UPDATE operations.workers SET draining=$2 WHERE id=$1`, id, draining)); err != nil {
			return err
		}
		action := "worker_resumed"
		statement := `DELETE FROM operations.worker_pauses WHERE worker_id=$1`
		if draining {
			action = "worker_draining"
			statement = `INSERT INTO operations.worker_pauses(worker_id) VALUES($1) ON CONFLICT DO NOTHING`
		}
		if _, err := tx.Exec(ctx, statement, id); err != nil {
			return err
		}
		return recordEvent(ctx, tx, taskEvent{Actor: actor.ID, Entity: id, Action: action})
	})
}

func (r *Repository) Heartbeat(ctx context.Context, id string, fence taskprotocol.Fence) (string, error) {
	var state string
	err := r.transaction(ctx, func(tx pgx.Tx) error {
		if err := r.scoped(tx).worker(ctx, fence.WorkerInput, false); err != nil {
			return err
		}
		if err := taskLock(ctx, tx); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT r.state FROM operations.targets t JOIN operations.runs r ON r.id=t.run_id
			WHERE t.id=$1 AND t.worker_id=$2 AND t.lease_token=$3 AND t.state='running'
			AND t.lease_until>$4 FOR UPDATE OF t,r`, id, fence.InstanceID, fence.Token, r.now()).Scan(&state)
		if err != nil {
			return taskLookup(err)
		}
		if state != "running" && state != "pausing" && state != "cancelling" {
			return conflict()
		}
		if state == "cancelling" {
			return nil
		}
		return requireUpdated(tx.Exec(ctx, `UPDATE operations.targets SET lease_until=$2 WHERE id=$1`, id, r.now().Add(120*time.Second)))
	})
	return state, err
}

var errStaleTarget = errors.New("target identity is no longer valid")
