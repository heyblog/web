import { resolveAnchoredDialogLayout } from './blog-card-layout.shared.ts';

export function positionCard(panel: HTMLElement, card: HTMLElement, reflow = false) {
  const source = card.getBoundingClientRect();
  const viewport = { width: document.documentElement.clientWidth, height: window.innerHeight };
  panel.style.width = `${source.width}px`;
  panel.style.maxHeight = 'calc(100dvh - 2rem)';
  panel.style.minHeight = `min(${source.height}px, 100dvh - 2rem)`;
  const layout = resolveAnchoredDialogLayout({
    source,
    reflow,
    dialogHeight: panel.offsetHeight,
    viewport,
  });
  // An absolute top-layer popover follows the page as the reader scrolls.
  panel.style.left = `${layout.left + window.scrollX}px`;
  panel.style.top = `${layout.top + window.scrollY}px`;
  panel.style.width = `${layout.width}px`;
  panel.style.maxHeight = `${layout.maxHeight}px`;
}

// Measure before cancelling an in-flight animation so reversals start at the
// visible edge. Only the shell moves. Text keeps its natural size throughout.
export function animateCard(panel: HTMLElement, source: HTMLElement) {
  let motion: Animation | undefined;

  function stop() {
    motion?.cancel();
    motion = undefined;
    panel.removeAttribute('data-moving');
  }

  function move(close?: () => void) {
    const origin = source.getBoundingClientRect();
    const from = motion || close ? panel.getBoundingClientRect() : origin;
    stop();
    panel.toggleAttribute('data-closing', Boolean(close));
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      close?.();
      return;
    }
    const target = panel.getBoundingClientRect();
    const end = close ? origin : target;
    const frame = (box: DOMRect) => ({
      height: `${box.height}px`,
      transform: `translate(${box.left - target.left}px, ${box.top - target.top}px)`,
    });
    const style = getComputedStyle(panel);
    const duration = style.getPropertyValue(close ? '--motion-fast' : '--motion-base');
    panel.setAttribute('data-moving', '');
    const current = panel.animate([frame(from), frame(end)], {
      duration: Number.parseFloat(duration),
      easing: style.getPropertyValue(close ? '--ease-standard' : '--ease-out').trim(),
      fill: 'both',
    });
    motion = current;
    current.onfinish = () => {
      if (current !== motion) return;
      stop();
      close?.();
    };
  }
  return { move, stop };
}
