<script lang="ts">
  import type { parseDiagnostics } from '@/api/task-center/tasks.types';
  import { date } from '@/application/task-center/model';
  let { info }: { info: ReturnType<typeof parseDiagnostics> } = $props();
  const stages: Readonly<Record<string, string>> = {
    preflight: '平台预检',
    dns: 'DNS 解析',
    fetch: '已发起目标请求',
    response: '已收到响应',
    redirect_auth: '重定向授权',
    connect: '建立连接',
    tls: 'TLS 握手',
    connected: '已连接',
    wrote_request: '已写出请求',
    first_byte: '已收到首字节',
    request: '请求解析器',
    http: '解析器返回异常',
    read: '读取解析结果',
    format: '校验解析格式',
    answer: '检查地址记录',
  };
  const providers: Readonly<Record<string, string>> = {
    cloudflare: 'Cloudflare',
    aws: 'AWS WAF',
    vercel: 'Vercel',
    aliyun: '阿里云',
    edgeone: 'EdgeOne',
    generic: '通用',
  };
</script>

{#if info.consumed || info.stage || info.transport || info.challenge || info.cooldown_until || info.retry_at}
  <div class="grid gap-1 text-xs text-fg-muted">
    <p>
      {#if stages[info.transport]}平台传输 · {stages[info.transport]} ·
      {/if}{info.consumed ? 'Edge 已核销授权' : '未确认 Edge 核销授权'}{#if stages[info.stage]}
        · 检测阶段 · {stages[info.stage]}{/if}{#if stages[info.dns]}
        · DNS · {stages[info.dns]}{/if}
    </p>
    {#if info.authMS || info.dnsMS || info.fetchMS || info.transportMS}
      <p>
        {#if info.transportMS}平台往返 {info.transportMS} 毫秒
        {/if}{#if info.authMS}授权 {info.authMS} 毫秒
        {/if}{#if info.dnsMS}DNS {info.dnsMS} 毫秒
        {/if}{#if info.fetchMS}目标请求 {info.fetchMS} 毫秒{/if}
      </p>
    {/if}
    {#if info.challenge}<p class="text-warning-fg">
        {info.confidence === 'confirmed' ? '已识别' : '疑似'}
        {providers[info.challenge] ?? '通用'} 安全验证页
      </p>{/if}
    {#if info.cooldown_until}<p>限流至 {date(info.cooldown_until)}</p>{/if}
    {#if info.retry_at}<p>最早复核时间 {date(info.retry_at)}</p>{/if}
  </div>
{/if}
