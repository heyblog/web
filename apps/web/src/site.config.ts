import type { SiteConfig } from './site-config.types';

export const sitePaths = {
  directory: '/site',
  blog: '/blog',
  about: '/about',
  announcements: '/announcements',
  members: '/members',
  community: '/community',
} as const;

const name = 'HeyBlog';
export const blogLink = { label: '项目动态', href: sitePaths.blog };
export const communityLink = { label: '社区公约', href: sitePaths.community };
const githubOwner = 'heyblog';
const organization = `https://github.com/${githubOwner}`;
const repository = (repo: string) => ({
  label: `${githubOwner}/${repo}`,
  href: `${organization}/${repo}`,
});
const web = repository('web');
const community = repository('.github');

export const projectGithub = {
  organization,
  web,
  community,
  issues: `${web.href}/issues`,
  support: `${community.href}/blob/main/SUPPORT.md`,
  governance: `${community.href}/blob/main/GOVERNANCE.md`,
} as const;

export const siteConfig: SiteConfig = {
  name,
  title: name,
  description: '尝试发现、整理公开的个人博客站点',
  url: 'https://www.heyblog.net',
  language: 'zh-CN',
  locale: 'zh_CN',
  robots: 'index, follow',
  themeStorageKey: 'heyblog-theme',
  openGraph: {
    type: 'website',
    imagePath: '/og-default.png',
    imageAlt: `${name} 分享卡片`,
  },
  twitterCard: 'summary_large_image',
  navigation: {
    primary: [
      { label: '博客列表', href: sitePaths.directory, match: 'prefix', sort: 10 },
      { label: '友链图谱', href: '/graph', match: 'exact', sort: 12 },
      {
        label: '随机前往',
        href: '/site/go?preview=true',
        match: 'exact',
        sort: 15,
        prefetch: false,
      },
      { ...blogLink, match: 'prefix', sort: 20 },
      { label: '关于', href: sitePaths.about, match: 'exact', sort: 22 },
      { label: '公告', href: sitePaths.announcements, match: 'prefix', sort: 25 },
      { label: '成员', href: sitePaths.members, match: 'prefix', sort: 30 },
    ],
    submission: {
      primary: {
        label: '提交博客',
        href: '/site/submissions/new',
        match: 'exact',
        sort: 10,
      },
      menu: [
        { label: '更新收录信息', href: '/site/submissions/update', match: 'exact', sort: 10 },
        { label: '下架站点', href: '/site/submissions/delete', match: 'exact', sort: 20 },
        { label: '恢复上架', href: '/site/submissions/restore', match: 'exact', sort: 30 },
        { label: '查询提交进度', href: '/site/submissions/query', match: 'exact', sort: 40 },
      ],
    },
  },
  footer: {
    copyrightStartYear: 2022,
    copyrightOwner: name,
    registration: {
      label: '陇ICP备 2021003047号-6',
      href: 'https://beian.miit.gov.cn/',
      external: true,
    },
    statementLinks: [
      { label: `关于 ${name}`, href: sitePaths.about },
      { label: '免责声明', href: '/disclaimer' },
      { label: '版权声明', href: '/copyright' },
      { label: '隐私说明', href: '/privacy' },
      communityLink,
    ],
    friendLinks: [
      {
        label: '开往',
        href: 'https://www.travellings.cn/',
        icon: { src: '/icons/about/travellings.png' },
        external: true,
      },
      {
        label: '博友圈',
        href: 'https://www.boyouquan.com/',
        icon: { src: '/icons/about/boyouquan.png' },
        external: true,
      },
      {
        label: 'BlogsClub',
        href: 'https://www.blogsclub.org/',
        icon: { src: '/icons/about/blogsclub.png' },
        external: true,
      },
      {
        label: 'BlogFinder',
        href: 'https://bf.zzxworld.com/',
        icon: { src: '/icons/about/blogfinder.ico' },
        external: true,
      },
      {
        label: '中文独立博客列表',
        icon: { name: 'github' },
        href: 'https://github.com/timqian/chinese-independent-blogs',
        external: true,
      },
      {
        label: 'Ooh.Directory',
        href: 'https://ooh.directory/',
        icon: { src: '/icons/about/ooh.ico' },
        external: true,
      },
    ],
  },
};
