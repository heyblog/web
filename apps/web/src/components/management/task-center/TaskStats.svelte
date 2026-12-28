<script lang="ts">
  import { onMount } from 'svelte';

  import type { Statistics } from '@/api/task-center/observability.types';
  import { taskAPI } from '@/api/task-center/task-center.browser';
  import { type TaskQuery, taskQuery } from '@/api/task-center/tasks.types';
  import { kindLabels } from '@/application/task-center/model';
  import { TaskPage } from '@/application/task-center/page.svelte';
  import { localInput } from '@/application/task-center/run-query';

  import PageFeedback from './PageFeedback.svelte';
  import { buttonClass, fieldClass, inputClass } from './styles';
  const columns = [
    ['authorized', '授权'],
    ['sent', '报告发送'],
    ['received', '收到结果'],
    ['succeeded', '成功'],
    ['failed', '失败'],
    ['unknown', '未知'],
    ['duration_ms', '耗时（毫秒）'],
    ['retries', '自动重试次数'],
    ['redirects', '重定向跳数'],
    ['fallbacks', '备用目标数'],
  ] as const;
  let platform = $state(''),
    kind = $state(''),
    from = $state(''),
    to = $state('');
  let query: TaskQuery = {};
  let filtered = $state(false);
  let stats = $state.raw<Statistics[]>([]);
  const page = new TaskPage(async () => {
    const { kind, from, to } = query;
    stats = (await taskAPI.stats({ kind, from, to })).filter(
      (row) => !query.platform || row.platform === query.platform,
    );
  });
  onMount(() => {
    const params = new URLSearchParams(window.location.search);
    platform = params.get('platform') ?? '';
    kind = params.get('kind') ?? '';
    query = { platform, kind, from: params.get('from') ?? '', to: params.get('to') ?? '' };
    from = localInput(query.from);
    to = localInput(query.to);
    filtered = !!(kind || platform || from || to);
    void page.refresh();
  });
</script>

<div class="grid min-w-0 gap-6">
  <PageFeedback {page} />
  <form
    class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4"
    onsubmit={(event) => {
      event.preventDefault();
      window.location.assign(
        '/tasks/stats' +
          taskQuery({
            platform,
            kind,
            from: from ? new Date(from).toISOString() : '',
            to: to ? new Date(to).toISOString() : '',
          }),
      );
    }}
  >
    <label class={fieldClass}>
      平台<select class={inputClass} bind:value={platform}>
        <option value="">全部平台</option><option value="CF">Cloudflare</option><option value="EO">
          EdgeOne
        </option>
      </select>
    </label>
    <label class={fieldClass}>
      类型<select class={inputClass} bind:value={kind}>
        <option value="">全部类型</option>
        {#each Object.entries(kindLabels) as [value, label] (value)}<option {value}>
            {label}
          </option>{/each}
      </select>
    </label>
    <label class={fieldClass}>
      开始时间<input
        class={inputClass}
        type="datetime-local"
        bind:value={from}
        max={to || undefined}
      />
    </label>
    <label class={fieldClass}>
      结束时间<input
        class={inputClass}
        type="datetime-local"
        bind:value={to}
        min={from || undefined}
      />
    </label>
    <button class={`${buttonClass} w-fit`} disabled={page.busy}>筛选统计</button>
  </form>
  {#if page.loaded}
    {#if stats.length}
      <div class="min-w-0 overflow-x-auto">
        <table class="block w-full text-left text-sm sm:table">
          <thead class="sr-only border-b border-line text-xs text-fg-muted sm:not-sr-only">
            <tr>
              <th class="px-4 py-3 font-medium whitespace-nowrap" scope="col">平台 / 类型</th>
              {#each columns as [key, label] (key)}
                <th class="px-4 py-3 font-medium whitespace-nowrap" scope="col">{label}</th>
              {/each}
            </tr>
          </thead>
          <tbody class="block sm:table-row-group">
            {#each stats as stat (`${stat.platform}-${stat.kind}`)}
              <tr
                class="grid grid-cols-2 gap-3 border-b border-line py-4 sm:table-row sm:even:bg-subtle/50"
              >
                <th class="col-span-2 font-medium whitespace-nowrap sm:px-4 sm:py-3" scope="row">
                  {stat.platform} / {kindLabels[stat.kind] ?? '历史请求'}
                </th>
                {#each columns as [key, label] (key)}
                  <td class="grid gap-1 tabular-nums sm:table-cell sm:px-4 sm:py-3">
                    <span aria-hidden="true" class="text-xs text-fg-muted sm:hidden">
                      {label}
                    </span>{stat[key]}
                  </td>
                {/each}
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="py-8 text-sm text-fg-muted">
        {filtered ? '暂无符合筛选条件的请求。' : '暂无请求统计。'}
      </p>
    {/if}
  {/if}
</div>
