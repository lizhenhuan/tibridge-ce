// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref } from 'vue';

const source = await readFile(new URL('../src/components/IntelligentSync.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const javascript = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
}).outputText.replace(/^import [^\n]*\n/gm, '')
  .replace(/import\.meta\.env\.VITE_API_BASE\s*\|\|\s*''/g, JSON.stringify(''))
  .replace(/import\.meta\.env\.VITE_API_BASE/g, JSON.stringify(''));

async function flush(turns = 6) {
  for (let turn = 0; turn < turns; turn += 1) {
    await nextTick();
    await new Promise(resolve => setImmediate(resolve));
  }
}

function report(overrides = {}) {
  return {
    config: { enabled: false, interval_minutes: 15, lag_threshold_minutes: 15, cooldown_minutes: 15 },
    status: { state: 'completed', lower: { table: '100' }, upper: { table: '200' }, last_success_at: '2026-11-04T09:00:00Z' },
    eligible: true,
    ...overrides,
  };
}

function mount({ canManage = true, reply, onFetch } = {}) {
  const calls = [];
  const props = reactive({ taskId: 'orders', canManage });
  const emitted = [];
  const mounted = [];
  const unmounted = [];
  const timers = [];
  const scope = {
    exports: {}, computed, reactive, ref, nextTick, JSON, Error, Promise, Object, Number, String, Array, Set,
    props,
    defineProps: () => props,
    defineEmits: () => (name, payload) => emitted.push(payload === undefined ? [name] : [name, payload]),
    onMounted: callback => mounted.push(callback),
    onUnmounted: callback => unmounted.push(callback),
    setInterval: (callback, delay) => { timers.push({ callback, delay }); return timers.length; },
    clearInterval: () => {},
    getAuthToken: () => 'tok',
    fetch: (url, init) => {
      const call = { url, init, body: init.body ? JSON.parse(init.body) : undefined };
      calls.push(call);
      if (onFetch) return onFetch(call);
      return Promise.resolve({ ok: true, status: 200, json: async () => (reply ? reply(call) : report()) });
    },
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { props, read, calls, emitted, mounted, unmounted, timers, scope };
}

test('before the first report the label says the automatic mode is off', () => {
  const page = mount();
  assert.equal(page.read('label.value'), '自动补差未开启');
  assert.equal(page.read('active.value'), false);
  assert.equal(page.read('points.value.length'), 0, 'no object kinds are known yet');
});

test('the status label names each engine state instead of a generic spinner', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('label.value'), '上轮补差完成');
  page.read('report.value.status.state = "running"');
  assert.equal(page.read('label.value'), '正在补差');
  assert.equal(page.read('active.value'), true);
  page.read('report.value.status.state = "requested"');
  assert.equal(page.read('label.value'), '等待执行');
  assert.equal(page.read('active.value'), true, 'a requested round is already active');
  page.read('report.value.status.state = "failed"');
  assert.equal(page.read('label.value'), '上轮未完成');
  page.read('report.value.status.state = "idle"; report.value.config.enabled = true');
  assert.equal(page.read('label.value'), '等待触发条件');
  page.read('report.value.status.state = "something-new"');
  assert.equal(page.read('label.value'), '等待触发条件', 'an unknown state falls back to the config label');
});

test('the baseline table lists every object kind that appears in either bound', async () => {
  const page = mount({ reply: () => report({ status: { state: 'completed', lower: { table: '100' }, upper: { view: '300', table: '200' } } }) });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('points.value.join(",")'), 'table,view');
});

test('the request carries the bearer token and the task id', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.calls[0].url, '/api/ticdc/tasks/orders/intelligent-sync');
  assert.equal(page.calls[0].init.headers.Authorization, 'Bearer tok');
  assert.equal(page.calls[0].init.headers['Content-Type'], 'application/json');
});

test('a loaded report fills the draft config and announces the status to the parent', async () => {
  const page = mount({ reply: () => report({ config: { enabled: true, interval_minutes: 30, lag_threshold_minutes: 5, cooldown_minutes: 45 } }) });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('draft.value.interval_minutes'), 30);
  assert.equal(page.read('draft.value.enabled'), true);
  assert.equal(page.emitted.length, 1);
  assert.equal(page.emitted[0][0], 'updated');
  assert.equal(page.emitted[0][1].taskID, 'orders');
  assert.equal(page.emitted[0][1].status.state, 'completed');
});

test('a report arriving while the reader edits does not overwrite the draft', async () => {
  const pending = [];
  const page = mount({ onFetch: call => new Promise(resolve => pending.push({ call, resolve })) });
  page.mounted.forEach(callback => callback());
  await flush();
  pending[0].resolve({ ok: true, status: 200, json: async () => report() });
  await flush();
  page.read('editing.value = true; draft.value.interval_minutes = 99');
  page.timers[0].callback();
  await nextTick();
  pending[1].resolve({ ok: true, status: 200, json: async () => report({ config: { enabled: true, interval_minutes: 15, lag_threshold_minutes: 15, cooldown_minutes: 15 } }) });
  await flush();
  assert.equal(page.read('draft.value.interval_minutes'), 99, 'the edit survives a poll');
  assert.equal(page.read('report.value.config.interval_minutes'), 15, 'the report is still refreshed');
});

test('a failed load explains the reason and clears it once a later poll succeeds', async () => {
  let fail = true;
  const page = mount({ onFetch: () => fail
    ? Promise.resolve({ ok: false, status: 500, json: async () => ({ error: 'SCN 基线不可读' }) })
    : Promise.resolve({ ok: true, status: 200, json: async () => report() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('error.value'), 'SCN 基线不可读');
  fail = false;
  page.timers[0].callback();
  await flush();
  assert.equal(page.read('error.value'), '');
});

test('a load that lands after a newer one is ignored', async () => {
  const pending = [];
  const page = mount({ onFetch: call => new Promise(resolve => pending.push({ call, resolve })) });
  page.mounted.forEach(callback => callback());
  await flush();
  page.timers[0].callback();
  await nextTick();
  assert.equal(pending.length, 2);
  pending[1].resolve({ ok: true, status: 200, json: async () => report({ status: { state: 'failed', lower: {}, upper: {} } }) });
  await flush();
  assert.equal(page.read('report.value.status.state'), 'failed');
  pending[0].resolve({ ok: true, status: 200, json: async () => report({ status: { state: 'completed', lower: {}, upper: {} } }) });
  await flush();
  assert.equal(page.read('report.value.status.state'), 'failed', 'the older reply cannot roll the status back');
});

test('an unreadable status is replaced by the engine error text', async () => {
  const page = mount({ reply: () => report({ status: { state: 'failed', lower: {}, upper: {}, error: '源库 LogMiner 不可用' } }) });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('report.value.status.error'), '源库 LogMiner 不可用');
});

test('saving posts the draft config and reports success', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  page.read('editing.value = true; draft.value.interval_minutes = 60');
  await page.read("act('save')");
  await flush();
  const post = page.calls.find(call => call.init.method === 'POST');
  assert.ok(post, 'a save issues a POST');
  assert.equal(post.url, '/api/ticdc/tasks/orders/intelligent-sync');
  assert.equal(post.body.interval_minutes, 60);
  assert.equal(page.read('notice.value'), '配置已保存。首次全量完成后才会参与调度。');
  assert.equal(page.read('editing.value'), false);
  assert.equal(page.read('busy.value'), false);
  assert.equal(page.emitted.filter(item => item[0] === 'saved').length, 1);
});

test('run and stop post to their own endpoints with their own notices', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  await page.read("act('run')");
  await flush();
  assert.equal(page.calls.find(call => call.init.method === 'POST').url, '/api/ticdc/tasks/orders/scn-sync');
  assert.equal(page.read('notice.value'), '请求已受理；引擎将选择本轮 SCN，并在完成后公布结果。');
  await page.read("act('stop')");
  await flush();
  assert.equal(page.calls.filter(call => call.init.method === 'POST').at(-1).url, '/api/ticdc/tasks/orders/stop');
  assert.match(page.read('notice.value'), /已请求停止本轮/);
});

test('a rejected action shows the engine reason instead of a success notice', async () => {
  const page = mount({ onFetch: call => call.init.method === 'POST'
    ? Promise.resolve({ ok: false, status: 409, json: async () => ({ error: '首次全量尚未完成，禁止补差' }) })
    : Promise.resolve({ ok: true, status: 200, json: async () => report() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  await page.read("act('run')");
  await flush();
  assert.equal(page.read('error.value'), '首次全量尚未完成，禁止补差');
  assert.equal(page.read('notice.value'), '');
  assert.equal(page.read('busy.value'), false);
});

test('a second action cannot start while the first is still running', async () => {
  const pending = [];
  const page = mount({ onFetch: call => call.init.method === 'POST'
    ? new Promise(resolve => pending.push(resolve))
    : Promise.resolve({ ok: true, status: 200, json: async () => report() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  void page.read("act('run')");
  await nextTick();
  assert.equal(page.read('busy.value'), true);
  await page.read("act('stop')");
  await flush();
  assert.equal(page.calls.filter(call => call.init.method === 'POST').length, 1, 'the stop is dropped while the run is in flight');
  pending[0]({ ok: true, status: 200, json: async () => ({}) });
  await flush();
  assert.equal(page.read('busy.value'), false);
});

test('an action clears a previous error and notice before it starts', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  page.read("error.value = 'old failure'; notice.value = 'old notice'");
  await page.read("act('run')");
  await flush();
  assert.equal(page.read('error.value'), '');
  assert.equal(page.read('notice.value'), '请求已受理；引擎将选择本轮 SCN，并在完成后公布结果。');
});

test('the poll skips a turn while an action is in flight', async () => {
  const pending = [];
  const page = mount({ onFetch: call => call.init.method === 'POST'
    ? new Promise(resolve => pending.push(resolve))
    : Promise.resolve({ ok: true, status: 200, json: async () => report() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  const readsBefore = page.calls.filter(call => call.init.method === 'GET').length;
  void page.read("act('run')");
  await nextTick();
  page.timers[0].callback();
  await nextTick();
  assert.equal(page.calls.filter(call => call.init.method === 'GET').length, readsBefore, 'no poll while busy');
  pending[0]({ ok: true, status: 200, json: async () => ({}) });
  await flush();
});

test('unmounting stops the poll', () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  page.unmounted.forEach(callback => callback());
  assert.equal(page.timers.length, 1);
  assert.equal(page.timers[0].delay, 5000, 'the panel polls every five seconds');
});

test('the status label of an enabled config without a state still reads as waiting', async () => {
  const page = mount({ reply: () => report({ status: {}, config: { enabled: true, interval_minutes: 15, lag_threshold_minutes: 15, cooldown_minutes: 15 } }) });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('label.value'), '等待触发条件');
  assert.equal(page.read('active.value'), false);
});
