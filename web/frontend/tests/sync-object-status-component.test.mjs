// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, reactive, ref, watch } from 'vue';

const helpersSource = await readFile(new URL('../src/sync/object-status.ts', import.meta.url), 'utf8');
const helpersJS = ts.transpileModule(helpersSource, { compilerOptions: { module: ts.ModuleKind.ESNext } }).outputText;
const { isSnapshotting, objectStageName, objectStateName } = await import(`data:text/javascript;base64,${Buffer.from(helpersJS).toString('base64')}`);

const source = await readFile(new URL('../src/components/SyncObjectStatus.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const javascript = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
}).outputText.replace(/^import [^\n]*\n/gm, '');

function mount(report, { confirm = () => true } = {}) {
  const props = reactive({ report, taskState: 'running', canManage: true, busy: false });
  const confirmations = [];
  const emitted = [];
  const scope = {
    exports: {}, computed, reactive, ref, watch, props,
    defineProps: () => props,
    defineEmits: () => (name, payload) => emitted.push([name, payload]),
    window: { confirm: message => { confirmations.push(message); return confirm(message); } },
    isSnapshotting, objectStageName, objectStateName,
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { props, read, confirmations, emitted };
}

const object = (source, state, extra = {}) => ({ source, kind: 'table', target: source.toUpperCase(), state, ...extra });
const failed = name => object(name, 'failed', { reason: '目标表缺失', retry_pending: false });
const running = name => object(name, 'running', { stage: 'stream' });
const report = (objects, overrides = {}) => ({
  enabled: true,
  partial: objects.some(item => item.state === 'failed'),
  failed: objects.filter(item => item.state === 'failed').length,
  initializing: 0,
  running: objects.length,
  objects,
  ...overrides,
});

test('a partial report opens on the failed objects unless the reader already chose a filter', () => {
  const page = mount(report([failed('app.a'), running('app.b'), failed('app.c')]));
  assert.equal(page.read('filter.value'), 'failed');
  assert.equal(page.read('rows.value.length'), 2, 'only the failed objects are listed by default');
  assert.equal(page.read('rows.value.every(item => item.state === "failed")'), true);
});

test('a reader who picks a filter keeps it across report refreshes', () => {
  const page = mount(report([failed('app.a'), running('app.b')]));
  page.read('filter.value = "all"; filterTouched.value = true');
  page.props.report = report([failed('app.a'), running('app.b')]);
  assert.equal(page.read('filter.value'), 'all', 'a later partial report must not override the reader');
});

test('failed objects sort first so the reason is reachable without scrolling', () => {
  const objects = [running('app.1'), failed('app.2'), running('app.3'), failed('app.4')];
  const page = mount(report(objects, { partial: false }));
  assert.equal(page.read('rows.value.map(item => item.source).join(",")'), 'app.2,app.4,app.1,app.3');
  assert.equal(page.read('pages.value'), 1);
  page.read('filter.value = "failed"');
  assert.equal(page.read('rows.value.map(item => item.source).join(",")'), 'app.2,app.4', 'the failed filter shows both failures');
});

test('removing rows clamps the current page back into range', async () => {
  const many = Array.from({ length: 25 }, (_, index) => running(`app.${index}`));
  const page = mount(report(many));
  assert.equal(page.read('pages.value'), 3);
  page.read('page.value = 3');
  page.props.report = report(many.slice(0, 4));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(page.read('pages.value'), 1);
  assert.equal(page.read('page.value'), 1);
});

test('the header counts only real snapshot copies as full sync, not plain initialization', () => {
  const initializing = object('app.setup', 'initializing', { stage: 'setup' });
  const copying = object('app.copy', 'initializing', { stage: 'snapshot' });
  const page = mount(report([initializing, copying, running('app.live')]));
  assert.equal(page.read('snapshotting.value'), 1);
  assert.equal(page.read('awaitingReport.value'), 0);
  assert.equal(page.read('rows.value.length'), 3);
});

test('an unknown object state is counted as awaiting a report, not as running', () => {
  const page = mount(report([{ ...object('app.x', 'unknown'), stage: undefined }]));
  assert.equal(page.read('awaitingReport.value'), 1);
  assert.equal(page.read('snapshotting.value'), 0);
});

test('retry asks for confirmation and emits the failing source object', () => {
  const page = mount(report([failed('app.a')]));
  page.read('retry("app.a", "APP_A")');
  assert.equal(page.confirmations.length, 1);
  assert.match(page.confirmations[0], /app\.a/);
  assert.match(page.confirmations[0], /APP_A/);
  assert.deepEqual(page.emitted, [['retry', 'app.a']]);
});

test('a declined confirmation emits nothing', () => {
  const page = mount(report([failed('app.a')]), { confirm: () => false });
  page.read('retry("app.a", "APP_A")');
  assert.equal(page.confirmations.length, 1);
  assert.deepEqual(page.emitted, []);
});

test('a report timestamp is described as pending, invalid or localized', () => {
  const page = mount({ ...report([]), updated_at: undefined });
  assert.equal(page.read('updatedAt(undefined)'), '等待引擎首次报告');
  assert.equal(page.read('updatedAt("not-a-date")'), '时间不可确定');
  assert.match(page.read('updatedAt("2026-11-26T06:07:08Z")'), /\d{4}/);
});
