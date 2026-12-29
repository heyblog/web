import type {
  AnnotationFriendSite,
  FriendIssue,
  FriendReason,
  FriendTargets,
} from '../../api/site-annotation/annotation.types.ts';

import type { AnnotationDraft } from './annotation-draft.ts';

export const friendMessages = {
  self: '不能将当前站点添加为友链。',
  duplicate: '该域名已在友链列表中。',
  non_blog: '已标为非博客，无法添加。',
  hybrid: '已标为混合站点，无法添加。',
  unreviewed: '站点未分类，请先完成快速标注。',
  url_invalid: '网址已失效，无法添加。',
  pending_delete: '删除申请审核中，无法新增或恢复友链。',
  removed: '站点已下架，请先恢复收录。',
  redirected: '站点已重定向，请选择迁移后的站点。',
  invalid_url: '请填写有效的主页地址，不含端口、查询参数或片段。',
  target_changed: '站点状态已变化，请重新选择。',
} satisfies Record<FriendReason, string>;

export function friendHost(value: string) {
  const url = URL.parse(value.trim());
  return url && ['https:', 'http:'].includes(url.protocol)
    ? url.hostname.toLowerCase().replace(/\.$/u, '')
    : '';
}

export type FriendChoice = {
  kind: 'admit' | 'external' | 'site';
  label: string;
  url: string;
  site?: AnnotationFriendSite;
  disabled?: string;
};

export function friendChoices(
  results: FriendTargets,
  draft: AnnotationDraft,
  editing: number | null,
  canAdmit: boolean,
): FriendChoice[] {
  const taken = new Set(
    draft.outgoing.filter((row) => row.key !== editing).map((row) => friendHost(row.target_url)),
  );
  const source = friendHost(draft.url);
  function unavailable(url: string) {
    const host = friendHost(url);
    if (!host) return friendMessages.invalid_url;
    if (host === source) return friendMessages.self;
    if (taken.has(host)) return friendMessages.duplicate;
    return undefined;
  }
  const choices: FriendChoice[] = [];
  const url = results.external_url;
  if (url) {
    const disabled = unavailable(url);
    choices.push(
      {
        kind: 'admit',
        url,
        label: '收录并添加',
        disabled:
          disabled ??
          (results.pending_create
            ? '收录申请审核中，请勿重复收录。'
            : !canAdmit
              ? '请先保存博客分类并加载收录选项。'
              : undefined),
      },
      { kind: 'external', url, label: '仅记录外部友链', disabled },
    );
  }
  for (const site of results.items) {
    choices.push({
      kind: 'site',
      label: site.name,
      url: site.url,
      site,
      disabled: site.blocker ? friendMessages[site.blocker] : unavailable(site.url),
    });
  }
  return choices;
}

export function attachFriendIssues(draft: AnnotationDraft, issues: readonly FriendIssue[]) {
  for (const issue of issues) {
    const row = draft.outgoing[issue.index];
    if (row) row.issue = issue.reason;
  }
  return draft.outgoing.find((row) => row.issue)?.key;
}

export function stageFriend(
  draft: AnnotationDraft,
  key: number,
  url: string,
  site?: AnnotationFriendSite,
) {
  const index = draft.outgoing.findIndex((row) => row.key === key);
  const row = {
    key,
    target_url: url,
    target_site: site ?? null,
    link_status: draft.outgoing[index]?.link_status ?? 'ACTIVE',
  };
  if (index < 0) draft.outgoing.unshift(row);
  else draft.outgoing[index] = row;
}
