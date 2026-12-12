// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref } from 'vue';

const source = await readFile(new URL('../src/components/RuntimePolicyEditor.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const javascript = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
}).outputText.replace(/^import [^\n]*\n/gm, '').replace(/import\.meta\.env\.VITE_API_BASE\s*\|\|\s*''/g, JSON.stringify('')).replace(/import\.meta\.env\.VITE_API_BASE/g, JSON.stringify(''));

async function flush(turns = 6) {
  for (let turn = 0; turn < turns; turn += 1) {
    await nextTick();
    await new Promise(resolve => setImmediate(resolve));
  }
}

function mount({ engine = 'oracle', state = 'running', canManage = true, reply, onFetch } = {}) {
  const calls = [];
  const props = reactive({ taskId: 'orders', engine, state, canManage });
  const emitted = [];
  const mounted = [];
  const unmounted = [];
  const timers = [];
  const scope = {
    exports: {}, computed, reactive, ref, nextTick, JSON, Error, Promise, Object, Number, String, Array,
    props,
    defineProps: () => props,
    defineEmits: () => (name, payload) => emitted.push(payload === undefined ? [name] : [name, payload]),
    onMounted: callback => mounted.push(callback),
    onUnmounted: callback => unmounted.push(callback),
    setInterval: (callback, delay) => { timers.push({ callback, delay }); return timers.length; },
    clearInterval: () => {},
    getAuthToken: () => 'tok',
    fetch: (url, init) => {
      const call = { url, init };
      calls.push(call);
      if (onFetch) return onFetch(call);
      return Promise.resolve({ ok: true, status: 200, json: async () => (reply ? reply(call) : defaultReport()) });
    },
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { props, read, calls, emitted, mounted, unmounted, timers, scope };
}

function defaultReport(overrides = {}) {
  return {
    debug_supported: true, scn_repair_supported: true, logminer_supported: true, ready: true, applied: true,
    desired: { version: 1, revision: 3, policy: { self_heal_mode: 'auto', snapshot_speed: 'medium', debug: { enabled: false, sql: true, bind_values: false, query_timing: true, logminer: false, checkpoint: true, self_heal: true } } },
    processes: {},
    ...overrides,
  };
}

test('the editor is disabled unless the task runs, the report is ready and the caller may manage', () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  assert.equal(page.read('disabled.value'), true, 'no report yet');
});

test('a loaded report enables the editor only for a running manageable task', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('report.value.ready'), true);
  assert.equal(page.read('disabled.value'), false);
  page.props.state = 'paused';
  assert.equal(page.read('disabled.value'), true, 'a paused task cannot change runtime policy');
  page.props.state = 'running';
  page.props.canManage = false;
  assert.equal(page.read('disabled.value'), true, 'a read-only account cannot change runtime policy');
});

test('the request carries the bearer token and the task id in its path', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.match(page.calls[0].url, /\/api\/ticdc\/tasks\/orders\/runtime-policy$/);
  assert.equal(page.calls[0].init.headers.Authorization, 'Bearer tok');
  assert.equal(page.calls[0].init.method, 'GET');
  assert.equal(page.calls[0].init.body, undefined, 'a read sends no body');
});

test('the draft copies the desired policy, including a deep copy of the debug block', async () => {
  const report = defaultReport();
  const page = mount({ reply: () => report });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('draft.value.self_heal_mode'), 'auto');
  page.read('draft.value.debug.sql = false');
  assert.equal(report.desired.policy.debug.sql, true, 'editing the draft does not mutate the loaded report');
  page.read('draft.value.snapshot_speed = "high"');
  assert.equal(page.read('editing.value'), false, 'a programmatic draft change alone does not enter editing state');
});

test('a task without a debug block starts from the engine defaults', async () => {
  const report = defaultReport();
  report.desired.policy.debug = undefined;
  const oracle = mount({ reply: () => report });
  oracle.mounted.forEach(callback => callback());
  await flush();
  assert.deepEqual(oracle.read('JSON.stringify(draft.value.debug)'), JSON.stringify({ enabled: false, sql: true, bind_values: false, query_timing: true, logminer: false, checkpoint: true, self_heal: true }));

  const mysql = mount({ engine: 'mysql', reply: () => report });
  mysql.mounted.forEach(callback => callback());
  await flush();
  assert.equal(mysql.read('draft.value.debug.sql'), false, 'non-Oracle engines do not record full SQL by default');
  assert.equal(mysql.read('draft.value.debug.query_timing'), false);
});

test('debug controls follow the engine and the reported capabilities', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('debugControls.value.map(option => option.key).join(",")'), 'sql,bind_values,query_timing,logminer,checkpoint,self_heal');
  const mysql = mount({ engine: 'mysql', reply: () => defaultReport({ logminer_supported: false, scn_repair_supported: false }) });
  mysql.mounted.forEach(callback => callback());
  await flush();
  assert.equal(mysql.read('debugControls.value.map(option => option.key).join(",")'), 'checkpoint',
    'Oracle-only and unsupported capabilities are hidden');
});

test('numeric controls only appear when the engine reports the matching capability', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('visibleControls.value.map(control => control[0]).join(",")'), 'self_heal_interval_ms,logminer_duty,logminer_max_delay_ms,logminer_lag_ms,view_catchup_cooldown_ms');
  const limited = mount({ engine: 'mysql', reply: () => defaultReport({ logminer_supported: false, scn_repair_supported: false }) });
  limited.mounted.forEach(callback => callback());
  await flush();
  assert.equal(limited.read('visibleControls.value.length'), 0);
});

test('a number input is scaled to the stored unit', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('editing.value'), false);
  page.read('numberChanged("self_heal_interval_ms", 60000, { target: { value: "2" } })');
  assert.equal(page.read('draft.value.self_heal_interval_ms'), 120000);
  assert.equal(page.read('editing.value'), true);
  page.read('numberChanged("logminer_duty", 1, { target: { value: "0.5" } })');
  assert.equal(page.read('draft.value.logminer_duty'), 0.5);
});

test('the first edit records the revision the reader actually saw', async () => {
  const page = mount({ reply: () => defaultReport() });
  page.mounted.forEach(callback => callback());
  await flush();
  page.read('changed()');
  assert.equal(page.read('editRevision'), 3, 'the revision is captured before any further poll replaces the report');
});

test('a checkbox change is written into the draft debug block', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  page.read('debugChanged("sql", { target: { checked: false } })');
  assert.equal(page.read('draft.value.debug.sql'), false);
  assert.equal(page.read('editing.value'), true);
});

test('a failed read explains itself and is replaced by the next successful poll', async () => {
  let fail = true;
  const page = mount({ onFetch: () => fail
    ? Promise.resolve({ ok: false, status: 500, json: async () => ({ error: '运行时策略不可用' }) })
    : Promise.resolve({ ok: true, status: 200, json: async () => defaultReport() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  assert.equal(page.read('error.value'), '运行时策略不可用');
  fail = false;
  page.timers[0].callback();
  await flush();
  assert.equal(page.read('error.value'), '');
  assert.equal(page.read('report.value.ready'), true);
});

test('a poll that lands after a newer poll is ignored', async () => {
  const pending = [];
  const page = mount({ onFetch: call => new Promise(resolve => pending.push({ call, resolve })) });
  page.mounted.forEach(callback => callback());
  await flush();
  page.timers[0].callback();
  await nextTick();
  assert.equal(pending.length, 2, 'a second read is in flight');
  pending[1].resolve({ ok: true, status: 200, json: async () => defaultReport({ desired: { version: 1, revision: 9, policy: { self_heal_mode: 'legacy', debug: {} } } }) });
  await flush();
  assert.equal(page.read('report.value.desired.revision'), 9);
  pending[0].resolve({ ok: true, status: 200, json: async () => defaultReport({ desired: { version: 1, revision: 2, policy: { self_heal_mode: 'auto', debug: {} } } }) });
  await flush();
  assert.equal(page.read('report.value.desired.revision'), 9, 'the older reply cannot roll the report back');
});

test('an in-flight read cannot overwrite the draft once the reader starts editing', async () => {
  const pending = [];
  const page = mount({ onFetch: call => new Promise(resolve => pending.push({ call, resolve })) });
  page.mounted.forEach(callback => callback());
  await flush();
  pending[0].resolve({ ok: true, status: 200, json: async () => defaultReport() });
  await flush();
  page.read('changed(); draft.value.self_heal_mode = "off"');
  page.timers[0].callback();
  await nextTick();
  assert.equal(pending.length, 2, 'a poll is in flight while the reader edits');
  pending[1].resolve({ ok: true, status: 200, json: async () => defaultReport() });
  await flush();
  assert.equal(page.read('draft.value.self_heal_mode'), 'off', 'the loaded policy does not clobber an edit in progress');
  assert.equal(page.read('report.value.desired.revision'), 3, 'the report itself is still refreshed');
});

test('saving posts the draft with the captured revision and emits saved', async () => {
  const page = mount();
  page.mounted.forEach(callback => callback());
  await flush();
  page.read('changed(); draft.value.self_heal_mode = "legacy"');
  await page.read('save()');
  await flush();
  const post = page.calls.find(call => call.init.method === 'POST');
  assert.ok(post, 'a save issues a POST');
  const body = JSON.parse(post.init.body);
  assert.equal(body.version, 1);
  assert.equal(body.revision, 3, 'the revision the edit started from is sent');
  assert.equal(body.policy.self_heal_mode, 'legacy');
  assert.equal(page.emitted.length, 1);
  assert.equal(page.emitted[0][0], 'saved');
  assert.equal(page.read('editing.value'), false);
  assert.equal(page.read('saving.value'), false);
});

test('the debug block is dropped from the payload when the engine cannot apply it', async () => {
  const page = mount({ reply: () => defaultReport({ debug_supported: false }) });
  page.mounted.forEach(callback => callback());
  await flush();
  page.read('changed()');
  await page.read('save()');
  await flush();
  const body = JSON.parse(page.calls.find(call => call.init.method === 'POST').init.body);
  assert.equal(Object.hasOwn(body.policy, 'debug'), false, 'no debug block is sent to an engine that ignores it');
});

test('a rejected save keeps the draft, shows the reason and does not emit saved', async () => {
  const page = mount({ onFetch: call => call.init.method === 'POST'
    ? Promise.resolve({ ok: false, status: 409, json: async () => ({ error: '策略已被其他管理员修改，请刷新后重试' }) })
    : Promise.resolve({ ok: true, status: 200, json: async () => defaultReport() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  page.read('changed(); draft.value.self_heal_mode = "legacy"');
  await page.read('save()');
  await flush();
  assert.equal(page.read('error.value'), '策略已被其他管理员修改，请刷新后重试');
  assert.equal(page.read('draft.value.self_heal_mode'), 'legacy', 'the draft survives a rejection');
  assert.equal(page.read('editing.value'), true, 'the reader stays in the edit so the text can be retried');
  assert.equal(page.emitted.length, 0);
});

test('a save cannot run without a loaded report or draft', async () => {
  const page = mount({ onFetch: () => new Promise(() => {}) });
  page.mounted.forEach(callback => callback());
  await flush();
  await page.read('save()');
  assert.equal(page.calls.filter(call => call.init.method === 'POST').length, 0, 'nothing is posted');
});

test('unmounting stops the poll and a late reply cannot resurrect the report', async () => {
  const pending = [];
  const page = mount({ onFetch: call => new Promise(resolve => pending.push({ call, resolve })) });
  page.mounted.forEach(callback => callback());
  await flush();
  page.unmounted.forEach(callback => callback());
  assert.equal(page.timers.length, 1, 'a single poll interval was registered');
  page.read('report.value = undefined');
  pending[0].resolve({ ok: true, status: 200, json: async () => defaultReport() });
  await flush();
  assert.equal(page.read('report.value'), undefined, 'the reply that lands after unmount is discarded');
});

test('a poll does not start while a save is in flight', async () => {
  const pending = [];
  const page = mount({ onFetch: call => call.init.method === 'POST'
    ? new Promise(resolve => pending.push(resolve))
    : Promise.resolve({ ok: true, status: 200, json: async () => defaultReport() }) });
  page.mounted.forEach(callback => callback());
  await flush();
  const readsBefore = page.calls.filter(call => call.init.method === 'GET').length;
  page.read('changed()');
  void page.read('save()');
  await nextTick();
  assert.equal(page.read('saving.value'), true);
  page.timers[0].callback();
  await nextTick();
  assert.equal(page.calls.filter(call => call.init.method === 'GET').length, readsBefore, 'the poll is skipped while saving');
  pending[0]({ ok: true, status: 200, json: async () => defaultReport({ desired: { version: 1, revision: 4, policy: { self_heal_mode: 'legacy', debug: {} } } }) });
  await flush();
  assert.equal(page.read('report.value.desired.revision'), 4);
});
