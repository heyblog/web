<script lang="ts">
  import { tick, untrack } from 'svelte';

  import type {
    ComponentOption,
    ProgramDependencyOption,
  } from '@/api/site-submission/site-submission.types';
  import type { ProgramDraft } from '@/application/site-submission/site-submission.browser';
  import { matchesSubmissionOption } from '@/application/site-submission/site-submission.search';

  import TechnologyPicker from './TechnologyPicker.svelte';

  interface Props {
    program: ProgramDraft;
    options: readonly ComponentOption[];
    dependencyRelations: readonly ProgramDependencyOption[];
    privateProgramID: string;
    unavailable?: boolean;
    allowClear?: boolean;
    allowCustom?: boolean;
  }

  type PickerMode = 'search' | 'custom' | 'other';
  type CustomProgramDraft = Extract<ProgramDraft, { kind: 'custom' }>;

  let {
    program = $bindable(),
    options,
    dependencyRelations,
    privateProgramID,
    unavailable = false,
    allowClear = false,
    allowCustom = true,
  }: Props = $props();
  const initialProgram = untrack(() => program);
  let query = $state('');
  let searchInput = $state<HTMLInputElement>();
  const mode: PickerMode = $derived(
    program.kind === 'custom' ? 'custom' : program.kind === 'other' ? 'other' : 'search',
  );
  let customDraft = $state<CustomProgramDraft>(
    initialProgram.kind === 'custom'
      ? cloneCustom(initialProgram)
      : {
          kind: 'custom',
          name: '',
          isOpenSource: null,
          homepageURL: '',
          repositoryURL: '',
          dependencies: [],
        },
  );
  const dependencyLabels = {
    FRAMEWORK: '框架',
    LANGUAGE: '语言',
    RUNTIME: '运行时',
    OTHER: '其他',
  } as const;
  let filtered = $derived(
    options.filter(
      (option) => option.id !== privateProgramID && matchesSubmissionOption(query, option.name),
    ),
  );

  function cloneCustom(program: CustomProgramDraft): CustomProgramDraft {
    return { ...program, dependencies: program.dependencies.map((item) => ({ ...item })) };
  }

  function rememberCustom(): void {
    if (program.kind === 'custom') customDraft = cloneCustom(program);
  }

  function chooseOther(): void {
    rememberCustom();
    const option = options.find((item) => item.id === privateProgramID);
    if (!option) return;
    program = { kind: 'other', id: option.id, name: '其他' };
  }

  function chooseExisting(option: ComponentOption): void {
    const dependencies = dependencyRelations
      .filter((item) => item.program_id === option.id)
      .map((item) => ({
        id: item.component_id,
        name:
          options.find((candidate) => candidate.id === item.component_id)?.name ??
          item.component_id,
        role: item.role,
      }));
    program = { kind: 'existing', id: option.id, name: option.name, dependencies };
    query = '';
  }

  function chooseCustom(): void {
    if (!customDraft.name.trim() && query.trim()) customDraft.name = query.trim();
    program = cloneCustom(customDraft);
  }

  async function returnToSearch(): Promise<void> {
    rememberCustom();
    program = { kind: 'none' };
    await tick();
    searchInput?.focus();
  }

  function setOpenSource(value: string): void {
    if (program.kind === 'custom') program.isOpenSource = value === '' ? null : value === 'true';
  }
</script>

<section data-field-group="program" class="grid min-w-0 gap-4">
  <div>
    <h2 class="text-xl font-semibold">站点程序</h2>
    <p class="mt-1 text-sm text-pretty text-fg-muted">搜索已有程序，或选择程序类型。</p>
  </div>

  <div class="grid min-w-0 items-start gap-4">
    <div class="grid gap-2 min-[400px]:grid-cols-2" aria-label="程序类型">
      <button
        class="min-h-11 rounded-md border px-3 text-sm sm:min-h-10"
        class:border-primary={mode === 'custom'}
        class:bg-tint={mode === 'custom'}
        class:border-line={mode !== 'custom'}
        type="button"
        aria-pressed={mode === 'custom'}
        disabled={unavailable || !allowCustom}
        onclick={chooseCustom}
      >
        自定义程序
      </button>
      <button
        class="min-h-11 rounded-md border px-3 text-sm sm:min-h-10"
        class:border-primary={mode === 'other'}
        class:bg-tint={mode === 'other'}
        class:border-line={mode !== 'other'}
        type="button"
        aria-pressed={mode === 'other'}
        disabled={!privateProgramID}
        onclick={chooseOther}
      >
        其他
      </button>
    </div>

    <div class="grid min-w-0 gap-3">
      {#if mode === 'search'}<label class="grid min-w-0 gap-2 text-sm" for="program-search">
          选择已有程序<input
            id="program-search"
            name="program-search"
            class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3 disabled:cursor-not-allowed disabled:border-line disabled:bg-subtle disabled:text-fg-muted"
            bind:this={searchInput}
            bind:value={query}
            disabled={unavailable || mode !== 'search'}
            autocomplete="off"
            placeholder="WordPress、Typecho、Astro…"
          />
        </label>{/if}

      {#if mode === 'search'}
        {#if query.trim()}<div
            class="grid max-h-80 min-w-0 overflow-y-auto overscroll-contain rounded-sm border border-line p-1"
          >
            {#each filtered as option (option.id)}<button
                class="min-h-11 rounded-sm px-3 text-left text-sm wrap-anywhere hover:bg-subtle"
                type="button"
                onclick={() => chooseExisting(option)}
              >
                {option.name}
              </button>{/each}
            {#if filtered.length === 0}<p class="p-3 text-sm text-fg-muted">
                没有匹配的站点程序
              </p>{/if}
          </div>{/if}
        {#if program.kind === 'existing'}<div class="rounded-sm border border-line bg-subtle p-4">
            <p class="font-semibold wrap-anywhere">{program.name}</p>
            {#if program.dependencies.length}<p class="mt-2 text-sm wrap-anywhere text-fg-muted">
                目录技术栈：{program.dependencies
                  .map((item) => `${item.name}（${dependencyLabels[item.role]}）`)
                  .join('、')}
              </p>{/if}
            {#if allowClear && !unavailable}
              <button
                class="mt-3 min-h-11 rounded-sm border border-line-strong px-3 text-sm font-medium hover:bg-surface"
                type="button"
                onclick={returnToSearch}
              >
                清除所选程序
              </button>
            {/if}
          </div>{/if}
      {:else if program.kind === 'custom'}
        <div class="grid min-w-0 gap-4 rounded-md border border-line p-4">
          <div class="flex flex-wrap items-center justify-between gap-3 border-b border-line pb-3">
            <strong>自定义程序</strong>
            <button
              class="min-h-11 rounded-sm border border-line-strong px-3 text-sm font-medium hover:bg-subtle"
              type="button"
              onclick={returnToSearch}
            >
              返回选择已有程序
            </button>
          </div>
          <p id="program-name-help" class="text-xs text-fg-muted">程序名称必填，最多 128 字节。</p>
          <p id="program-links-help" class="text-xs text-fg-muted">
            官网和代码仓库至少填写一个有效的 HTTP 或 HTTPS 地址。
          </p>
          <div class="grid min-w-0 gap-4 sm:grid-cols-2" data-field-group="program.links">
            <label class="grid min-w-0 gap-2 text-sm">
              程序名称<input
                class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3"
                bind:value={program.name}
                name="program.name"
                required
                data-max-bytes="128"
                aria-describedby="program-name-help"
              />
            </label>
            <label class="grid min-w-0 gap-2 text-sm">
              开源状态<select
                class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3"
                name="program.openSource"
                required
                value={program.isOpenSource === null ? '' : String(program.isOpenSource)}
                onchange={(event) => setOpenSource(event.currentTarget.value)}
              >
                <option value="">请选择</option><option value="true">开源</option><option
                  value="false"
                >
                  不开源
                </option>
              </select>
            </label>
            <label class="grid min-w-0 gap-2 text-sm">
              官网<input
                class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3"
                bind:value={program.homepageURL}
                name="program.homepageURL"
                data-validation="http-url"
                aria-describedby="program-links-help"
              />
            </label>
            <label class="grid min-w-0 gap-2 text-sm">
              代码仓库<input
                class="min-h-11 min-w-0 rounded-sm border border-line-strong bg-surface px-3"
                bind:value={program.repositoryURL}
                name="program.repositoryURL"
                data-validation="http-url"
                aria-describedby="program-links-help"
              />
            </label>
          </div>
          <TechnologyPicker bind:dependencies={program.dependencies} {options} role="FRAMEWORK" />
          <TechnologyPicker bind:dependencies={program.dependencies} {options} role="LANGUAGE" />
        </div>
      {:else}
        <div class="grid min-w-0 gap-3 rounded-md border border-line bg-subtle p-4">
          <strong>已选择其他</strong>
          <button
            class="min-h-11 w-fit rounded-sm border border-line-strong bg-surface px-3 text-sm font-medium hover:bg-subtle"
            type="button"
            onclick={returnToSearch}
          >
            返回选择已有程序
          </button>
        </div>
      {/if}
    </div>
  </div>
</section>
