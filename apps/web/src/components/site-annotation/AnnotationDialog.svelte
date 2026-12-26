<script lang="ts">
  import { onDestroy, tick } from 'svelte';

  import type { AnnotationPrompt } from '@/application/site-annotation/annotation-navigation.browser';

  import { buttonClass, primaryClass } from './annotation.styles';

  type Choice = 'cancel' | 'discard' | 'accept';
  let dialog: HTMLDialogElement;
  let prompt = $state.raw<AnnotationPrompt>();
  let resolve: ((choice: Choice) => void) | undefined;

  export async function ask(value: AnnotationPrompt): Promise<Choice> {
    if (resolve) return 'cancel';
    const answer = new Promise<Choice>((done) => {
      resolve = done;
    });
    prompt = value;
    await tick();
    if (dialog?.isConnected) dialog.showModal();
    return answer;
  }

  function finish(choice: Choice) {
    dialog?.close();
    resolve?.(choice);
    resolve = undefined;
  }
  onDestroy(() => finish('cancel'));
</script>

<dialog
  bind:this={dialog}
  class="m-auto max-h-[calc(100dvh-2rem)] w-[min(calc(100%-2rem),30rem)] rounded-md border border-line bg-surface p-0 text-fg shadow-md backdrop:bg-overlay"
  aria-modal="true"
  aria-labelledby="annotation-confirm-title"
  aria-describedby="annotation-confirm-message"
  onkeydown={(event) => {
    if (event.key === 'Escape' && !event.isComposing) {
      event.preventDefault();
      if (!event.repeat) finish('cancel');
    }
  }}
  oncancel={(event) => {
    event.preventDefault();
    finish('cancel');
  }}
  onclick={(event) => {
    if (event.target === dialog) finish('cancel');
  }}
>
  <div class="grid gap-5 p-6">
    <div class="grid gap-2">
      <h2 id="annotation-confirm-title" class="text-lg font-semibold">{prompt?.title}</h2>
      <p id="annotation-confirm-message" class="text-sm text-fg-muted">{prompt?.message}</p>
    </div>
    <div class="flex flex-wrap justify-end gap-3">
      <button class={buttonClass} type="button" onclick={() => finish('cancel')}>取消</button>
      {#if prompt?.recover}
        <button class={buttonClass} type="button" onclick={() => finish('discard')}>
          丢弃草稿
        </button>
      {/if}
      <button
        class={prompt?.recover
          ? primaryClass
          : 'inline-flex min-h-11 items-center justify-center rounded-md bg-danger-solid px-4 text-sm font-medium text-primary-fg sm:min-h-10'}
        type="button"
        onclick={() => finish('accept')}
      >
        {prompt?.action}
      </button>
    </div>
  </div>
</dialog>

<style>
  @media (prefers-reduced-motion: no-preference) {
    dialog,
    dialog::backdrop {
      opacity: 0;
      transition:
        opacity var(--motion-fast) var(--ease-out),
        scale var(--motion-fast) var(--ease-out),
        overlay var(--motion-fast) allow-discrete,
        display var(--motion-fast) allow-discrete;
    }

    dialog {
      scale: 0.96;
    }

    dialog[open],
    dialog[open]::backdrop {
      opacity: 1;
      scale: 1;
      transition-duration: var(--motion-base);
    }

    @starting-style {
      dialog[open],
      dialog[open]::backdrop {
        opacity: 0;
      }

      dialog[open] {
        scale: 0.96;
      }
    }
  }
</style>
