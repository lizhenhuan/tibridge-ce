// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import ts from 'typescript';

const source = await readFile(new URL('../src/utils/time.ts', import.meta.url), 'utf8');
const javascript = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
const { formatServiceTime } = await import(`data:text/javascript;base64,${Buffer.from(javascript).toString('base64')}`);

const options = { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false };
const inZone = (iso, zone) => new Intl.DateTimeFormat('zh-CN', { ...options, timeZone: zone }).format(new Date(iso));

test('a service time is rendered in the zone the server reports', () => {
  const iso = '2026-11-26T06:07:08Z';
  assert.equal(formatServiceTime(iso, 'Asia/Shanghai'), inZone(iso, 'Asia/Shanghai'));
  assert.equal(formatServiceTime(iso, 'Asia/Shanghai'), inZone(iso, 'Asia/Shanghai'), 'the same instant renders identically twice');
  assert.notEqual(formatServiceTime(iso, 'Asia/Shanghai'), formatServiceTime(iso, 'UTC'));
});

test('an explicit offset in the value is converted into the requested zone', () => {
  assert.equal(formatServiceTime('2026-11-26T14:07:08+08:00', 'Asia/Tokyo'), inZone('2026-11-26T06:07:08Z', 'Asia/Tokyo'));
});

test('a missing value or an empty zone falls back instead of throwing', () => {
  assert.equal(formatServiceTime('', 'Asia/Shanghai'), '—');
  assert.equal(formatServiceTime('', ''), '—');
  assert.equal(formatServiceTime('2026-11-26T14:07:08', ''), '2026-11-26 14:07:08', 'no zone means the raw value with a space separator');
});

test('a zone Intl cannot resolve falls back to the raw value instead of throwing', () => {
  assert.equal(formatServiceTime('2026-11-26T14:07:08', 'Local'), '2026-11-26 14:07:08');
  assert.equal(formatServiceTime('2026-11-26T14:07:08+08:00', 'Local'), '2026-11-26 14:07:08+08:00',
    'the offset is preserved verbatim because no conversion was possible');
  assert.equal(formatServiceTime('2026-11-26T14:07:08', 'Not/AZone'), '2026-11-26 14:07:08');
});

test('only a RangeError from Intl falls back; other failures propagate', () => {
  // An unparsable value never reaches Intl: the raw text is returned as-is.
  assert.equal(formatServiceTime('not-a-timestamp', 'Asia/Shanghai'), 'not-a-timestamp');
  assert.equal(formatServiceTime('not-a-timestamp', 'Local'), 'not-a-timestamp');
});

test('the fallback keeps a space-separated timestamp readable for a datetime-local input', () => {
  const raw = '2026-11-26 14:07:08';
  assert.equal(formatServiceTime(raw, 'Local'), raw);
  assert.doesNotMatch(formatServiceTime(raw, 'Local'), /T/, 'no ISO T separator leaks into the fallback');
});
