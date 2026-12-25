/**
 * 计算屏幕右侧预览弹窗的位置与尺寸。
 *
 * @returns 右侧弹窗的几何坐标与宽高。
 */
function screenGeometry(): { left: number; top: number; width: number; height: number } {
  const screenObj = window.screen as Screen & { availLeft?: number; availTop?: number };
  const availLeft = typeof screenObj.availLeft === 'number' ? screenObj.availLeft : 0;
  const availTop = typeof screenObj.availTop === 'number' ? screenObj.availTop : 0;
  const availWidth = Math.max(window.screen.availWidth || window.outerWidth || 1280, 800);
  const availHeight = Math.max(window.screen.availHeight || window.outerHeight || 800, 600);
  const width = Math.max(Math.round(availWidth * 0.52), 560);
  const left = availLeft + Math.max(availWidth - width, 0);
  return { left, top: availTop, width, height: availHeight };
}

export function createAnnotationPreview() {
  let current: { popup: Window; launcher: HTMLIFrameElement } | null = null;

  function close() {
    if (!current) return;
    const { popup, launcher } = current;
    current = null;
    try {
      if (!popup.closed) popup.close();
    } catch {
      // 外站的隔离策略可能已切断窗口引用。
    } finally {
      launcher.remove();
    }
  }

  function open(url: string, trigger: 'manual' | 'linked') {
    const target = URL.parse(url.trim());
    if (!target || !['http:', 'https:'].includes(target.protocol)) {
      close();
      return 'invalid';
    }

    // 被隔离的窗口也会报告 closed。只有用户主动操作时才允许创建窗口。
    if (current?.popup.closed) close();
    if (current) {
      try {
        current.popup.location.replace(target.href);
      } catch {
        close();
        return 'disconnected';
      }
    } else {
      if (trigger === 'linked') return 'disconnected';
      const { left, top, width, height } = screenGeometry();
      const features = `popup=yes,width=${width},height=${height},left=${left},top=${top},resizable=yes,scrollbars=yes`;
      // 让空白子框架作为 opener，避免将标注页直接暴露给外站。
      const launcher = window.document.createElement('iframe');
      launcher.hidden = true;
      window.document.body.append(launcher);
      try {
        const popup = launcher.contentWindow?.open(target.href, '_blank', features);
        if (!popup) return 'blocked';
        current = { popup, launcher };
      } catch {
        return 'blocked';
      } finally {
        if (!current) launcher.remove();
      }
    }
    if (trigger === 'manual') current.popup.focus();
    return 'opened';
  }

  return { open, close };
}
