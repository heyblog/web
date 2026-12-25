import assert from 'node:assert/strict';
import test, { type TestContext } from 'node:test';

import { createAnnotationPreview } from '../src/application/site-annotation/annotation-preview.browser.ts';

function setup(t: TestContext) {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'window');
  const urls: string[] = [];
  const popup = {
    closed: false,
    close: t.mock.fn(() => {
      popup.closed = true;
    }),
    focus: t.mock.fn(),
    location: {
      replace: t.mock.fn((url: string) => {
        urls.push(url);
      }),
    },
  };
  const launcher = {
    hidden: false,
    contentWindow: {
      open: t.mock.fn((url: string): typeof popup | null => {
        popup.closed = false;
        urls.push(url);
        return popup;
      }),
    },
    remove: t.mock.fn(),
  };
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      screen: { availLeft: 0, availTop: 0, availWidth: 1600, availHeight: 900 },
      document: { createElement: () => launcher, body: { append: t.mock.fn() } },
    },
  });
  const preview = createAnnotationPreview();
  t.after(() => {
    preview.close();
    if (previous) Object.defineProperty(globalThis, 'window', previous);
    else Reflect.deleteProperty(globalThis, 'window');
  });
  return { preview, popup, urls, launcher, open: launcher.contentWindow.open };
}

test('linked navigation and manual friend previews reuse one popup and only manual actions focus it', (t) => {
  const { preview, popup, urls, launcher, open } = setup(t);
  assert.equal(preview.open('https://first.example', 'manual'), 'opened');
  assert.equal(launcher.hidden, true);
  assert.equal(preview.open('https://second.example', 'linked'), 'opened');
  assert.equal(popup.focus.mock.callCount(), 1);
  assert.equal(preview.open('https://second.example/links', 'manual'), 'opened');
  assert.equal(popup.focus.mock.callCount(), 2);
  assert.equal(open.mock.callCount(), 1);
  assert.deepEqual(urls, [
    'https://first.example/',
    'https://second.example/',
    'https://second.example/links',
  ]);
  assert.equal(popup.closed, false);
  preview.close();
  preview.close();
  assert.equal(popup.close.mock.callCount(), 1);
  assert.equal(launcher.remove.mock.callCount(), 1);
  assert.equal(preview.open('https://third.example', 'linked'), 'disconnected');
  assert.equal(open.mock.callCount(), 1);
});

test('a closed or COOP-detached window pauses automatic navigation until a manual reopen', (t) => {
  const { preview, popup, launcher, open } = setup(t);
  assert.equal(preview.open('https://first.example', 'linked'), 'disconnected');
  preview.open('https://first.example', 'manual');
  popup.closed = true;
  assert.equal(preview.open('https://second.example', 'linked'), 'disconnected');
  assert.equal(preview.open('https://third.example', 'linked'), 'disconnected');
  assert.equal(launcher.remove.mock.callCount(), 1);
  assert.equal(open.mock.callCount(), 1);
  assert.equal(preview.open('https://third.example', 'manual'), 'opened');
  assert.equal(preview.open('https://fourth.example', 'linked'), 'opened');
  assert.equal(open.mock.callCount(), 2);
});

test('a failed cross-origin navigation stops linking even if close also fails', (t) => {
  const { preview, popup, launcher, open } = setup(t);
  preview.open('https://first.example', 'manual');
  const denied = () => {
    throw new DOMException('Denied', 'SecurityError');
  };
  popup.location.replace.mock.mockImplementation(denied);
  popup.close.mock.mockImplementation(denied);
  assert.equal(preview.open('https://second.example', 'linked'), 'disconnected');
  assert.equal(preview.open('https://third.example', 'linked'), 'disconnected');
  assert.equal(open.mock.callCount(), 1);
  assert.equal(launcher.remove.mock.callCount(), 1);
});

test('blocked popup removes its launcher and does not retry automatically', (t) => {
  const { preview, launcher, open } = setup(t);
  open.mock.mockImplementationOnce(() => null);
  assert.equal(preview.open('https://first.example', 'manual'), 'blocked');
  assert.equal(launcher.remove.mock.callCount(), 1);
  assert.equal(preview.open('https://second.example', 'linked'), 'disconnected');
  assert.equal(open.mock.callCount(), 1);
});

test('invalid or unsupported destinations close the stale preview', (t) => {
  const { preview, popup, open } = setup(t);
  preview.open('https://first.example', 'manual');
  assert.equal(preview.open('https://', 'linked'), 'invalid');
  assert.equal(popup.closed, true);
  assert.equal(preview.open('ftp://files.example/', 'manual'), 'invalid');
  assert.equal(open.mock.callCount(), 1);
});
