import { tick } from 'svelte';

// Restore once, after the first successful render. A later poll must not move focus.
export function rememberTaskPosition() {
  const state: unknown = history.state;
  const scroll =
    state && typeof state === 'object' && 'taskScroll' in state ? state.taskScroll : undefined;
  const hash = typeof scroll === 'number' ? '' : location.hash;
  const save = () => history.replaceState({ ...history.state, taskScroll: window.scrollY }, '');
  window.addEventListener('pagehide', save);
  let pending = true;
  return {
    hash,
    async restore(page?: number) {
      if (!pending) return;
      pending = false;
      if (page !== undefined) {
        const url = new URL(location.href);
        if (page > 1) url.searchParams.set('page', String(page));
        else url.searchParams.delete('page');
        if (url.href !== location.href) history.replaceState(history.state, '', url);
      }
      await tick();
      if (typeof scroll === 'number') {
        window.scrollTo(0, scroll);
        return;
      }
      const anchor = hash.slice(1);
      if (!/^(?:run|schedules|configs)-/u.test(anchor)) return;
      const target = document.getElementById(anchor);
      if (!target) return;
      const section = anchor === 'run-content';
      target.scrollIntoView({ block: section ? 'start' : 'center' });
      target.querySelector<HTMLElement>(section ? '[aria-current]' : 'a[href]')?.focus({
        preventScroll: true,
      });
    },
    dispose() {
      window.removeEventListener('pagehide', save);
    },
  };
}
