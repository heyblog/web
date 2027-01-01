import { blogLink, communityLink, projectGithub, siteConfig, sitePaths } from './site.config.ts';
import type { FriendLink, SiteLink } from './site-config.types.ts';

export type AboutText = readonly (string | SiteLink)[];

const { name, navigation } = siteConfig;

interface FeatureItem {
  readonly title: string;
  readonly description: string;
  readonly icon: 'notebook' | 'compass' | 'network' | 'shield';
}

const features: readonly FeatureItem[] = [
  {
    title: '公开资料整理',
    description: '整理博客名称、网址、简介、分类与订阅源等公开站点资料，建立清晰一致的目录信息。',
    icon: 'notebook',
  },
  {
    title: '目录检索与探索',
    description:
      '提供目录浏览、关键词检索、分类筛选、随机前往与站点详情展示，降低发现个人博客的门槛。',
    icon: 'compass',
  },
  {
    title: '智能的爬虫与博客区分策略',
    description:
      '依托长期持续迭代的智能爬虫系统与博客分类模型，自动识别并区分独立博客与普通站点，从公开页面与友链中高效发现高质量个人博客。',
    icon: 'network',
  },
  {
    title: '状态核验与维护',
    description:
      '检查站点、订阅源、站点地图与友链页面的公开可访问状态，并提供收录标准、资料维护与下架入口。',
    icon: 'shield',
  },
];

interface TimelineEvent {
  readonly date: string;
  readonly title: string;
  readonly detail: string;
  readonly highlight?: boolean;
}

const zhblogsTimelineEvents: readonly TimelineEvent[] = [
  {
    date: '2022-02-26',
    title: '集博栈（zhblogs）成立',
    detail:
      '面向中文个人独立博客的目录与导航的集博栈项目正式成立，长期整理与展示个人独立博客站点。',
  },
];

const legacyHeyblogTimelineEvents: readonly TimelineEvent[] = [
  {
    date: '2026-02-28',
    title: '原 HeyBlog 成立',
    detail: '想找到互联网上所有博客的 HeyBlog 项目正式成立。',
  },
  {
    date: '2026-04-18',
    title: '原 HeyBlog 首次部署上线',
    detail: '原 HeyBlog 项目一期版本部署上线，陆续推出博客网络关系可视化、站点详情、随机漫游。',
  },
];

const mergedTimelineEvents: readonly TimelineEvent[] = [
  {
    date: '2026-06-14',
    title: '原 HeyBlog 与集博栈达成合并',
    detail: '原 HeyBlog 与集博栈（zhblogs）项目正式合并并保留 HeyBlog 名称。',
    highlight: true,
  },
];

const socialLinks: readonly {
  readonly name: string;
  readonly description: string;
  readonly href: string;
  readonly icon: FriendLink['icon'] | { name: 'bilibili' | 'planet' };
}[] = [
  {
    name: 'GitHub',
    description: '开源仓库与组织主页',
    href: projectGithub.organization,
    icon: { name: 'github' },
  },
  {
    name: '小红书',
    description: '日常动态与博客推荐',
    href: 'https://www.xiaohongshu.com/user/profile/6ae8b0760000000005006404',
    icon: { src: '/icons/about/xiaohongshu.ico' },
  },
  {
    name: 'Bilibili',
    description: '视频内容与项目分享',
    href: 'https://space.bilibili.com/3747575565913041',
    icon: { name: 'bilibili' },
  },
  {
    name: '小宇宙',
    description: '播客节目与深度对谈',
    href: 'https://www.xiaoyuzhoufm.com/podcast/6ae8b2d891a2fe79a21e3915?s=eyJ1IjoiNmFlOGIxOGY1MzcwYWQxMjBkMmMyMDc1In0%3D',
    icon: { name: 'planet' },
  },
];

const communityChannels: readonly {
  readonly name: string;
  readonly value: string;
  readonly note: string;
  readonly icon: 'wechat' | 'qq';
}[] = [
  {
    name: '微信',
    value: 'cyberghostlife',
    note: '个人账号',
    icon: 'wechat',
  },
  {
    name: 'QQ 群聊',
    value: '399523190',
    note: '社区交流群',
    icon: 'qq',
  },
];

export const aboutConfig = {
  title: '项目介绍',
  heading: '连接个人独立博客的发现与导航',
  description: `${name} 是面向个人独立博客的发现与导航项目。让我们在高效冰冷的 AI 时代维持更加张扬温暖的内心世界与人际关系。`,
  browse: { label: '浏览博客列表', href: sitePaths.directory },
  submit: { label: '提交你的博客', href: navigation.submission.primary.href },
  features,
  timeline: {
    origins: [
      { label: '集博栈（zhblogs）', events: zhblogsTimelineEvents },
      { label: '原 HeyBlog', events: legacyHeyblogTimelineEvents },
    ],
    merged: mergedTimelineEvents,
    mergerBlogId: '2026081201',
    personnelBlogId: '2026081202',
    introduction(merger: SiteLink & { date: Date }, personnel: SiteLink): AboutText {
      const date = merger.date;
      const published = `${date.getUTCFullYear()} 年 ${date.getUTCMonth() + 1} 月 ${date.getUTCDate()} 日`;
      return [
        `${name} 始于“以博客为节点、友链为边”构建公开博客关系图的想法。2026 年 6 月，原 HeyBlog 与集博栈（zhblogs）达成合并共识并启动重构，并于 ${published}正式公告合并（详见`,
        merger,
        '与',
        personnel,
        `），统一以 ${name} 名称持续演进，更多进展见`,
        blogLink,
        '。',
      ];
    },
  },
  sources: [
    ['博客站长或用户通过', navigation.submission.primary, '功能提供的资料。'],
    ['允许在合理范围内使用的公开博客目录。'],
    ['已收录博客主动公开的友情链接及其指向的公开页面。'],
    ['项目为核验和完善目录而进行的人工检查。'],
  ] satisfies AboutText[],
  policies: [
    '关于数据来源、使用边界及站点退出方式，请参阅',
    { label: '数据使用与下架声明', href: '/data-use' },
    '与',
    { label: '爬虫与网站检测协议', href: '/crawler' },
    '。',
  ],
  members: [
    `${name} 由经确认加入的项目组成员共同维护，同时致谢合并前的历史贡献者与 GitHub 开源社区的持续参与；完整名单与治理立场说明见`,
    { label: '成员与贡献者页面', href: sitePaths.members },
    '。',
  ],
  contribution: [
    `${name} 欢迎围绕博客目录、项目文档、程序实现与社区协作的开源贡献，参与前可先阅读`,
    communityLink,
    '与',
    { label: '参与贡献指南', href: '/contribute' },
    '。',
  ],
  repositories: [
    '文档、静态数据及组织公共配置托管于',
    { ...projectGithub.community, external: true },
    '；网站程序、页面渲染和相关服务托管于',
    { ...projectGithub.web, external: true },
    '。',
  ],
  roadmap: [
    '项目的长期规划与近期建设重点仍在持续整理中，最新动态与版本变更可关注',
    { label: '官方公告', href: sitePaths.announcements },
    '与',
    blogLink,
    '。',
  ],
  socialLinks,
  communityChannels,
  feedback: [
    {
      icon: 'github',
      title: '公开开发与功能建议',
      description: `普通 Bug、功能建议和其他可公开讨论的开发问题，请提交到对应仓库的 Issue；网站程序、页面渲染或接口问题可提交到 ${projectGithub.web.label} Issues。`,
      label: `前往 ${projectGithub.web.label} Issues`,
      href: projectGithub.issues,
    },
    {
      icon: 'mail',
      title: '纠错、下架与非公开事项',
      description:
        '目录资料纠错、下架、停止抓取、隐私、版权、社区举报、安全漏洞及其他不宜公开的事项，请按支持与反馈说明通过对应入口或项目邮箱办理。发送邮件时请提供相关页面或站点地址、问题说明、必要依据和希望采取的处理方式，请勿发送密码、密钥、完整身份证件或与事项无关的隐私信息。',
      label: '查看支持与反馈说明',
      href: projectGithub.support,
    },
  ],
} as const;
