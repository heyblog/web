<script lang="ts">
  import { onMount } from 'svelte';

  import type { EdgeConnection, EdgePlatform } from '@/api/task-center/edge-management.types';
  import { createTaskMutations, taskAPI } from '@/api/task-center/task-center.browser';
  import { message } from '@/application/task-center/model';

  import { buttonClass, fieldClass, inputClass, panelClass, primaryClass } from './styles';
  const names: Record<EdgePlatform, string> = { CF: 'Cloudflare', EO: 'EdgeOne' };
  const mutations = createTaskMutations();
  let connections = $state<EdgeConnection[]>([]);
  let urls = $state<Record<EdgePlatform, string>>({ CF: '', EO: '' });
  let loading = $state(true),
    busy = $state<EdgePlatform | ''>(''),
    error = $state(''),
    notice = $state('');
  async function refresh() {
    loading = true;
    error = '';
    try {
      connections = await taskAPI.edge();
      urls = {
        CF: connections.find((v) => v.platform === 'CF')?.url ?? '',
        EO: connections.find((v) => v.platform === 'EO')?.url ?? '',
      };
    } catch (reason) {
      error = message(reason);
    } finally {
      loading = false;
    }
  }
  onMount(() => {
    void refresh();
  });
  function connection(platform: EdgePlatform) {
    return connections.find((v) => v.platform === platform);
  }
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
  async function action(
    platform: EdgePlatform,
    name: 'generate' | 'discard' | 'verify' | 'activate' | 'disable' | 'check',
  ) {
    const current = connection(platform);
    if (!current) return;
    const url = urls[platform].trim();
    if (name === 'verify' && !validUrl(url)) {
      error = '请输入完整的 HTTPS 执行器地址，路径必须为 /v1/execute。';
      return;
    }
    busy = platform;
    error = '';
    notice = '';
    try {
      await mutations.edge(platform, name, current.revision, name === 'verify' ? url : undefined);
      notice = `${names[platform]}操作已完成。`;
      await refresh();
    } catch (reason) {
      error = message(reason);
    } finally {
      busy = '';
    }
  }
  function status(c: EdgeConnection) {
    if (!c.enabled) return '已停用';
    if (!c.active) return '未配置';
    if (c.verifiedUntil && Date.parse(c.verifiedUntil) > Date.now())
      return c.lastCheckOk ? '已连接' : '待检查';
    return '待配对';
  }
  async function copyKeys(c: EdgeConnection) {
    const keys = [c.active?.jwk, c.pending?.jwk].filter(
      (value): value is NonNullable<typeof value> => value !== undefined,
    );
    try {
      await navigator.clipboard.writeText(JSON.stringify(keys));
      notice = `${names[c.platform]}公钥配置已复制。`;
    } catch {
      error = '无法复制公钥配置，请手动复制页面中的公钥信息。';
    }
  }
</script>

<section class={panelClass} aria-labelledby="edge-connection-heading">
  <div class="grid gap-2">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h2 id="edge-connection-heading" class="text-lg font-semibold">Edge 连接管理</h2>
      <button class={buttonClass} disabled={loading || busy !== ''} onclick={refresh}>刷新</button>
    </div>
    <p class="text-sm text-fg-muted">
      首次部署时将下方公钥数组配置到对应 Edge 的 EDGE_TRUSTED_PUBLIC_KEYS。连接验证成功后，API
      会自动签发短期令牌。
    </p>
  </div>
  {#if error}<p class="text-danger-fg" role="alert">{error}</p>{/if}{#if notice}<p
      class="text-success-fg"
      role="status"
    >
      {notice}
    </p>{/if}
  <div class="grid gap-4 lg:grid-cols-2">
    {#each ['CF', 'EO'] as raw (raw)}{@const platform = raw as EdgePlatform}{@const c =
        connection(platform)}{#if c}<article class="grid gap-4 rounded-md border border-line p-4">
          <div class="flex items-center justify-between gap-3">
            <h3 class="font-semibold">{names[platform]}</h3>
            <span class="text-sm text-fg-muted">{status(c)}</span>
          </div>
          <label class={fieldClass}>
            执行器地址<input
              class={inputClass}
              type="url"
              inputmode="url"
              autocomplete="off"
              placeholder="https://edge.example/v1/execute"
              bind:value={urls[platform]}
              disabled={busy === platform}
            />
          </label>{#if c.active}<div class="grid gap-1 text-sm">
              <span>当前公钥指纹</span><code class="break-all text-fg-muted">
                {c.active.fingerprint}
              </code>
            </div>{/if}{#if c.pending}<div class="grid gap-1 text-sm">
              <span>待启用公钥指纹</span><code class="break-all text-fg-muted">
                {c.pending.fingerprint}
              </code>
            </div>{/if}
          {#if c.active || c.pending}<button
              class={buttonClass}
              disabled={busy !== '' || loading}
              onclick={() => copyKeys(c)}
            >
              复制公钥配置
            </button>{/if}
          <div class="flex flex-wrap gap-2">
            <button
              class={primaryClass}
              disabled={busy !== '' || loading}
              onclick={() => action(platform, c.active || c.pending ? 'verify' : 'generate')}
            >
              {c.active || c.pending ? '验证连接' : '生成公钥'}
            </button>{#if c.active}<button
                class={buttonClass}
                disabled={busy !== '' || loading}
                onclick={() => action(platform, 'check')}
              >
                检查连接
              </button><button
                class={buttonClass}
                disabled={busy !== '' || loading}
                onclick={() => action(platform, c.enabled ? 'disable' : 'activate')}
              >
                {c.enabled ? '停用' : '启用'}
              </button>{/if}{#if c.pending}<button
                class={buttonClass}
                disabled={busy !== '' || loading}
                onclick={() => action(platform, 'activate')}
              >
                启用新公钥
              </button><button
                class={buttonClass}
                disabled={busy !== '' || loading}
                onclick={() => action(platform, 'discard')}
              >
                放弃轮换
              </button>{/if}
          </div>
        </article>{/if}{/each}
  </div>
</section>
