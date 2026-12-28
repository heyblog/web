import { ConflictError, DeploymentTimeoutError, Makers } from '@edgeone/makers-sdk';
import { z } from 'zod';

import { makersRoute } from './build.mjs';
import { checkedBundle, deploymentEnvironment, fail, requiredSetting } from './deployment-env.mjs';

const projectIdSchema = z.string().regex(/^[A-Za-z0-9_-]+$/u, 'must be a Makers project ID');
const env = deploymentEnvironment({
  MAKERS_API_TOKEN: requiredSetting,
  MAKERS_PROJECT_NAME: requiredSetting.pipe(
    z.string().regex(/^[a-z0-9-]+$/u, 'must contain only lowercase letters, digits and hyphens'),
  ),
  MAKERS_PROJECT_ID: projectIdSchema.or(z.literal('')).optional(),
});
const bundle = await checkedBundle('edgeone', env.EDGE_JWKS_URL);
const production = 'Production';
const variable = { key: 'EDGE_JWKS_URL', value: env.EDGE_JWKS_URL, env: [production] };

async function updateProject(projects, projectId) {
  const project = await projects.get({ projectId });
  if (
    project.projectId !== projectId ||
    project.name !== env.MAKERS_PROJECT_NAME ||
    project.area !== 'mainland' ||
    project.provider !== 'Upload'
  ) {
    fail('Check the Makers project ID, name, mainland area and Upload provider before updating.');
  }
  // A shared record cannot be narrowed without changing a different environment.
  const records = await projects.DescribeProjectEnvs({ projectId });
  const matches = records.filter(
    ({ key, env }) => key === variable.key && (!env?.length || env.includes(production)),
  );
  const [current] = matches;
  if (
    matches.length > 1 ||
    (current && (current.env?.length !== 1 || !Number.isSafeInteger(current.id)))
  ) {
    fail('Separate EDGE_JWKS_URL into a single Production record in Makers before deploying.');
  }
  if (current?.value !== variable.value) {
    await projects.ModifyProjectEnvs({
      projectId,
      envVars: [current ? { ...variable, id: current.id } : variable],
    });
  }
}

let stage = 'configuration';
try {
  const makers = new Makers({ region: 'china', token: env.MAKERS_API_TOKEN });
  let projectId = env.MAKERS_PROJECT_ID;
  if (projectId) {
    stage = 'project and environment check';
    await updateProject(makers.projects, projectId);
  } else {
    stage = 'project creation';
    const created = await makers.projects.create({
      name: env.MAKERS_PROJECT_NAME,
      area: 'mainland',
      provider: 'Upload',
      initialEnvVars: [variable],
    });
    projectId = projectIdSchema.parse(created.projectId);
    console.log(
      `Created a Makers project. Set MAKERS_PROJECT_ID=${projectId} before your next deployment.`,
    );
  }
  stage = 'production deployment';
  const result = await makers.deployments.deploy({
    projectId,
    env: production,
    // Include a static entry for Upload projects. Never archive the working directory.
    artifact: {
      files: {
        'index.html':
          '<!doctype html><meta name="robots" content="noindex"><title>HeyBlog Edge</title>',
        [makersRoute]: bundle,
      },
    },
    wait: true,
  });
  if (result.projectId !== projectId || result.env !== production || !result.deploymentId) {
    fail('Makers returned an unexpected deployment. Check the Production history before retrying.');
  }
  if (result.status !== 'Success') {
    fail('Makers deployment failed. Check the Production build log and environment settings.');
  }
  console.log(
    'EdgeOne Makers published to Production. Check the HTTPS domain with deploy:smoke before pairing.',
  );
} catch (error) {
  if (
    stage === 'project creation' &&
    (error instanceof ConflictError || error?.code === 'ResourceUnavailable')
  ) {
    fail(
      'Makers could not create the project. Check for a duplicate name and set MAKERS_PROJECT_ID to update a verified project.',
    );
  }
  if (error instanceof DeploymentTimeoutError) {
    fail(
      'Makers deployment is still unconfirmed after the wait timeout. Check Production before retrying.',
    );
  }
  fail(
    `Makers ${stage} could not be confirmed. Check the project, token permissions and deployment history before retrying.`,
  );
}
