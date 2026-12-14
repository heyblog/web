import {
  type DeploymentState,
  deploymentStates,
  type DeploymentStatus,
} from './deployment-status.types.ts';

function record(value: unknown): Record<string, unknown> | null {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function state(value: unknown): value is DeploymentState {
  return typeof value === 'string' && deploymentStates.includes(value as DeploymentState);
}

function timestamp(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && !Number.isNaN(Date.parse(value));
}

function optionalTimestamp(value: unknown): value is string | undefined {
  return value === undefined || timestamp(value);
}

function commit(value: unknown, allowEmpty = false): value is string {
  return (
    typeof value === 'string' &&
    value.length <= 120 &&
    !/[\s]/u.test(value) &&
    (allowEmpty || value.length > 0)
  );
}

function count(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0;
}

export function parseDeploymentStatus(payload: unknown): DeploymentStatus | null {
  const root = record(payload);
  const api = record(root?.api);
  const database = record(root?.database);
  const redis = record(root?.redis);
  const worker = record(root?.worker);
  if (
    !api ||
    !state(api.state) ||
    !commit(api.commit) ||
    !optionalTimestamp(api.built_at) ||
    !timestamp(api.started_at) ||
    !database ||
    !state(database.state) ||
    !optionalTimestamp(database.last_backup_at) ||
    !redis ||
    !state(redis.state) ||
    !worker ||
    !state(worker.state) ||
    !commit(worker.commit, worker.state !== 'healthy') ||
    !optionalTimestamp(worker.latest_heartbeat_at) ||
    !count(worker.online_count) ||
    !count(worker.known_count) ||
    typeof worker.mixed_commits !== 'boolean' ||
    typeof worker.draining !== 'boolean' ||
    worker.online_count > worker.known_count
  ) {
    return null;
  }
  return {
    api: {
      state: api.state,
      commit: api.commit,
      ...(api.built_at === undefined ? {} : { built_at: api.built_at }),
      started_at: api.started_at,
    },
    database: {
      state: database.state,
      ...(database.last_backup_at === undefined ? {} : { last_backup_at: database.last_backup_at }),
    },
    redis: { state: redis.state },
    worker: {
      state: worker.state,
      commit: worker.commit,
      ...(worker.latest_heartbeat_at === undefined
        ? {}
        : { latest_heartbeat_at: worker.latest_heartbeat_at }),
      online_count: worker.online_count,
      known_count: worker.known_count,
      mixed_commits: worker.mixed_commits,
      draining: worker.draining,
    },
  };
}
