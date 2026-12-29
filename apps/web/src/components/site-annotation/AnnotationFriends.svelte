<script lang="ts">
  import type { AnnotationDetail, OutgoingLink } from '@/api/site-annotation/annotation.types';
  import type { AnnotationDraft } from '@/application/site-annotation/annotation-draft';
  import { friendMessages } from '@/application/site-annotation/annotation-friends';
  import {
    annotationTime,
    linkStatusLabels,
    restorableArchivedLink,
  } from '@/application/site-annotation/annotation-view';

  import {
    buttonClass,
    fieldClass,
    inputClass,
    linkClass,
    sectionClass,
  } from './annotation.styles';
  import AnnotationComplete from './AnnotationComplete.svelte';
  import AnnotationEndpoint from './AnnotationEndpoint.svelte';
  import AnnotationLinks from './AnnotationLinks.svelte';

  let {
    draft = $bindable(),
    detail,
    allocateKey,
    onPreview,
    canAdmit,
    onAdmit,
  }: {
    draft: AnnotationDraft;
    detail: AnnotationDetail;
    allocateKey: () => number;
    canAdmit: boolean;
    onAdmit: (url: string, key: number) => void;
    onPreview: (url: string) => void;
  } = $props();

  let links = $state<AnnotationLinks>();
  export function reveal(key: number) {
    return links?.reveal(key);
  }
  const linkPage = $derived(
    draft.resources.find((resource) => resource.kind === 'LINK_PAGE')?.url ?? '',
  );
  const linkPageHref = $derived(/^https?:\/\//iu.test(linkPage.trim()) ? linkPage.trim() : null);
  const archived = $derived(detail.non_blog_reference);
  const archivedLinkPage = $derived.by(() => {
    const resources = archived?.site.resources;
    if (!Array.isArray(resources)) return '';
    const entries: readonly unknown[] = resources;
    for (const resource of entries) {
      if (
        typeof resource === 'object' &&
        resource !== null &&
        'kind' in resource &&
        resource.kind === 'LINK_PAGE' &&
        'url' in resource &&
        typeof resource.url === 'string'
      )
        return resource.url;
    }
    return '';
  });

  function updateLinkPage(event: Event & { currentTarget: HTMLInputElement }) {
    const value = event.currentTarget.value;
    const existing = draft.resources.find((resource) => resource.kind === 'LINK_PAGE');
    if (!value.trim()) {
      draft.resources = draft.resources.filter((resource) => resource.kind !== 'LINK_PAGE');
    } else if (existing) {
      existing.url = value;
    } else {
      draft.resources.push({ key: allocateKey(), kind: 'LINK_PAGE', url: value });
    }
  }

  function hostOf(value: string) {
    return URL.parse(value)?.hostname.toLowerCase().replace(/\.$/u, '') ?? '';
  }

  function hasOutgoing(link: OutgoingLink) {
    return draft.outgoing.some((row) => hostOf(row.target_url) === link.target_host);
  }

  function stageArchived(link: OutgoingLink) {
    const current = restorableArchivedLink(archived, link);
    if (!current || hasOutgoing(current)) return;
    draft.outgoing.push({
      key: allocateKey(),
      target_url: current.target_url,
      target_site: current.target_site,
      link_status: current.link_status,
    });
  }
</script>

<div class="grid min-w-0 gap-4">
  <div class={sectionClass}>
    <div class={fieldClass}>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <label for="annotation-link-page">友链页面</label>
        {#if linkPageHref}
          <div class="flex items-center gap-3">
            <button class={buttonClass} type="button" onclick={() => onPreview(linkPageHref)}>
              右窗打开
            </button>
            <a class={linkClass} href={linkPageHref} target="_blank" rel="noopener noreferrer">
              新标签页打开 ↗
            </a>
          </div>
        {/if}
      </div>
      <input
        id="annotation-link-page"
        name="annotation-link-page"
        class={inputClass}
        type="url"
        value={linkPage}
        maxlength={2048}
        placeholder="https://example.com/links"
        oninput={updateLinkPage}
      />
    </div>
  </div>

  {#key detail.revision}
    <AnnotationLinks
      bind:draft
      {allocateKey}
      bind:this={links}
      shortId={detail.short_id}
      {canAdmit}
      {onAdmit}
      {onPreview}
    />
  {/key}
  {#if archived}
    <details class={sectionClass}>
      <summary class="min-h-11 cursor-pointer py-2 text-sm font-medium sm:min-h-10">
        查看排除前的友链
      </summary>
      <div class="grid min-w-0 gap-3">
        <p class="text-sm text-fg-muted">
          <time datetime={archived.captured_at}>{annotationTime(archived.captured_at)}</time>
        </p>
        {#if archivedLinkPage}
          <p class="text-sm wrap-anywhere">
            <span class="font-medium">原友链页面</span>
            {archivedLinkPage}
          </p>
        {/if}
        {#if archived.outgoing.length}
          <h2 class="text-sm font-semibold">原出链</h2>
          <ul class="divide-y divide-line">
            {#each archived.outgoing as link (link.target_host)}
              {@const current = restorableArchivedLink(archived, link)}
              <li class="flex min-w-0 flex-wrap items-center justify-between gap-2 py-2">
                <div class="min-w-0">
                  <AnnotationEndpoint
                    site={link.target_site}
                    host={link.target_host}
                    url={link.target_url}
                  />
                  <span class="text-xs text-fg-muted">{linkStatusLabels[link.link_status]}</span>
                  {#if link.restore_blocker}<p class="text-sm text-danger-fg">
                      {friendMessages[link.restore_blocker]}
                    </p>{:else if !current}<p class="text-sm text-fg-muted">
                      未找到对应博客，请在上方搜索网址。
                    </p>{/if}
                </div>
                <button
                  class={buttonClass}
                  type="button"
                  disabled={!current || hasOutgoing(current)}
                  onclick={() => stageArchived(link)}
                >
                  {current && hasOutgoing(current)
                    ? '已在出链列表中'
                    : !current
                      ? '当前不可恢复'
                      : '加入出链草稿'}
                </button>
              </li>
            {/each}
          </ul>
        {/if}
        {#if archived.incoming.length}
          <h2 class="text-sm font-semibold">原入链</h2>
          <p class="text-sm text-fg-muted">前往来源站点标注后可恢复入链。</p>
          <ul class="divide-y divide-line">
            {#each archived.incoming as link (link.source_short_id)}
              <li class="min-w-0 py-2">
                <AnnotationEndpoint
                  site={{
                    short_id: link.source_short_id,
                    name: link.source_name,
                    url: link.source_url,
                    summary: link.source_summary,
                    blog_status: link.source_blog_status,
                  }}
                  host={link.source_url}
                  url={link.source_url}
                />
                <span class="text-xs text-fg-muted">{linkStatusLabels[link.link_status]}</span>
              </li>
            {/each}
          </ul>
        {/if}
        {#if !archived.outgoing.length && !archived.incoming.length}
          <p class="text-sm text-fg-muted">快照中没有友链。</p>
        {/if}
      </div>
    </details>
  {/if}

  <AnnotationComplete
    stage="friends"
    completed={detail.friends_annotated}
    bind:checked={draft.complete.friends}
  />
</div>
