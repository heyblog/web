import assert from 'node:assert/strict';
import test from 'node:test';

import {
  closePreviewWindow,
  isPreviewWindowOpen,
  openPreviewWindow,
  readPreviewLinkedPreference,
  writePreviewLinkedPreference,
} from '../src/application/site-annotation/annotation-preview.browser.ts';

interface FakePopup {
  closed: boolean;
  closeCalls: number;
  focusCalls: number;
  close(): void;
  focus(): void;
}

/**
 * 创建可追踪关闭与聚焦调用的假弹窗对象。
 *
 * @returns 假弹窗实例。
 */
function createFakePopup(): FakePopup {
  return {
    closed: false,
    closeCalls: 0,
    focusCalls: 0,
    close() {
      this.closeCalls += 1;
      this.closed = true;
    },
    focus() {
      this.focusCalls += 1;
    },
  };
}

/**
 * 为预览窗口单测安装模拟的全局 window 对象，并在结束时恢复。
 *
 * @param onOpen 拦截 window.open 调用并返回假弹窗或 null。
 * @returns 恢复全局 window 的清理函数。
 */
function stubBrowserWindow(
  onOpen: (url: string, target: string, features: string) => FakePopup | null,
): () => void {
  const previousWindow = globalThis.window;
  const storage = new Map<string, string>();
  const fakeWindow = {
    screen: { availLeft: 0, availTop: 0, availWidth: 1600, availHeight: 900 },
    outerWidth: 1600,
    outerHeight: 900,
    sessionStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => {
        storage.set(key, value);
      },
      removeItem: (key: string) => {
        storage.delete(key);
      },
    },
    open: (url: string, target: string, features: string) =>
      onOpen(url, target, features) as unknown as Window | null,
  };
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    writable: true,
    value: fakeWindow,
  });
  return () => {
    closePreviewWindow();
    Object.defineProperty(globalThis, 'window', {
      configurable: true,
      writable: true,
      value: previousWindow,
    });
  };
}

test('opening a next blog closes the previous preview window and uses a fresh window name', () => {
  const popups: FakePopup[] = [];
  const calls: Array<{ url: string; target: string }> = [];
  const restore = stubBrowserWindow((url, target) => {
    calls.push({ url, target });
    const popup = createFakePopup();
    popups.push(popup);
    return popup;
  });
  try {
    writePreviewLinkedPreference(true);
    assert.equal(openPreviewWindow('https://first.example', { focus: true }), true);
    assert.equal(isPreviewWindowOpen(), true);
    assert.equal(popups[0]?.closed, false);
    assert.equal(popups[0]?.focusCalls, 1);

    assert.equal(openPreviewWindow('https://second.example', { focus: false }), true);
    assert.equal(popups[0]?.closeCalls, 1);
    assert.equal(popups[0]?.closed, true);
    assert.equal(popups[1]?.closed, false);
    assert.equal(popups[1]?.focusCalls, 0);
    assert.notEqual(calls[0]?.target, calls[1]?.target);
    assert.equal(readPreviewLinkedPreference(), true);
  } finally {
    restore();
  }
});

test('closing preview window on switch preserves linked preference while default close clears it', () => {
  const popups: FakePopup[] = [];
  const restore = stubBrowserWindow(() => {
    const popup = createFakePopup();
    popups.push(popup);
    return popup;
  });
  try {
    writePreviewLinkedPreference(true);
    assert.equal(openPreviewWindow('https://first.example'), true);

    closePreviewWindow({ preserveLinked: true });
    assert.equal(popups[0]?.closeCalls, 1);
    assert.equal(isPreviewWindowOpen(), false);
    assert.equal(readPreviewLinkedPreference(), true);

    assert.equal(openPreviewWindow('https://second.example'), true);
    closePreviewWindow();
    assert.equal(popups[1]?.closeCalls, 1);
    assert.equal(isPreviewWindowOpen(), false);
    assert.equal(readPreviewLinkedPreference(), false);
  } finally {
    restore();
  }
});

test('popup blocker failure after closing previous window does not leave the previous blog open', () => {
  let attempt = 0;
  const firstPopup = createFakePopup();
  const restore = stubBrowserWindow(() => {
    attempt += 1;
    return attempt === 1 ? firstPopup : null;
  });
  try {
    writePreviewLinkedPreference(true);
    assert.equal(openPreviewWindow('https://first.example'), true);
    assert.equal(openPreviewWindow('https://second.example'), false);
    assert.equal(firstPopup.closeCalls, 1);
    assert.equal(firstPopup.closed, true);
    assert.equal(isPreviewWindowOpen(), false);
    assert.equal(readPreviewLinkedPreference(), true);
  } finally {
    restore();
  }
});
