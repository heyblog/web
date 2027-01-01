<script lang="ts">
  import { onMount } from 'svelte';

  import type { Policy, SigningKey } from '@/api/task-center/signing.types';
  import { protectFormDraft } from '@/application/navigation/form-navigation.browser';
  import {
    actorLabel,
    date,
    reason,
    signingGuidance,
    state as stateLabel,
  } from '@/application/task-center/model';
  import { SigningController } from '@/application/task-center/signing.controller.svelte';

  import SigningActivity from './SigningActivity.svelte';
  import SigningPolicy from './SigningPolicy.svelte';
  import { buttonClass, panelClass, primaryClass } from './styles';
  const controller = new SigningController();
  let dirty = $state(false);
  const status = $derived(controller.status);
  const active = $derived(controller.keys.find((key) => key.state === 'active'));
  const impact = $derived(
    status
      ? '涉及 ' +
          status.affected_schedules +
          ' 个已启用计划、' +
          status.active_runs +
          ' 次未结束运行。'
      : '',
  );
  const locked = $derived(controller.busy || dirty || !!controller.refreshError);
  const actionLabels: Readonly<Record<string, string>> = {
    generated: '生成密钥',
    publish: '发布公钥',
    activate: '启用密钥',
    revoke: '撤销密钥',
    policy_updated: '修改策略',
    rotation_failed: '轮换失败',
  };
  function describe(policy: Policy) {
    return (
      (policy.enabled ? '允许签发' : '暂停签发') +
      '，每 ' +
      policy.rotation_days +
      ' 天轮换，有效期 ' +
      policy.ttl_seconds +
      ' 秒'
    );
  }
  function transition(key: SigningKey, action: 'activate' | 'revoke') {
    const effect =
      action === 'activate'
        ? '两个平台的新请求将改用该密钥。原密钥转为历史密钥。'
        : key.state === 'active'
          ? '两个平台都会停止签发，需手动启用新密钥。历史签名也会标记为已撤销。'
          : '公钥将从 JWKS 移除，使用此密钥的签名将标记为已撤销。';
    if (
      window.confirm(
        effect +
          impact +
          '确认' +
          (action === 'activate' ? '启用' : '撤销') +
          '密钥 ' +
          key.id +
          '？',
      )
    )
      void controller.transition(key, action);
  }
  onMount(() => {
    void controller.refresh();
    return protectFormDraft(() => ({ dirty, busy: controller.busy }));
  });
</script>

<div class="grid min-w-0 gap-8">
  <div class="flex flex-wrap items-center gap-3">
    <a class={buttonClass} href="/request-signing">公开验签页</a>
    <a class={buttonClass} href="/tasks/edge">Edge 节点</a>
    <button
      class={buttonClass}
      disabled={controller.busy}
      onclick={async () => {
        if (dirty && !window.confirm('放弃尚未保存的策略修改并刷新？')) return;
        await controller.refresh();
        if (!controller.refreshError) dirty = false;
      }}
    >
      刷新
    </button>
  </div>
  {#if controller.error}<p class="rounded-md bg-danger-bg p-4 text-sm text-danger-fg" role="alert">
      {controller.error}
    </p>{/if}
  {#if controller.notice}<p class="text-sm wrap-anywhere text-success-fg" role="status">
      {controller.notice}
    </p>{/if}
  {#if controller.refreshError}<p class="text-sm text-warning-fg" role="alert">
      {controller.policy
        ? '签名状态暂未更新，请刷新后再操作。'
        : '签名设置暂时无法加载，请刷新重试。'}
    </p>{/if}
  {#if controller.busy}<p class="text-sm text-fg-muted" role="status">正在处理…</p>{/if}
  {#if status && controller.policy}
    <section class={panelClass}>
      <h2 class="text-xl font-semibold">
        两平台共用签名 · {status.reasons.length ? '签发受阻' : '可签发'}
      </h2>
      <p class="text-sm text-fg-muted">
        Cloudflare 和 EdgeOne 共用请求签名密钥。轮换后，旧公钥仍可验证历史请求。各平台的连接密钥在
        Edge 节点详情中管理。
      </p>
      {#if status.reasons.length}<p class="text-sm wrap-anywhere text-warning-fg" role="alert">
          {signingGuidance(status.reasons) || status.reasons.map(reason).join('、')}
        </p>{/if}
      <dl class="grid gap-4 text-sm sm:grid-cols-2">
        <div>
          <dt class="text-fg-muted">主密钥</dt>
          <dd>
            {status.reasons.includes('master_key_restore') ||
            status.reasons.includes('signing_key_invalid')
              ? '需恢复'
              : status.reasons.includes('master_key_missing')
                ? '未配置'
                : '已配置'}
          </dd>
        </div>
        <div>
          <dt class="text-fg-muted">当前签名密钥</dt>
          <dd class="break-all">{active?.id ?? '暂无'}</dd>
        </div>
        <div>
          <dt class="text-fg-muted">最近尝试轮换</dt>
          <dd>{date(status.last_attempt_at)}</dd>
        </div>
        <div>
          <dt class="text-fg-muted">下次轮换时间</dt>
          <dd>{date(status.next_rotation_at)}</dd>
        </div>
      </dl>
      {#if status.rotation_error && !status.reasons.includes(status.rotation_error)}<p
          class="text-sm text-warning-fg"
          role="alert"
        >
          最近轮换失败：{reason(status.rotation_error)}。
        </p>{/if}
      <p class="text-sm text-fg-muted">{impact}</p>
      <div class="flex flex-wrap gap-3">
        <button
          class={primaryClass}
          disabled={locked}
          onclick={() => {
            if (window.confirm('立即生成、发布并启用新密钥？两个平台都会切换到新密钥。' + impact))
              void controller.rotate();
          }}
        >
          立即轮换
        </button>
        <button class={buttonClass} disabled={locked} onclick={() => controller.publish()}>
          生成并发布公钥，稍后启用
        </button>
      </div>
      {#if dirty}<p class="text-sm text-fg-muted">请先保存或放弃策略修改，再管理密钥。</p>{/if}
    </section>
    {#key controller.policy}<SigningPolicy
        policy={controller.policy}
        busy={controller.busy || !!controller.refreshError}
        bind:dirty
        {impact}
        onsave={async (value) => {
          await controller.save(value);
          if (!controller.error) dirty = false;
        }}
      />{/key}
    <SigningActivity {status} />
    <section class="grid min-w-0 gap-5">
      <h2 class="text-xl font-semibold">签名密钥</h2>
      {#if !controller.keys.length}<p class="text-sm text-fg-muted">暂无密钥。</p>{/if}
      {#each controller.keys as key (key.id)}<article class={panelClass}>
          <div class="flex flex-wrap justify-between gap-3">
            <div class="grid min-w-0 gap-2">
              <h3 class="font-semibold">{stateLabel(key.state)}</h3>
              <p class="text-xs break-all text-fg-muted">{key.id}</p>
              <p class="text-sm text-fg-muted">生成于 {date(key.created_at)}</p>
              {#if key.published_at}<p class="text-sm text-fg-muted">
                  发布于 {date(key.published_at)}
                </p>{/if}
              {#if key.activated_at}<p class="text-sm text-fg-muted">
                  启用于 {date(key.activated_at)}
                </p>{/if}
              {#if key.revoked_at}<p class="text-sm text-fg-muted">
                  撤销于 {date(key.revoked_at)}
                </p>{/if}
            </div>
            <div class="flex flex-wrap items-start gap-2">
              {#if key.state === 'generated'}<button
                  class={buttonClass}
                  disabled={locked}
                  onclick={() => controller.transition(key, 'publish')}
                >
                  发布公钥
                </button>{/if}
              {#if key.state === 'published'}<button
                  class={buttonClass}
                  disabled={locked}
                  onclick={() => transition(key, 'activate')}
                >
                  启用
                </button>{/if}
              {#if key.state !== 'revoked'}<button
                  class={buttonClass}
                  disabled={locked}
                  onclick={() => transition(key, 'revoke')}
                >
                  撤销
                </button>{/if}
            </div>
          </div>
          <details class="min-w-0">
            <summary class="min-h-11 cursor-pointer py-3 text-sm">查看公钥（JWK）</summary>
            <pre class="mt-3 overflow-x-auto rounded-md bg-subtle p-4 text-xs">{JSON.stringify(
                key.public_key,
                null,
                2,
              )}</pre>
          </details>
        </article>{/each}
    </section>
    <section class="grid gap-4">
      <h2 class="text-xl font-semibold">操作记录</h2>
      {#if !controller.events.length}<p class="text-sm text-fg-muted">暂无操作记录。</p>{/if}
      {#each controller.events as event (event.id)}<article
          class="grid gap-2 border-b border-line py-4 text-sm wrap-anywhere"
        >
          <p>{actionLabels[event.action] ?? '密钥操作'} · {date(event.created_at)}</p>
          <p class="text-xs text-fg-muted">
            操作人：{actorLabel(event.actor_id, event.actor)}{event.key_id
              ? ' · 密钥：' + event.key_id
              : ''}
          </p>
          {#if event.details?.before && event.details.after}
            <p>变更前：{describe(event.details.before)}</p>
            <p>变更后：{describe(event.details.after)}</p>
          {/if}
          {#if event.details?.retired_id}<p>原密钥：{event.details.retired_id}</p>{/if}
          {#if event.details?.reason}<p class="text-warning-fg">
              {reason(event.details.reason)}
            </p>{/if}
        </article>{/each}
    </section>
  {/if}
</div>
