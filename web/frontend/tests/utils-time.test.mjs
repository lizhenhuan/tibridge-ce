// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const source = await readFile(new URL('../src/utils/time.ts', import.meta.url), 'utf8');
const javascript = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext } }).outputText;
const { formatSystemTime } = await import(`data:text/javascript;base64,${Buffer.from(javascript).toString('base64')}`);

const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const inZone = (iso, options) =>
  new Intl.DateTimeFormat('zh-CN', { hour12: false, timeZone: zone, ...options }).format(new Date(iso));

test('a timestamp is rendered in the browser zone with second precision', () => {
  const iso = '2026-11-26T06:07:08Z';
  const expected = inZone(iso, {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
  });
  assert.equal(formatSystemTime(iso), expected);
  assert.equal(formatSystemTime(iso), formatSystemTime(iso), 'the same instant renders identically twice');
});

test('an empty, null or blank value falls back instead of throwing', () => {
  assert.equal(formatSystemTime(undefined), '—');
  assert.equal(formatSystemTime(null), '—');
  assert.equal(formatSystemTime(''), '—');
  assert.equal(formatSystemTime('   '), '   ', 'only a missing value falls back; a blank string is returned as-is');
  assert.equal(formatSystemTime(undefined, '尚未报告'), '尚未报告');
  assert.equal(formatSystemTime(null, '等待引擎'), '等待引擎');
});

test('an unparsable value is shown verbatim rather than as Invalid Date', () => {
  assert.equal(formatSystemTime('not-a-timestamp'), 'not-a-timestamp');
  assert.equal(formatSystemTime('2026-13-45T99:99:99Z'), '2026-13-45T99:99:99Z');
  assert.doesNotMatch(formatSystemTime('not-a-timestamp'), /Invalid/);
});

test('a value with an explicit offset is converted, not echoed', () => {
  const withOffset = '2026-11-26T14:07:08+08:00';
  assert.equal(formatSystemTime(withOffset), formatSystemTime('2026-11-26T06:07:08Z'));
  assert.notEqual(formatSystemTime(withOffset), withOffset);
});

test('a date-only value still resolves to a real instant', () => {
  const expected = inZone('2026-11-26T00:00:00Z', {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit',
  });
  assert.equal(formatSystemTime('2026-11-26'), expected);
});
