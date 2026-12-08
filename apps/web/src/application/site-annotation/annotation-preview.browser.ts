const PREVIEW_WINDOW_NAME_PREFIX = 'heyblog-annotation-preview';
const PREVIEW_LINKED_KEY = 'heyblog:annotation:preview-linked';

let previewWindow: Window | null = null;
let previewWindowSequence = 0;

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

/**
 * 读取当前会话是否启用了右侧预览窗联动。
 *
 * @returns 是否处于联动状态。
 */
export function readPreviewLinkedPreference(): boolean {
  try {
    return window.sessionStorage.getItem(PREVIEW_LINKED_KEY) === '1';
  } catch {
    return false;
  }
}

/**
 * 写入当前会话的右侧预览窗联动偏好。
 *
 * @param linked 是否启用联动。
 */
export function writePreviewLinkedPreference(linked: boolean): void {
  try {
    if (linked) window.sessionStorage.setItem(PREVIEW_LINKED_KEY, '1');
    else window.sessionStorage.removeItem(PREVIEW_LINKED_KEY);
  } catch {
    // 忽略无痕模式或存储不可用
  }
}

/**
 * 检查当前记录的右侧预览窗是否仍处于打开状态。
 *
 * @returns 预览窗存在且未关闭时返回 true。
 */
export function isPreviewWindowOpen(): boolean {
  return Boolean(previewWindow && !previewWindow.closed);
}

/**
 * 在屏幕右侧打开预览窗口，绕开 iframe 嵌入限制。
 * 若此前已打开预览窗口，先关闭旧窗口再以新窗口名打开，避免跨站弹窗残留或与正在关闭的同名窗口冲突。
 *
 * @param url 要预览的 HTTP(S) 网址。
 * @param options 打开选项，支持指定是否聚焦到新窗口。
 * @returns 成功打开窗口时返回 true，否则返回 false。
 */
export function openPreviewWindow(url: string, options?: { focus?: boolean }): boolean {
  const target = url.trim();
  if (!/^https?:\/\//i.test(target)) return false;

  // 先关闭上一个博客的预览窗口，避免跨站导航失败或未复用时残留旧窗口
  closePreviewWindow({ preserveLinked: true });

  const { left, top, width, height } = screenGeometry();
  const features = `popup=yes,width=${width},height=${height},left=${left},top=${top},resizable=yes,scrollbars=yes`;
  // 使用递增窗口名，避免浏览器异步关闭旧窗口期间同名 window.open 命中正在关闭的窗口
  const windowName = `${PREVIEW_WINDOW_NAME_PREFIX}-${++previewWindowSequence}`;
  const opened = window.open(target, windowName, features);
  if (!opened) return false;
  previewWindow = opened;
  if (options?.focus) opened.focus();
  return true;
}

/**
 * 关闭当前右侧预览窗口。
 *
 * @param options 关闭选项；preserveLinked 为 true 时保留联动偏好，供切站或重开使用。
 */
export function closePreviewWindow(options?: { preserveLinked?: boolean }): void {
  if (previewWindow && !previewWindow.closed) {
    try {
      previewWindow.close();
    } catch {
      // 忽略窗口已被浏览器隔离或不可关闭时的异常
    }
  }
  previewWindow = null;
  if (!options?.preserveLinked) {
    writePreviewLinkedPreference(false);
  }
}
