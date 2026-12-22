import type { SiteProfile } from '../src/api/sites/site-profile.types.ts';

export const profile: SiteProfile = {
  isIndexable: true,
  isAiOperated: true,
  metrics: { clickCount: 0, impressionCount: 0, responseCount: 0, queryCount: 0 },
  iconHash: null,
  shortId: '38FycC0ow',
  customId: 'wuke',
  name: '吾柯的数字花园',
  summary: '记录技术探索，也收藏生活中的微小发现。',
  host: 'example.com',
  homepageUrl: 'https://example.com',
  accessScope: 'ALL',
  healthStatus: null,
  lastCheckedAt: null,
  directoryStatus: 'normal',
  joinedAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-02T00:00:00Z',
  classification: {
    level1: { name: '技术', description: '' },
    level2: { name: '软件开发', description: '' },
  },
  tertiaryTags: [],
  warnings: [],
  feeds: [],
  resources: [],
  technologies: [],
};
