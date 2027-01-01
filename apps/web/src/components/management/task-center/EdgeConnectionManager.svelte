<script lang="ts">
  import { onMount } from 'svelte';

  import {
    type EdgeAction,
    type EdgeConnection,
    type EdgeEvent,
    type EdgePlatform,
  } from '@/api/task-center/edge-management.types';
  import {
    createTaskMutations,
    taskAPI,
    TaskTransportError,
  } from '@/api/task-center/task-center.browser';
  import { protectFormDraft } from '@/application/navigation/form-navigation.browser';
  import {
    actorLabel,
    date,
    edgeActivation,
    edgeClockOffset,
    edgeSecondsLeft,
    message,
    platformNames as names,
    refreshLabels,
  } from '@/application/task-center/model';

  import { buttonClass, fieldClass, inputClass, panelClass } from './styles';
  const actions: Record<EdgeAction, string> = {
    generate: '生成密钥',
    verify: '验证连接',
    check: '检查连接',
    activate: '启用连接',
    disable: '停用连接',
    discard: '放弃轮换',
    revoke: '紧急撤销',
  };
  let { platform, onchange }: { platform: EdgePlatform; onchange: () => void } = $props();
  const mutations = createTaskMutations();
  let c = $state.raw<EdgeConnection | undefined>();
  let events = $state.raw<EdgeEvent[]>([]);
  let clockOffset = 0;
  let now = $state(Date.now());
  let pairing = $state.raw<AbortController | null>(null);
  let refreshError = $state('');
  let address = $state('');
  let savedAddress = '';
  let loading = $state(true),
    busy = $state(false),
    error = $state(''),
    notice = $state('');

  async function refresh(rejected?: EdgeConnection) {
    const startedAt = Date.now();
    loading = true;
    refreshError = '';
    const [rows, history] = await Promise.allSettled([
      taskAPI.edge(),
      taskAPI.edgeEvents(platform),
    ]);
    const latest =
      rows.status === 'fulfilled'
        ? rows.value.connections.find((item) => item.platform === platform)
        : undefined;
    if (latest) c = latest;
    const offset =
      rows.status === 'fulfilled'
        ? edgeClockOffset(rows.value.serverDate, rows.value.receivedAt, !!rejected)
        : null;
    if (offset !== null) clockOffset = offset;
    else if (rejected?.lastCheckAt && c?.revision === rejected.revision) {
      // With no server date, count from the rejection, including time spent refreshing.
      const checked = Date.parse(rejected.lastCheckAt);
      if (Number.isFinite(checked)) clockOffset = checked - startedAt;
    }
    now = Date.now() + clockOffset;
    if (latest) {
      const dirty = address !== savedAddress;
      savedAddress =
        latest.verifiedUntil && Date.parse(latest.verifiedUntil) > now
          ? latest.verifiedUrl
          : latest.url;
      if (!dirty) address = savedAddress;
    }
    if (history.status === 'fulfilled')
      events = history.value.filter((item) => item.platform === platform);
    if (!latest || history.status === 'rejected') {
      refreshError = '部分连接信息或操作记录未能更新，请刷新重试。';
    }
    loading = false;
  }
  onMount(() => {
    const release = protectFormDraft(() => ({ dirty: address !== savedAddress, busy }));
    void refresh();
    return () => {
      release();
      pairing?.abort();
    };
  });
  $effect(() => {
    if (
      !c ||
      ![c.retiredUntil, c.verifiedUntil, c.activationNotBefore].some(
        (end) => end && Date.parse(end) > now,
      )
    )
      return;
    const timer = window.setTimeout(() => {
      now = Date.now() + clockOffset;
    }, 1000);
    return () => window.clearTimeout(timer);
  });
  function validUrl(value: string) {
    try {
      const url = new URL(value);
      return (
        url.protocol === 'https:' &&
        url.pathname === '/v1/execute' &&
        !url.search &&
        !url.hash &&
        !url.username &&
        !url.password
      );
    } catch {
      return false;
    }
  }
  async function action(name: EdgeAction) {
    const current = c;
    if (!current || busy || loading) return;
    if (
      name === 'revoke' &&
      !window.confirm(
        `确认紧急撤销 ${names[platform]} 的全部密钥？该平台将立即停止接受新请求，恢复使用前须重新配对。已通过核销的请求仍可能执行。`,
      )
    )
      return;
    const url = address.trim();
    if (name === 'verify' && !validUrl(url)) {
      error = '请输入完整的 HTTPS 执行器地址，路径必须为 /v1/execute。';
      return;
    }
    if (name === 'verify' && url === current.url) name = 'check';
    if (
      name === 'activate' &&
      current.enabled &&
      current.url !== current.verifiedUrl &&
      !window.confirm(
        `确认将 ${names[platform]} 切换至 ${current.verifiedUrl}？旧地址的请求将立即失效。`,
      )
    )
      return;
    busy = true;
    const controller = name === 'check' || name === 'verify' ? new AbortController() : null;
    pairing = controller;
    error = '';
    notice = '';
    try {
      const result = await mutations.edge(
        platform,
        name,
        current.revision,
        name === 'verify' ? url : undefined,
        controller?.signal,
      );
      now = Date.now() + clockOffset;
      c = result;
      if (controller || name === 'activate' || name === 'revoke') {
        savedAddress = controller ? result.verifiedUrl : result.url;
        address = savedAddress;
      }
      notice = `${names[platform]} 已完成${actions[name]}。`;
      pairing = null;
      await refresh();
      onchange();
    } catch (reason) {
      error = controller?.signal.aborted
        ? '已取消等待验证结果，请刷新确认连接状态。'
        : message(reason);
      pairing = null;
      if (reason instanceof TaskTransportError && reason.code === 'edge_activation_pending')
        await refresh(current);
      else if (controller && !controller.signal.aborted) {
        await refresh();
        onchange();
      }
    } finally {
      busy = false;
    }
  }
  function status(c: EdgeConnection) {
    if (c.pending) return c.active ? '轮换中' : '待启用';
    if (!c.active) return c.revokedAt ? '已撤销' : '未配置';
    return c.enabled ? '已启用' : '已停用';
  }
</script>

<section class={panelClass} aria-labelledby="edge-connection-heading" aria-busy={loading || busy}>
  <div class="flex flex-wrap items-center justify-between gap-3">
    <h2 id="edge-connection-heading" class="text-lg font-semibold">连接与密钥</h2>
    <button
      class={buttonClass}
      disabled={loading || busy}
      onclick={() => {
        error = '';
        void refresh();
        onchange();
      }}
    >
      刷新连接信息
    </button>
  </div>
  {#if loading && !c}<p role="status">正在读取连接信息…</p>{/if}
  {#if refreshError}<p class="text-warning-fg" role="alert">{refreshError}</p>{/if}
  {#if error}<p class="text-danger-fg" role="alert">{error}</p>{/if}
  {#if notice}<p class="text-success-fg" role="status">{notice}</p>{/if}
  {#if c}
    {@const remaining = edgeSecondsLeft(c.retiredAt, c.retiredUntil, now)}
    {@const { verified, wait, ready } = edgeActivation(c, now)}
    {@const needsActivation = c.pending || !c.enabled || c.verifiedUrl !== c.url}
    {@const recent = c.refresh}
    <div class="grid min-w-0 content-start gap-4">
      <div class="flex items-center justify-between gap-3">
        <h3 class="font-semibold">{names[platform]}</h3>
        <span class="text-sm text-fg-muted">{status(c)}</span>
      </div>
      {#if !c.active}
        <ol class="flex flex-wrap gap-4 text-sm">
          <li class:font-semibold={!c.pending}>1. 生成密钥</li>
          <li class:font-semibold={!!c.pending && !verified}>2. 验证连接</li>
          <li class:font-semibold={!!c.pending && verified}>3. 启用连接</li>
        </ol>
      {/if}
      {#if c.active || c.pending}
        <label class={fieldClass}>
          执行器地址
          <input
            class={inputClass}
            type="url"
            inputmode="url"
            autocomplete="off"
            maxlength="4096"
            placeholder="https://edge.example/v1/execute"
            bind:value={address}
            disabled={loading || busy}
          />
        </label>
      {/if}
      {#if c.active}<p class="text-sm break-all">
          当前密钥 ID <code>{c.active.jwk.kid}</code>
        </p>{/if}
      {#if c.pending}<p class="text-sm break-all">
          待启用密钥 ID <code>{c.pending.jwk.kid}</code>
        </p>{/if}
      {#if c.retired && remaining > 0}
        <p class="text-sm break-all">
          过渡密钥 ID <code>{c.retired.jwk.kid}</code> · 剩余 {remaining} 秒
        </p>
      {/if}
      {#if c.revokedAt}
        <p class="text-sm text-fg-muted">最近紧急撤销 {date(c.revokedAt)}</p>
      {/if}
      {#if c.checkedAt}
        <p class="text-sm" class:text-warning-fg={!c.checkOk}>
          最近连接验证 · {c.checkOk
            ? '通过'
            : c.checkError
              ? refreshLabels[c.checkError]
              : '验证失败'} · {date(c.checkedAt)}
        </p>
      {/if}
      {#if recent}
        <div class="grid gap-2 text-sm break-all">
          <p>上次验证成功的 Edge 实例 · {date(recent.refreshedAt)}</p>
          <p>
            {recent.cache === 'revalidated' ? '缓存仍有效（304）' : '已更新公钥集'} · 密钥 ID {recent.keyId}
          </p>
          <code class="text-fg-muted">ETag {recent.etag}</code>
        </div>
      {/if}
      {#if c.enabled && c.url !== address}
        <p class="text-sm break-all">使用中的地址 {c.url}</p>
      {/if}
      {#if needsActivation && c.verifiedUntil}
        {#if !verified || (c.pending && !c.activationNotBefore)}
          <p class="text-sm text-warning-fg">配对已过期，请重新验证连接。</p>
        {:else}
          <p class="text-sm break-all">
            已验证 {c.verifiedUrl}，请在 {date(c.verifiedUntil)} 前启用。
          </p>
          {#if wait > 0}
            <p class="text-sm" role="timer" id={`activation-${platform}`}>
              新密钥将在 {wait} 秒后可启用
            </p>
          {/if}
        {/if}
      {/if}
      <div class="flex flex-wrap gap-2">
        {#if !c.pending}
          <button
            class={buttonClass}
            disabled={busy || loading || remaining > 0}
            onclick={() => action('generate')}
          >
            {c.active ? '轮换密钥' : '生成密钥'}
          </button>
        {/if}
        {#if c.active || c.pending}
          <button class={buttonClass} disabled={busy || loading} onclick={() => action('verify')}>
            {pairing
              ? '正在验证连接…'
              : c.enabled && !c.pending && c.url === address.trim()
                ? '检查连接并刷新 JWKS'
                : '验证连接并刷新 JWKS'}
          </button>
          {#if pairing}
            <button class={buttonClass} onclick={() => pairing?.abort()}>取消验证</button>
          {/if}
        {/if}
        {#if c.active && c.enabled}
          <button class={buttonClass} disabled={busy || loading} onclick={() => action('disable')}>
            停用
          </button>
        {/if}
        {#if c.pending || (c.active && (!c.enabled || (verified && c.verifiedUrl !== c.url)))}
          <button
            class={buttonClass}
            disabled={busy || loading || !ready || c.verifiedUrl !== address.trim()}
            aria-describedby={verified && wait > 0 ? `activation-${platform}` : undefined}
            onclick={() => action('activate')}
          >
            {!c.active
              ? '启用连接'
              : c.pending
                ? '启用新密钥'
                : c.enabled
                  ? '切换地址'
                  : '启用连接'}
          </button>
        {/if}
        {#if c.pending}
          <button class={buttonClass} disabled={busy || loading} onclick={() => action('discard')}>
            放弃轮换
          </button>
        {/if}
        {#if c.active || c.pending || remaining > 0}
          <button
            class={`${buttonClass} text-danger-fg`}
            disabled={busy || loading}
            onclick={() => action('revoke')}
          >
            紧急撤销
          </button>
        {/if}
      </div>
    </div>
  {/if}
</section>
<section class={panelClass}>
  <h2 class="text-lg font-semibold">操作记录</h2>
  <div>
    {#each events as event (event)}
      <article class="grid gap-2 border-b border-line py-4 text-sm wrap-anywhere">
        <p>{names[event.platform]} · {actions[event.action]} · {event.success ? '成功' : '失败'}</p>
        <p class="text-fg-muted">
          {date(event.at)} · 操作人 {actorLabel(event.actorId, event.actor)}
        </p>
      </article>
    {:else}
      {#if !loading && !refreshError}<p class="text-sm text-fg-muted">暂无操作记录。</p>{/if}
    {/each}
  </div>
</section>
