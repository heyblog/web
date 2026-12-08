<script lang="ts">
  import { IconPlus, IconTrash } from '@tabler/icons-svelte';

  import { feedFormats } from '@/api/site-submission/site-submission.types';
  import {
    addFeed,
    ensureDefaultFeed,
    type FeedDraft,
    removeFeed,
    setDefaultFeed,
  } from '@/application/site-submission/site-submission.browser';
  import { validateAuxiliaryURLs } from '@/application/site-submission/site-submission.validation';
  interface Props {
    url: string;
    feeds: FeedDraft[];
    sitemap: string;
    linkPage?: string;
    annotation?: boolean;
  }
  let {
    url,
    feeds = $bindable(),
    sitemap = $bindable(),
    linkPage = $bindable(''),
    annotation = false,
  }: Props = $props();
  const form = {
    get feeds() {
      return feeds;
    },
    set feeds(value) {
      feeds = value;
    },
  };
  const urlValidation = $derived(
    validateAuxiliaryURLs({ url, feeds, sitemap, linkPage }, annotation),
  );
  const inputClass =
    'min-h-11 min-w-0 rounded-md border border-line-strong bg-surface px-3 sm:min-h-10';

  function setEnabled(feed: FeedDraft, enabled: boolean): void {
    feed.isEnabled = enabled;
    if (!enabled) feed.isDefault = false;
    ensureDefaultFeed(feeds);
  }
</script>

<section class="grid min-w-0 gap-4" data-field-group="feeds">
  <header class="grid min-w-0 gap-2">
    <div class="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <h2 class="text-xl font-semibold">{annotation ? 'Feed 与 Sitemap' : 'Feed 与站点资源'}</h2>
      <button
        class="inline-flex min-h-11 cursor-pointer items-center gap-2 rounded-md border border-line-strong bg-surface px-3 text-sm font-medium hover:bg-subtle disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-10"
        type="button"
        disabled={feeds.length >= 8}
        onclick={() => addFeed(form)}
      >
        <IconPlus size={18} aria-hidden="true" />添加 Feed
      </button>
    </div>
    <p class="text-sm text-fg-muted">
      {annotation
        ? '最多添加 8 条 Feed，可从启用项中选择默认 Feed。'
        : '最多添加 8 条 Feed，并选择一个默认 Feed；没有时可以留空。'}
    </p>
    {#if feeds.length > 0}
      <p id="feed-address-help" class="text-xs text-fg-muted">
        Feed 地址支持 HTTP、HTTPS 或站内相对地址，不能与主页相同或重复。
      </p>
    {/if}
  </header>
  {#if feeds.length === 0}<p
      class="rounded-sm border border-dashed border-line p-4 text-sm text-fg-muted"
    >
      还没有添加 Feed。
    </p>{/if}
  {#each feeds as feed (feed.id)}
    <fieldset
      class="grid min-w-0 items-start gap-3 rounded-md border border-line p-4 sm:grid-cols-2"
    >
      <legend class="px-1 text-sm font-semibold">Feed</legend>
      <label class="grid min-w-0 gap-2 text-sm">
        名称<input
          class={inputClass}
          bind:value={feed.name}
          name={`feed-name-${feed.id}`}
          data-max-bytes="100"
          required={Boolean(feed.url.trim())}
          aria-describedby={`feed-name-${feed.id}-help`}
          placeholder="默认订阅"
        /><span id={`feed-name-${feed.id}-help`} class="text-xs text-fg-muted">
          填写地址后名称必填，最多 100 字节。
        </span>
      </label>
      <label class="grid min-w-0 gap-2 text-sm">
        格式<select class={inputClass} bind:value={feed.format}>
          {#each feedFormats as format (format)}<option value={format}>{format}</option>{/each}
        </select>
      </label>
      <label class="grid min-w-0 gap-2 text-sm sm:col-span-2">
        地址<input
          class={inputClass}
          bind:value={feed.url}
          name={`feed-url-${feed.id}`}
          inputmode="url"
          required={annotation}
          placeholder="https://example.com/feed.xml"
          data-custom-issue={urlValidation.feedMessages[feed.id] ?? ''}
          aria-describedby="feed-address-help"
        />
      </label>
      <div class="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 sm:col-span-2">
        <div class="flex min-w-0 flex-wrap items-center gap-x-4">
          {#if annotation}
            <label class="flex min-h-11 items-center gap-3 text-sm sm:min-h-10">
              <input
                class="size-4 accent-primary"
                type="checkbox"
                checked={feed.isEnabled !== false}
                onchange={(event) => setEnabled(feed, event.currentTarget.checked)}
              /> 启用
            </label>
          {/if}
          <label class="flex min-h-11 items-center gap-3 text-sm sm:min-h-10">
            <input
              class="size-4 accent-primary"
              type="radio"
              name="default-feed"
              checked={feed.isDefault}
              disabled={feed.isEnabled === false}
              onchange={() => setDefaultFeed(form, feed.id)}
            />默认 Feed
          </label>
        </div>
        <button
          class="ms-auto inline-flex min-h-11 cursor-pointer items-center justify-center gap-2 rounded-md border border-line-strong bg-surface px-3 text-sm font-medium text-danger-fg hover:border-danger hover:bg-danger-bg sm:min-h-10"
          type="button"
          onclick={() => removeFeed(form, feed.id)}
        >
          <IconTrash size={18} aria-hidden="true" />删除
        </button>
      </div>
    </fieldset>
  {/each}
  <div class="grid min-w-0 items-start gap-4" class:sm:grid-cols-2={!annotation}>
    <label class="grid min-w-0 gap-2 text-sm">
      Sitemap（选填）<input
        class={inputClass}
        bind:value={sitemap}
        name="sitemap"
        inputmode="url"
        placeholder="https://example.com/sitemap.xml"
        data-custom-issue={urlValidation.sitemapMessage}
        aria-describedby="sitemap-url-help"
      />
      <span id="sitemap-url-help" class="text-xs text-fg-muted">
        填写 XML Sitemap 地址；没有时留空。
      </span>
    </label>
    {#if !annotation}<label class="grid min-w-0 gap-2 text-sm">
        友链页（选填）<input
          class={inputClass}
          bind:value={linkPage}
          name="linkPage"
          inputmode="url"
          placeholder="https://example.com/friends"
          data-custom-issue={urlValidation.linkPageMessage}
          aria-describedby="link-page-url-help"
        />
        <span id="link-page-url-help" class="text-xs text-fg-muted">
          填写展示友情链接的页面地址；没有时留空。
        </span>
      </label>{/if}
  </div>
</section>
