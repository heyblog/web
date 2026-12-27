<script lang="ts">
  import { onMount } from 'svelte';

  import type { ProofConfig } from '@/api/task-center/jwks.types';
  import type { SigningKey } from '@/api/task-center/signing.types';
  import { signingAPI } from '@/api/task-center/task-center.browser';
  import { message, state as stateLabel } from '@/application/task-center/model';

  import { buttonClass, panelClass } from './styles';

  let config = $state.raw<ProofConfig | null>(null);
  let history = $state.raw<SigningKey[] | null>(null);
  let loading = $state(true);
  let error = $state('');
  let copyStatus = $state('');
  const codeClass = 'min-w-0 overflow-x-auto rounded-md bg-subtle p-4 text-sm';
  const summaryClass = 'min-h-11 cursor-pointer py-3 text-sm font-medium sm:min-h-10';
  const endpoint = $derived(config ? JSON.stringify(config.jwks_url) : 'jwksURL');

  async function load(includeHistory = false) {
    loading = true;
    copyStatus = '';
    error = '';
    try {
      if (includeHistory) history = await signingAPI.publicKeys();
      else {
        history = null;
        config = null;
        config = await signingAPI.config();
      }
    } catch (cause) {
      error = message(cause);
    } finally {
      loading = false;
    }
  }
  async function copy(url: string) {
    try {
      await navigator.clipboard.writeText(url);
      copyStatus = '已复制公钥集地址。';
    } catch {
      copyStatus = '无法自动复制，请选中上方地址手动复制。';
    }
  }
  onMount(() => {
    void load();
  });
</script>

<section class={panelClass} aria-busy={loading}>
  <div class="flex flex-wrap items-center justify-between gap-3">
    <h2 class="text-xl font-semibold">站点公钥集（Proof JWKS）</h2>
    <button class={buttonClass} disabled={loading} onclick={() => load()}>
      {loading ? '正在加载…' : '刷新公钥'}
    </button>
  </div>
  {#if config}
    <div class="grid min-w-0 gap-3">
      <code class="text-sm break-all select-all">{config.jwks_url}</code>
      <div class="flex flex-wrap items-center gap-3">
        <button class={buttonClass} onclick={() => config && copy(config.jwks_url)}>
          复制地址
        </button>
        <a class={buttonClass} href={config.jwks_url} rel="noreferrer">查看 JWKS</a>
        <span class="text-sm" role="status">{copyStatus}</span>
      </div>
    </div>
    <p class="text-sm text-fg-muted">
      签名算法 {config.algorithm} · 签名最长有效 {config.max_age_seconds} 秒 · 公钥缓存策略
      <code>{config.cache_control}</code>
    </p>
    <div class="grid min-w-0 gap-2">
      {#each config.keys as key (key.kid)}
        <details class="min-w-0">
          <summary class={`${summaryClass} break-all`}>公钥 ID {key.kid}</summary>
          <pre class={codeClass}>{JSON.stringify(key, null, 2)}</pre>
        </details>
      {:else}
        <p class="text-sm text-fg-muted">当前公钥集为空，请勿给予特殊放行。</p>
      {/each}
    </div>
  {/if}
  {#if error}<p class="text-sm text-danger-fg" role="alert">{error}</p>{/if}
  {#if history}
    <div class="grid min-w-0 gap-2">
      <h3 class="font-semibold">公钥历史</h3>
      {#each history as key (key.id)}
        <details class="min-w-0">
          <summary class={`${summaryClass} break-all`}>{stateLabel(key.state)} · {key.id}</summary>
          <pre class={codeClass}>{JSON.stringify(key.public_key, null, 2)}</pre>
        </details>
      {:else}
        <p class="text-sm text-fg-muted">暂无历史公钥。</p>
      {/each}
    </div>
  {:else}
    <button class={`${buttonClass} w-fit`} disabled={loading} onclick={() => load(true)}>
      查看公钥历史
    </button>
  {/if}
</section>

<section class={panelClass}>
  <h2 class="text-xl font-semibold">在站点服务端验签</h2>
  <p>
    从源码引入验证器，启动时用上方地址创建一个实例，供本站所有请求复用。 以下示例只为 Cloudflare
    的站点检测请求验签。请将 <code>consume</code> 接到本站的防重放存储。
  </p>
  <a class={`${buttonClass} w-fit`} href="/docs/request-signing"> 安装说明与可运行示例 </a>
  <details class="min-w-0">
    <summary class={summaryClass}>Go · net/http</summary>
    <pre class={codeClass}><code
        >{`// 启动时创建，初始化失败时返回错误
v, err := proof.NewVerifier(${endpoint}, consume)
if err != nil {
    return err
}

// 在请求处理函数中验证
if _, verifyErr := v.Verify(r.Context(), r.Header.Get("X-HeyBlog-Proof"), proof.Request{
    Purpose: "monitor", Platform: proof.Cloudflare,
    Method: r.Method, URL: siteOrigin + r.URL.RequestURI(),
}); verifyErr != nil {
    normal.ServeHTTP(w, r)
    return
}
monitor.ServeHTTP(w, r)`}</code
      ></pre>
  </details>
  <details class="min-w-0">
    <summary class={summaryClass}>TypeScript · 服务端请求</summary>
    <pre class={codeClass}><code
        >{`const verify = createProofVerifier(${endpoint}, consume)

async function handle(request: Request) {
  if (new URL(request.url).origin !== siteOrigin) return normal(request)
  const token = request.headers.get("X-HeyBlog-Proof") ?? ""
  if (request.method !== "GET" && request.method !== "HEAD") return normal(request)
  const result = await verify(token, {
    purpose: "monitor", platform: "CF",
    method: request.method, url: request.url,
  })
  return result.ok ? monitor(request) : normal(request)
}`}</code
      ></pre>
  </details>
</section>

<section class={panelClass}>
  <h2 class="text-xl font-semibold">放行规则</h2>
  <ol class="grid list-decimal gap-3 pl-5">
    <li>
      只信任本站配置的公钥集。用可信的站点域名和实际请求构造完整
      URL，保留参数顺序和转义。不要从签名或未校验的转发头推导地址。
    </li>
    <li>
      核对签名、有效期、方法、地址、平台和用途。仅允许指定用途，例如检测（monitor）或订阅抓取（rss）。
    </li>
    <li>
      核对成功后，原子记录请求编号 <code>jti</code> 至过期时间
      <code>exp</code>。多实例须共享同一份记录，例如使用 Redis。
    </li>
    <li>缺少签名、验证失败、编号重复或存储不可用时，继续执行本站原有访问规则。</li>
  </ol>
</section>

<section class={panelClass}>
  <h2 class="text-xl font-semibold">常见问题</h2>
  <details>
    <summary class={summaryClass}>轮换密钥后要更换地址吗？</summary>
    <p>地址保持不变。遇到未知密钥 ID 时，刷新公钥集再核对。已撤销的密钥仅供历史查询。</p>
  </details>
  <details>
    <summary class={summaryClass}>怎样更新缓存？</summary>
    <p>
      遵循公钥集的缓存策略。刷新时带上上次的 ETag，收到 304
      可复用缓存。缓存可能延迟反映撤销，收到空公钥集时应清除旧公钥。
    </p>
  </details>
  <details>
    <summary class={summaryClass}>过期签名还能验证吗？</summary>
    <p>可以在线核对历史日志。过期签名不能用于放行当前请求。</p>
  </details>
  <details>
    <summary class={summaryClass}>为什么重复请求仍能通过在线验签？</summary>
    <p>
      在线验签只核对签名和你提供的请求信息。判断是否已用过该签名需要查询本站记录。仅在进程内记录时，重启会清空记录。
    </p>
  </details>
</section>
