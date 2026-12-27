<script lang="ts">
  import type { ProofCheck } from '@/api/task-center/signing.types';
  import { signingAPI, TaskTransportError } from '@/api/task-center/task-center.browser';
  import {
    date,
    message,
    platformNames,
    proofVerdict,
    purposeLabels,
    state as stateLabel,
  } from '@/application/task-center/model';

  import ProofGuide from './ProofGuide.svelte';
  import { fieldClass, inputClass, panelClass, primaryClass } from './styles';
  let token = $state('');
  let observedMethod = $state('');
  let observedURL = $state('');
  let result = $state<ProofCheck | null>(null);
  let busy = $state(false);
  let error = $state('');
  let revision = 0;
  const bindings = {
    unbound: '未核对实际请求',
    matched: '请求方法和 URL 一致',
    mismatch: '请求方法或 URL 不一致',
  };
  async function verify(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    busy = true;
    error = '';
    result = null;
    const inputRevision = revision;
    try {
      const response = await signingAPI.verify(
        token.trim(),
        observedMethod && observedURL ? { method: observedMethod, url: observedURL } : undefined,
      );
      if (inputRevision === revision) result = response;
    } catch (cause) {
      if (inputRevision === revision)
        error =
          cause instanceof TaskTransportError && cause.status === 422
            ? '请检查签名内容和完整的 HTTP(S) 地址。'
            : message(cause);
    } finally {
      busy = false;
    }
  }
</script>

<div class="grid min-w-0 gap-12">
  <form
    class={panelClass}
    onsubmit={verify}
    oninput={() => {
      revision++;
      result = null;
      error = '';
    }}
  >
    <h2 class="text-xl font-semibold">在线验签</h2>
    <label class={fieldClass}>
      请求签名或 User-Agent 日志<textarea
        class={`${inputClass} py-3 font-mono text-sm`}
        rows="6"
        maxlength="16384"
        spellcheck="false"
        autocomplete="off"
        bind:value={token}></textarea>
    </label>
    <p class="text-sm text-fg-muted">
      可粘贴签名值、X-HeyBlog-Proof 请求头、User-Agent
      或包含一份签名的日志。请先移除无关的个人信息和凭据。
    </p>
    <div class="grid gap-4 sm:grid-cols-2">
      <label class={fieldClass}>
        观察到的请求方法（可选）<select
          class={inputClass}
          required={Boolean(observedURL)}
          bind:value={observedMethod}
        >
          <option value="">只检查签名</option><option value="GET">GET</option><option value="HEAD">
            HEAD
          </option>
        </select>
      </label>
      <label class={fieldClass}>
        观察到的完整 URL<input
          class={inputClass}
          type="url"
          maxlength="16384"
          autocomplete="off"
          required={Boolean(observedMethod)}
          bind:value={observedURL}
        />
      </label>
    </div>
    <p class="text-sm text-fg-muted">在线验签不会消耗你站点的防重放记录，也不会签发放行凭据。</p>
    <button class={`${primaryClass} w-fit`} disabled={busy} aria-busy={busy}>
      {busy ? '正在验证…' : '验证签名'}
    </button>{#if error}<p class="text-sm text-danger-fg" role="alert">{error}</p>{/if}
  </form>
  {#if result}<section class={panelClass} aria-live="polite">
      <h2 class="text-xl font-semibold">
        {proofVerdict(result)}
      </h2>
      {#if result.claims}
        <p
          class="text-sm"
          class:text-warning-fg={result.binding !== 'matched' || result.status !== 'valid'}
        >
          {bindings[result.binding]}。{result.status !== 'valid'
            ? '仅供核对历史记录，请勿放行。'
            : result.binding === 'mismatch'
              ? '此签名不适用于观察到的请求。'
              : result.binding === 'unbound'
                ? '仅能确认签名真实性。请补充请求方法和完整 URL。'
                : '放行前还须在站点检查用途和重复请求。'}
        </p>
        <dl class="grid gap-4 text-sm sm:grid-cols-2">
          <div>
            <dt class="text-fg-muted">签名校验</dt>
            <dd>通过</dd>
          </div>
          <div>
            <dt class="text-fg-muted">有效期</dt>
            <dd>{result.expired ? '已过期' : '未过期'}</dd>
          </div>
          <div>
            <dt class="text-fg-muted">签名密钥</dt>
            <dd class="break-all">{stateLabel(result.key_state)} · {result.key_id}</dd>
          </div>
          <div>
            <dt class="text-fg-muted">请求用途</dt>
            <dd>{purposeLabels[result.claims.purpose] ?? '未标注'}</dd>
          </div>
          <div>
            <dt class="text-fg-muted">请求方法</dt>
            <dd>{result.claims.method}</dd>
          </div>
          <div>
            <dt class="text-fg-muted">授权平台</dt>
            <dd>{platformNames[result.claims.platform]}</dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-fg-muted">目标 URL</dt>
            <dd class="break-all">{result.claims.url}</dd>
          </div>
          <div>
            <dt class="text-fg-muted">签发时间</dt>
            <dd>{date(new Date(result.claims.iat * 1000).toISOString())}</dd>
          </div>
          <div>
            <dt class="text-fg-muted">到期时间</dt>
            <dd>{date(new Date(result.claims.exp * 1000).toISOString())}</dd>
          </div>
          <div class="sm:col-span-2">
            <dt class="text-fg-muted">请求编号</dt>
            <dd class="break-all">{result.claims.jti}</dd>
          </div>
        </dl>
        <p class="text-sm text-fg-muted">平台字段不能独立证明请求节点的位置。</p>{:else}<p
          class="text-sm text-fg-muted"
        >
          无法确认请求身份。请检查签名是否完整，一次只提交一条请求记录。
        </p>{/if}
    </section>{/if}
  <ProofGuide />
</div>
