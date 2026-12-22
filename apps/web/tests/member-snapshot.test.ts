import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import test from 'node:test';

import { parseMemberSnapshot } from '../src/content-sources.ts';

const member = { id: 'Editor', title: 'Editor', description: 'Writes documentation' };

function snapshot(json: string) {
  const data = Buffer.from(json);
  const digest = createHash('sha256').update(data).digest('hex');
  const ref = `commit=${'a'.repeat(40)}\nsha256=${digest}\n`;
  return { data, ref };
}

test('loads a pinned roster and rejects floating refs and changes to the exported bytes', () => {
  const { data, ref } = snapshot(JSON.stringify([member]));
  assert.deepEqual(parseMemberSnapshot(data, ref), [{ ...member, tags: [], status: 'ACTIVE' }]);
  assert.throws(
    () => parseMemberSnapshot(data, ref.replace('a'.repeat(40), 'main')),
    /members\.ref/u,
  );
  assert.throws(() => parseMemberSnapshot(Buffer.from(`${data}\n`), ref), /does not match/u);
});

test('a matching digest cannot bypass member validation', () => {
  const invalid: [string, RegExp][] = [
    ['{', /Invalid JSON/u],
    ['[]', /root/u],
    [JSON.stringify([{ id: 'Editor' }]), /0\.title/u],
    [JSON.stringify([{ ...member, id: ' Editor' }]), /0\.id/u],
    [JSON.stringify([{ ...member, status: 'UNKNOWN' }]), /0\.status/u],
    [JSON.stringify([member, { ...member, id: 'editor' }]), /Duplicate member ID/u],
  ];
  for (const [json, expected] of invalid) {
    const { data, ref } = snapshot(json);
    assert.throws(() => parseMemberSnapshot(data, ref), expected);
  }
});
