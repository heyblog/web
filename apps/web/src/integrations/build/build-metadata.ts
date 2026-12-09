import { execFileSync } from 'node:child_process';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { AstroIntegration } from 'astro';

export type BuildMetadata = {
  readonly component: string;
  readonly version: string;
  readonly pullRequest: {
    readonly number: number;
    readonly url: string;
  } | null;
  readonly ref: string;
  readonly commit: string;
  readonly shortCommit: string;
  readonly commitTime: string;
  readonly commitUrl: string;
  readonly buildTime: string;
};

type BuildMetadataOptions = {
  readonly environment: Readonly<Record<string, string | undefined>>;
  readonly now: Date;
  readonly runGit: (args: readonly string[]) => string;
  readonly warn?: (message: string) => void;
};

const component = 'heyblog-web';
const versionPattern = /^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/;
const commitPattern = /^[0-9a-f]{7,64}$/i;
const githubSegmentPattern = /^[A-Za-z0-9_.-]+$/;
const unknown = 'unknown';

export class ProjectVersionError extends Error {
  readonly name = 'ProjectVersionError';
}

export class PullRequestNumberError extends Error {
  readonly name = 'PullRequestNumberError';
}

function readProjectVersion(value: string | undefined): string {
  const version = nonEmpty(value);

  if (!versionPattern.test(version)) {
    throw new ProjectVersionError('WEB_BUILD_VERSION must use strict X.Y.Z format.');
  }

  const safeComponents = version
    .split('.')
    .map(Number)
    .every((value) => Number.isSafeInteger(value));

  if (!safeComponents) {
    throw new ProjectVersionError(
      'Every WEB_BUILD_VERSION component must be a JavaScript-safe integer.',
    );
  }

  return version;
}

function nonEmpty(value: string | undefined): string {
  return value?.trim() || '';
}

function readPullRequestNumber(value: string | undefined): number | null {
  const pullRequest = nonEmpty(value);

  if (!pullRequest) {
    return null;
  }

  if (!/^[1-9]\d*$/.test(pullRequest)) {
    throw new PullRequestNumberError(
      'WEB_BUILD_PULL_REQUEST must be a positive integer when provided.',
    );
  }

  const number = Number(pullRequest);

  if (!Number.isSafeInteger(number)) {
    throw new PullRequestNumberError('WEB_BUILD_PULL_REQUEST must be a safe integer.');
  }

  return number;
}

function isoTimestamp(value: string): string {
  if (!value) {
    return '';
  }

  const timestamp = new Date(value);

  return Number.isNaN(timestamp.getTime()) ? '' : timestamp.toISOString();
}

function githubRepositoryUrl(repositoryUrl: string): string {
  const normalizedUrl = repositoryUrl
    .trim()
    .replace(/\/$/, '')
    .replace(/\.git$/, '');
  const prefixes = ['https://github.com/', 'git@github.com:', 'ssh://git@github.com/'] as const;
  const prefix = prefixes.find((candidate) => normalizedUrl.startsWith(candidate));

  if (!prefix) {
    return '';
  }

  const repositoryPath = normalizedUrl.slice(prefix.length);
  const segments = repositoryPath.split('/');
  const owner = segments[0];
  const repository = segments[1];

  if (
    segments.length !== 2 ||
    !owner ||
    !repository ||
    !githubSegmentPattern.test(owner) ||
    !githubSegmentPattern.test(repository)
  ) {
    return '';
  }

  return `https://github.com/${owner}/${repository}`;
}

export function githubCommitUrl(repositoryUrl: string, commit: string): string {
  const baseUrl = githubRepositoryUrl(repositoryUrl);

  return baseUrl && commitPattern.test(commit) ? `${baseUrl}/commit/${commit}` : '';
}

export function githubPullRequestUrl(repositoryUrl: string, pullRequest: number): string {
  const baseUrl = githubRepositoryUrl(repositoryUrl);

  return baseUrl && Number.isSafeInteger(pullRequest) && pullRequest > 0
    ? `${baseUrl}/pull/${pullRequest}`
    : '';
}

export function resolveBuildMetadata({
  environment,
  now,
  runGit,
  warn,
}: BuildMetadataOptions): BuildMetadata {
  let warnedAboutGit = false;
  const gitValue = (args: readonly string[]): string => {
    try {
      return runGit(args).trim();
    } catch (error) {
      if (!warnedAboutGit) {
        warnedAboutGit = true;
        warn?.('Git metadata is unavailable; using build metadata fallbacks.');
      }

      if (error instanceof Error) {
        return '';
      }

      throw error;
    }
  };
  const explicitCommit = nonEmpty(environment.WEB_BUILD_COMMIT);
  const commit = explicitCommit || gitValue(['rev-parse', 'HEAD']) || unknown;
  const ref =
    nonEmpty(environment.WEB_BUILD_REF) ||
    gitValue(['rev-parse', '--abbrev-ref', 'HEAD']) ||
    unknown;
  const explicitCommitTime = nonEmpty(environment.WEB_BUILD_COMMIT_TIME);
  const commitTime = isoTimestamp(
    explicitCommitTime || gitValue(['log', '-1', '--pretty=format:%cI']),
  );
  const repositoryUrl =
    nonEmpty(environment.WEB_BUILD_REPOSITORY_URL) ||
    gitValue(['config', '--get', 'remote.origin.url']);
  const pullRequestNumber = readPullRequestNumber(environment.WEB_BUILD_PULL_REQUEST);
  const explicitBuildTime = isoTimestamp(nonEmpty(environment.WEB_BUILD_TIME));

  return {
    component,
    version: readProjectVersion(environment.WEB_BUILD_VERSION),
    pullRequest:
      pullRequestNumber === null
        ? null
        : {
            number: pullRequestNumber,
            url: githubPullRequestUrl(repositoryUrl, pullRequestNumber),
          },
    ref,
    commit,
    shortCommit: commit === unknown ? unknown : commit.slice(0, 9),
    commitTime,
    commitUrl: githubCommitUrl(repositoryUrl, commit),
    buildTime: explicitBuildTime || now.toISOString(),
  };
}

const integrationDirectory = dirname(fileURLToPath(import.meta.url));
const repositoryRoot = resolve(integrationDirectory, '../../../../..');

const runRepositoryGit = (args: readonly string[]): string =>
  execFileSync('git', args, {
    cwd: repositoryRoot,
    encoding: 'utf8',
    stdio: ['ignore', 'pipe', 'pipe'],
  }).trim();

export function buildMetadataIntegration(): AstroIntegration {
  return {
    name: 'heyblog-build-metadata',
    hooks: {
      'astro:config:setup': ({ logger, updateConfig }) => {
        const metadata = resolveBuildMetadata({
          environment: process.env,
          now: new Date(),
          runGit: runRepositoryGit,
          warn: (message) => logger.warn(message),
        });

        updateConfig({
          vite: {
            define: {
              __HEYBLOG_BUILD_METADATA__: JSON.stringify(metadata),
            },
          },
        });
      },
    },
  };
}
