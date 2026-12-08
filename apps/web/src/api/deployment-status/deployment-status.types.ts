export const deploymentStates = ['healthy', 'degraded', 'unavailable'] as const;
export type DeploymentState = (typeof deploymentStates)[number];

export interface DeploymentStatus {
  readonly api: {
    readonly state: DeploymentState;
    readonly commit: string;
    readonly built_at?: string;
    readonly started_at: string;
  };
  readonly database: {
    readonly state: DeploymentState;
    readonly migration_version: number;
  };
  readonly redis: { readonly state: DeploymentState };
  readonly worker: {
    readonly state: DeploymentState;
    readonly commit: string;
    readonly latest_heartbeat_at?: string;
    readonly online_count: number;
    readonly known_count: number;
    readonly mixed_commits: boolean;
    readonly draining: boolean;
  };
}
