<script lang="ts">
  import {
    IconArrowLeft,
    IconArrowRight,
    IconExternalLink,
    IconPlayerPause,
    IconPlayerPlay,
    IconSpeakerphone,
    IconX,
  } from '@tabler/icons-svelte';
  import { onMount } from 'svelte';

  import type { PublicAnnouncement } from '../../api/announcements/announcements.types.ts';
  import {
    dismissAnnouncement,
    isAnnouncementDismissed,
  } from '../../application/announcements/announcement-dismissal.browser';
  import { createAnnouncementPlayback } from '../../application/announcements/announcement-playback.browser.ts';

  import AnnouncementInline from './AnnouncementInline.svelte';

  let {
    announcements,
    banner = false,
    discovery = false,
  }: {
    announcements: readonly PublicAnnouncement[];
    banner?: boolean;
    discovery?: boolean;
  } = $props();
  let remaining = $state.raw<readonly PublicAnnouncement[]>();
  const slides = $derived(remaining ?? announcements);
  let current = $state(0);
  const active = $derived(slides[current]);
  const label = $derived(banner ? '横幅公告' : '站点公告');
  let ready = $state(false);
  let userPaused = $state(false);
  let root = $state<HTMLElement>();
  let playback: ReturnType<typeof createAnnouncementPlayback> | undefined;
  const controlClass =
    'inline-flex size-11 shrink-0 items-center justify-center rounded-md text-fg-muted transition-colors duration-(--motion-color) hover:bg-subtle hover:text-fg min-[37.5rem]:size-10';

  onMount(() => {
    if (!root) return;
    if (banner) remaining = announcements.filter((item) => !isAnnouncementDismissed(item.id));
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
    playback = createAnnouncementPlayback(slides.length, (index) => {
      current = index;
    });
    userPaused = reduced.matches;
    playback.pause('user', userPaused);
    const visibility = () => playback?.pause('hidden', document.hidden);
    const motion = () => {
      if (reduced.matches) {
        userPaused = true;
        playback?.pause('user', true);
      }
    };
    visibility();
    playback.pause('focus', root.contains(document.activeElement));
    playback.pause('hover', root.matches(':hover') && window.matchMedia('(hover: hover)').matches);
    document.addEventListener('visibilitychange', visibility);
    reduced.addEventListener('change', motion);
    ready = true;
    playback.start();
    return () => {
      playback?.dispose();
      document.removeEventListener('visibilitychange', visibility);
      reduced.removeEventListener('change', motion);
    };
  });

  function togglePlayback() {
    userPaused = !userPaused;
    playback?.pause('user', userPaused);
  }

  function dismiss() {
    if (!active) return;
    dismissAnnouncement(active.id);
    remaining = slides.filter((item) => item.id !== active.id);
    playback?.removeCurrent();
  }
</script>

{#snippet controls()}
  {#if slides.length > 1 && ready}
    <div class="flex shrink-0 items-center gap-0" role="group" aria-label={label + '播放'}>
      <span class="mr-2 min-w-10 text-center text-xs text-fg-muted tabular-nums" aria-live="off">
        {current + 1} / {slides.length}
      </span>
      <button
        type="button"
        class={controlClass}
        aria-label="上一条公告"
        title="上一条公告"
        onclick={() => playback?.move(-1)}
      >
        <IconArrowLeft size={16} aria-hidden="true" />
      </button>
      <button
        type="button"
        class={controlClass}
        aria-label={userPaused ? '播放公告' : '暂停播放'}
        title={userPaused ? '播放公告' : '暂停播放'}
        onclick={togglePlayback}
      >
        {#if userPaused}<IconPlayerPlay size={16} aria-hidden="true" />{:else}<IconPlayerPause
            size={16}
            aria-hidden="true"
          />{/if}
      </button>
      <button
        type="button"
        class={controlClass}
        aria-label="下一条公告"
        title="下一条公告"
        onclick={() => playback?.move(1)}
      >
        <IconArrowRight size={16} aria-hidden="true" />
      </button>
    </div>
  {/if}
{/snippet}

{#snippet action(item: PublicAnnouncement)}
  {#if item.action}
    <a
      class="inline-flex min-h-11 min-w-0 items-center gap-1 text-sm font-medium text-link hover:underline"
      href={item.action.href}
      target={item.action.external ? '_blank' : undefined}
      rel={item.action.external ? 'noopener noreferrer' : undefined}
    >
      <span class="wrap-anywhere">{item.action.label}</span>
      {#if item.action.external}<IconExternalLink
          class="shrink-0"
          size={16}
          aria-hidden="true"
        />{/if}
    </a>
  {/if}
{/snippet}

<section
  bind:this={root}
  hidden={banner && (!ready || !active)}
  class={banner
    ? 'border-b border-line bg-tint'
    : 'w-full min-w-0 min-[52.5rem]:ml-auto min-[52.5rem]:max-w-176'}
  aria-label={label}
  aria-roledescription={slides.length > 1 ? '轮播' : undefined}
  onmouseenter={() => playback?.pause('hover', true)}
  onmouseleave={() => playback?.pause('hover', false)}
  onfocusin={() => playback?.pause('focus', true)}
  onfocusout={(event) => {
    if (!(event.relatedTarget instanceof Node) || !root?.contains(event.relatedTarget))
      playback?.pause('focus', false);
  }}
>
  <div
    class={[
      banner && 'flex flex-wrap items-center gap-x-4 py-1 text-sm',
      banner &&
        (discovery
          ? 'discovery-row'
          : 'mx-auto w-[min(calc(100%-2rem),80rem)] sm:w-[min(calc(100%-3rem),80rem)]'),
    ]}
  >
    <div
      class={[
        'grid min-w-0 grid-cols-1',
        banner && (slides.length === 1 ? 'flex-1' : 'basis-full min-[52.5rem]:flex-1'),
      ]}
      aria-live="off"
    >
      {#each slides as item, index (item.id)}
        <article
          class={[
            'col-start-1 row-start-1 min-w-0 transition-opacity duration-(--motion-base) ease-standard motion-reduce:transition-none',
            current === index ? 'visible opacity-100' : 'invisible opacity-0',
          ]}
          inert={current !== index}
          aria-hidden={current !== index}
          aria-roledescription={slides.length > 1 ? '幻灯片' : undefined}
          aria-label={slides.length > 1 ? index + 1 + ' / ' + slides.length : undefined}
        >
          {#if banner}
            <div class="flex h-full items-center gap-3">
              <IconSpeakerphone class="shrink-0 text-tint-fg" size={18} aria-hidden="true" />
              <div class="min-w-0 flex-1 py-1.5 leading-6 wrap-anywhere">
                <strong class="font-medium">{item.title}</strong>
                {#if item.bodyMarkdown}
                  <span class="ml-2 text-fg-muted">
                    <AnnouncementInline source={item.bodyMarkdown} />
                  </span>
                {/if}
              </div>
              {#if item.action}<div class="max-w-1/3">{@render action(item)}</div>{/if}
            </div>
          {:else}
            <h2 class="text-lg/6 font-semibold min-[37.5rem]:text-xl/7">
              <a
                class="inline-flex min-h-11 max-w-full items-center gap-2 hover:text-link"
                href={`/announcements/${item.id}`}
              >
                <span class="line-clamp-2 wrap-anywhere">{item.title}</span>
                <IconArrowRight class="shrink-0 text-link" size={18} aria-hidden="true" />
              </a>
            </h2>
            {#if item.bodyMarkdown}
              <div class="line-clamp-2 text-sm/6 text-fg-muted">
                <AnnouncementInline source={item.bodyMarkdown} interactiveLinks={false} />
              </div>
            {/if}
          {/if}
        </article>
      {/each}
    </div>
    {#if banner}
      {@render controls()}
      <button
        type="button"
        class={['ml-auto', controlClass]}
        aria-label="关闭当前横幅公告"
        title="关闭当前横幅公告"
        onclick={dismiss}
      >
        <IconX size={18} aria-hidden="true" />
      </button>
    {:else if active}
      <div class="mt-1 flex flex-wrap items-center justify-between gap-x-4 text-sm">
        <div class="grid min-w-0 grid-cols-1">
          {#each slides as item, index (item.id)}
            <div
              class="col-start-1 row-start-1 flex min-w-0 flex-wrap items-center gap-x-3"
              class:invisible={index !== current}
              inert={index !== current}
            >
              <div class="flex items-center gap-3">
                <time class="text-xs text-fg-muted tabular-nums" datetime={item.startsAt}>
                  {new Date(item.startsAt).toLocaleDateString('zh-CN', {
                    timeZone: 'Asia/Shanghai',
                  })}
                </time>
                <span class="text-fg-muted" aria-hidden="true">·</span>
                <a
                  class="inline-flex min-h-11 items-center gap-1 text-link hover:underline"
                  href="/announcements"
                >
                  全部公告<IconArrowRight size={15} aria-hidden="true" />
                </a>
              </div>
              {@render action(item)}
            </div>
          {/each}
        </div>
        {@render controls()}
      </div>
    {/if}
  </div>
</section>
