// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref, watch } from 'vue';

const helpersSource = await readFile(new URL('../src/sync/compare-filters.ts', import.meta.url), 'utf8');
const helpersJS = ts.transpileModule(helpersSource, { compilerOptions: { module: ts.ModuleKind.ESNext } }).outputText;
const { compareOperators, filterInputType, filterValueCount, normalizeCompareFilters } =
  await import(`data:text/javascript;base64,${Buffer.from(helpersJS).toString('base64')}`);

const source = await readFile(new URL('../src/components/SyncCompareFilters.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const javascript = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
}).outputText.replace(/^import [^\n]*\n/gm, '');

// The component's `watch(draft, …, {deep: true})` clears the error on any edit.
// A reader edits on one frame and clicks save on a later one, so every edit is
// followed by a flush before save is called; otherwise the deferred watcher runs
// after save and wipes the message that save just produced.
async function flush() {
  for (let turn = 0; turn < 8; turn += 1) {
    await nextTick();
    await new Promise(resolve => setImmediate(resolve));
  }
}

function mount({ filters, loadColumns, save, objects = [{ source: 'app.t', kind: 'table' }] } = {}) {
  const props = reactive({
    name: '订单同步', engine: 'mysql', objects,
    filters: filters || {},
    loadColumns: loadColumns || (async () => [{ name: 'id', type: 'bigint' }]),
    save: save || (async () => {}),
  });
  const emitted = [];
  const scope = {
    exports: {}, computed, reactive, ref, watch, props,
    defineProps: () => props,
    defineEmits: () => (name, payload) => emitted.push(payload === undefined ? [name] : [name, payload]),
    JSON, Error, Promise,
    compareOperators, filterInputType, filterValueCount, normalizeCompareFilters,
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { props, read, emitted, scope };
}

test('an untouched draft cannot be saved', () => {
  const page = mount();
  assert.equal(page.read('dirty.value'), false);
});

test('adding a condition marks the draft dirty and editing keeps it dirty', async () => {
  const page = mount();
  page.read('add()');
  await flush();
  assert.equal(page.read('dirty.value'), true);
  assert.equal(page.read('rows.value.length'), 1);
  page.read('rows.value[0].column = "status"');
  await flush();
  assert.equal(page.read('dirty.value'), true);
});

test('changing the operator resets the value slots to the arity the operator needs', () => {
  const page = mount();
  page.read('add()');
  page.read('rows.value[0].values = ["1", "2", "3"]');
  page.read('rows.value[0].op = "between"; changeOperator(rows.value[0])');
  assert.equal(page.read('rows.value[0].values.length'), 2);
  page.read('rows.value[0].op = "is_null"; changeOperator(rows.value[0])');
  assert.equal(page.read('rows.value[0].values.length'), 0);
  page.read('rows.value[0].op = "eq"; changeOperator(rows.value[0])');
  assert.equal(page.read('rows.value[0].values.length'), 1);
});

test('a condition whose values do not match its operator is rejected on save', async () => {
  const saved = [];
  const page = mount({ save: async value => saved.push(value) });
  page.read('add()');
  await flush();
  page.read('rows.value[0].column = "id"; rows.value[0].op = "between"; rows.value[0].values = ["1"]');
  await flush();
  await page.read('save()');
  await flush();
  assert.equal(page.read('error.value'), 'app.t：请填写过滤值');
  assert.equal(saved.length, 0, 'an invalid draft never reaches the API');
  assert.equal(page.read('saving.value'), false, 'the saving flag clears after a rejection');
  assert.deepEqual(page.emitted, [], 'the dialog stays open so the reader can fix it');
});

test('a valid draft is normalized, saved and the dialog closes', async () => {
  const saved = [];
  const page = mount({ save: async value => saved.push(value) });
  page.read('add()');
  await flush();
  page.read('rows.value[0].column = " status "; rows.value[0].op = "eq"; rows.value[0].values = ["paid"]');
  await flush();
  await page.read('save()');
  await flush();
  assert.equal(saved.length, 1);
  assert.equal(saved[0]['app.t'][0].column, 'status', 'the column name is trimmed');
  assert.equal(page.read('error.value'), '');
  assert.deepEqual(page.emitted, [['close']]);
});

test('a rejected save keeps the draft and shows the reason', async () => {
  const page = mount({ save: async () => { throw new Error('任务正在校验，请稍后'); } });
  page.read('add()');
  await flush();
  page.read('rows.value[0].column = "id"; rows.value[0].op = "eq"; rows.value[0].values = ["1"]');
  await flush();
  await page.read('save()');
  await flush();
  assert.equal(page.read('error.value'), '任务正在校验，请稍后');
  assert.deepEqual(page.emitted, [], 'the dialog stays open');
  assert.equal(page.read('rows.value.length'), 1, 'the draft is not discarded');
});

test('switching the object reloads its columns and a late response cannot overwrite them', async () => {
  const pending = [];
  const page = mount({
    objects: [{ source: 'app.a', kind: 'table' }, { source: 'app.b', kind: 'table' }],
    loadColumns: source => new Promise(resolve => pending.push({ source, resolve })),
  });
  assert.equal(page.read('loading.value'), true);
  pending[0].resolve([{ name: 'a_id', type: 'int' }]);
  await flush();
  assert.equal(page.read('columns.value[0].name'), 'a_id');
  assert.equal(page.read('loading.value'), false);

  page.read('source.value = "app.b"');
  await nextTick();
  assert.equal(page.read('columns.value.length'), 0, 'the previous object fields are cleared immediately');
  assert.equal(page.read('loading.value'), true);
  pending[1].resolve([{ name: 'b_id', type: 'text' }]);
  await flush();
  assert.equal(page.read('columns.value[0].name'), 'b_id');

  page.read('source.value = "app.a"');
  await nextTick();
  pending[2].resolve([{ name: 'a_id', type: 'int' }]);
  await flush();
  assert.equal(page.read('columns.value[0].name'), 'a_id');
});

test('a failed field read is explained and still allows manual column entry', async () => {
  const page = mount({ loadColumns: async () => { throw new Error('连接超时'); } });
  await flush();
  assert.match(page.read('columnError.value'), /字段列表读取失败，可手动填写源字段名：连接超时/);
  assert.equal(page.read('loading.value'), false);
  page.read('add()');
  await flush();
  page.read('rows.value[0].column = "id"; rows.value[0].op = "eq"; rows.value[0].values = ["1"]');
  assert.equal(page.read('dirty.value'), true, 'a missing field list does not block authoring a condition');
});

test('value inputs follow the column type and round-trip a space-separated timestamp', async () => {
  const page = mount({ loadColumns: async () => [{ name: 'created', type: 'datetime' }, { name: 'amount', type: 'decimal' }] });
  await flush();
  assert.equal(page.read('columns.value.length'), 2, 'both columns are loaded before typing');
  page.read('add()');
  await flush();
  page.read('rows.value[0].column = "created"');
  assert.equal(page.read('valueType(rows.value[0])'), 'datetime-local');
  page.read('rows.value[0].values = ["2026-11-26 14:07:08"]');
  assert.equal(page.read('displayValue(rows.value[0], 0)'), '2026-11-26T14:07:08', 'the input needs a T separator');
  // A datetime input emits a T-separated value; the wire format keeps a space.
  page.read('setValue(rows.value[0], 0, { target: { value: "2026-11-26T14:07:08" } })');
  assert.equal(page.read('rows.value[0].values[0]'), '2026-11-26 14:07:08', 'the wire format keeps a space');
  page.read('rows.value[0].column = "amount"');
  assert.equal(page.read('valueType(rows.value[0])'), 'text');
  page.read('setValue(rows.value[0], 0, { target: { value: "12.50" } })');
  assert.equal(page.read('rows.value[0].values[0]'), '12.50', 'a plain column is written verbatim');
});
