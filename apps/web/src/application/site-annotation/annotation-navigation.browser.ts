export interface AnnotationPrompt {
  title: string;
  message: string;
  action: string;
  recover?: boolean;
}

export function savePrompt(removesLinks: boolean, ineligible: boolean): AnnotationPrompt | null {
  if (!removesLinks && !ineligible) return null;
  return {
    title: removesLinks ? '更改分类并移除友链？' : '放弃不适用的改动？',
    message: [
      removesLinks && '所有入链和出链都会被移除，并保留一份快照供复核。',
      ineligible && '新分类下不适用的标注改动将被丢弃。',
    ]
      .filter(Boolean)
      .join(''),
    action: removesLinks ? '确认移除友链' : '放弃改动并保存',
  };
}

export function protectAnnotationExit(
  readState: () => { busy: boolean; dirty: boolean },
  discard: () => Promise<boolean>,
) {
  let confirming = false;
  let resubmitting = false;
  function guard(event: Event, proceed: () => void) {
    const { busy, dirty } = readState();
    if (resubmitting || (!busy && !dirty)) return;
    event.preventDefault();
    if (busy || confirming) return;
    confirming = true;
    void discard().then((approved) => {
      confirming = false;
      if (!approved) return;
      proceed();
    });
  }
  function onClick(event: MouseEvent) {
    if (
      event.defaultPrevented ||
      event.button !== 0 ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey ||
      event.altKey ||
      !(event.target instanceof Element)
    )
      return;
    const link = event.target.closest<HTMLAnchorElement>('a[href]');
    if (!link || link.hasAttribute('download') || (link.target && link.target !== '_self')) return;
    const destination = URL.parse(link.href);
    if (!destination || !['http:', 'https:'].includes(destination.protocol)) return;
    if (
      destination.hash &&
      destination.origin === location.origin &&
      destination.pathname === location.pathname &&
      destination.search === location.search
    )
      return;
    guard(event, () => location.assign(destination.href));
  }
  function onSubmit(event: SubmitEvent) {
    const form = event.target;
    if (
      event.defaultPrevented ||
      !(form instanceof HTMLFormElement) ||
      form.action !== location.origin + '/api/web/auth/logout'
    )
      return;
    guard(event, () => {
      resubmitting = true;
      try {
        form.requestSubmit();
      } finally {
        resubmitting = false;
      }
    });
  }
  document.addEventListener('click', onClick, true);
  document.addEventListener('submit', onSubmit, true);
  return () => {
    document.removeEventListener('click', onClick, true);
    document.removeEventListener('submit', onSubmit, true);
  };
}
