// Copyright 2026 TenSafe, Inc.
// SyncRecoveryProgress turns the engine's stage report into the two cards and the
// status block the reader sees. This covers the component's own computed values;
// the underlying recoveryProgress state machine is covered in
// sync-recovery-progress.test.mjs.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref, watch } from 'vue';

const recoverySource = await readFile(new URL('../src/sync/recovery-progress.ts', import.meta.url), 'utf8');
const usabilitySource = await readFile(new URL('../src/sync/usability.ts', import.meta.url), 'utf8');
const transpile = source => ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
const recovery = await import(`data:text/javascript;base64,${Buffer.from(transpile(recoverySource)).toString('base64')}`);
const usability = await import(`data:text/javascript;base64,${Buffer.from(transpile(usabilitySource)).toString('base64')}`);

const source = await readFile(new URL('../src/components/SyncRecoveryProgress.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const javascript = ts.transpileModule(script, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } })
  .outputText.replace(/^import [^\n]*\n/gm, '');

function mount(props) {
  const timers = [];
  const scope = {
    exports: {}, computed, reactive, ref, watch, nextTick, Date, Math, Number, Intl, Object, Array, String, JSON,
    ...recovery, ...usability,
    props,
    defineProps: () => props,
    setInterval: (callback, delay) => { timers.push({ callback, delay }); return timers.length; },
    clearInterval: () => {},
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { props, read, scope, timers };
}

test('without a stage report both cards say they are waiting', () => {
  const page = mount(reactive({ task: { state: 'running' } }));
  const stages = page.read('objectStages.value.map(stage => stage.kind + ":" + stage.summary + ":" + stage.value + "/" + stage.max).join("|")');
  assert.equal(stages, 'structure:等待读取进度:undefined/undefined|snapshot:等待读取进度:undefined/undefined');
  assert.equal(page.read('status.value'), null, 'a running task with no failure has no recovery block');
});

test('a stage report fills the structure and snapshot cards with their own counters', () => {
  const page = mount(reactive({ task: { state: 'running' }, stages: { objects: 3, prepared: 2, copied: 1, snapshot_written: 500, change_written: 42 } }));
  assert.equal(page.read('objectStages.value[0].summary'), '2 / 3 个对象就绪');
  assert.equal(page.read('objectStages.value[0].value'), 2);
  assert.equal(page.read('objectStages.value[0].max'), 3);
  assert.equal(page.read('objectStages.value[1].summary'), '1 / 3 个对象已复制');
  assert.equal(page.read('objectStages.value[1].value'), 1);
  assert.equal(page.read('objectStages.value[1].max'), 3);
});

test('a snapshot percentage from telemetry replaces the object count in the meter', () => {
  const page = mount(reactive({
    task: { state: 'running' },
    stages: { objects: 3, prepared: 3, copied: 0, snapshot_written: 0, change_written: 0 },
    telemetry: { phases: { table: { phase: 'snapshot', rows_read: 500, total_rows: 1000, recorded_at: new Date().toISOString() } } },
  }));
  const snapshot = page.read('objectStages.value[1]');
  assert.equal(snapshot.value, 50);
  assert.equal(snapshot.max, 100, 'a percentage meter is scaled to 100');
  assert.equal(page.read('snapshotPercent.value'), 50);
});

test('an object count is used when the telemetry has no snapshot percentage', () => {
  const page = mount(reactive({
    task: { state: 'running' },
    stages: { objects: 4, prepared: 4, copied: 1, snapshot_written: 0, change_written: 0 },
  }));
  assert.equal(page.read('objectStages.value[1].max'), 4);
  assert.equal(page.read('objectStages.value[1].value'), 1);
});

test('a stage report with zero objects leaves the meter without a maximum', () => {
  const page = mount(reactive({ task: { state: 'running' }, stages: { objects: 0, prepared: 0, copied: 0, snapshot_written: null, change_written: null } }));
  assert.equal(page.read('objectStages.value[0].max'), undefined);
  assert.equal(page.read('objectStages.value[0].summary'), '0 / 0 个对象就绪');
});

test('a task-level phase from props is preferred when it is at least as recent', () => {
  const page = mount(reactive({
    task: { state: 'running' },
    phases: { table: { phase: 'snapshot', rows_read: 800, total_rows: 1000, recorded_at: '2026-11-04T09:30:00Z' } },
    telemetry: { phases: { table: { phase: 'streaming', recorded_at: '2026-11-04T09:00:00Z' } } },
  }));
  assert.match(page.read('status.value.detail'), /800/);
});

test('a stale task-level phase cannot replace the newer telemetry phase', () => {
  const page = mount(reactive({
    task: { state: 'running' },
    phases: { table: { phase: 'snapshot', rows_read: 100, total_rows: 1000, recorded_at: '2026-11-04T09:00:00Z' } },
    telemetry: { phases: { table: { phase: 'snapshot', rows_read: 900, total_rows: 1000, recorded_at: '2026-11-04T09:30:00Z' } } },
  }));
  assert.match(page.read('status.value.detail'), /900/);
});

test('rows reports a measured value, an unknown value and a partial counter distinctly', () => {
  const page = mount(reactive({ task: { state: 'running' }, stages: { objects: 1, prepared: 1, copied: 1, snapshot_written: 12345, change_written: 0 } }));
  assert.equal(page.read('rows(12345)'), '12,345 行');
  assert.equal(page.read('rows(0)'), '0 行', 'a measured zero is a real value');
  assert.equal(page.read('rows(null)'), '待采样');
  assert.equal(page.read('rows(undefined)'), '待采样');
  page.props.stages.write_counters_partial = true;
  assert.equal(page.read('rows(12345)'), '历史计数不完整', 'a partial history wins over any number');
});

test('elapsed is measured from the since the state machine reports and never negative', () => {
  // A source-side incident carries its own since timestamp.
  const started = new Date(Date.now() - 5 * 60000).toISOString();
  const page = mount(reactive({
    task: { state: 'running', last_started_at: started },
    telemetry: { pipeline_health: { table: { status: 'recovering', retry_count: 1, last_error: 'connection reset', since: started } } },
  }));
  assert.equal(page.read('status.value.since'), started);
  assert.equal(page.read('elapsed.value'), '5 分钟');
});

test('a state without a since timestamp reports no elapsed time instead of inventing one', () => {
  const none = mount(reactive({ task: { state: 'failed', auto_resume: true } }));
  assert.equal(none.read('status.value.since'), undefined);
  assert.equal(none.read('elapsed.value'), '未记录');
});

test('a recovery start in the future clamps to zero minutes instead of a negative duration', () => {
  const future = new Date(Date.now() + 60_000).toISOString();
  const page = mount(reactive({
    task: { state: 'running', last_started_at: future },
    telemetry: { pipeline_health: { table: { status: 'recovering', retry_count: 1, last_error: 'x', since: future } } },
  }));
  assert.equal(page.read('elapsed.value'), '0 分钟');
});

test('a local time is rendered or replaced by a waiting note', () => {
  const page = mount(reactive({ task: { state: 'running' } }));
  assert.equal(page.read('localTime(undefined)'), '等待更新');
  assert.match(page.read('localTime("2026-11-04T09:30:00Z")'), /2026/);
});

test('a full-sync-only task labels the incremental card instead of a count', async () => {
  const template = await readFile(new URL('../src/components/SyncRecoveryProgress.vue', import.meta.url), 'utf8');
  assert.match(template, /task\.full_sync_only \? '仅全量任务' : rows\(stages\?\.change_written\)/);
  assert.match(template, /v-if="!task\.full_sync_only && stages\?\.change_written != null" aria-label="累计写入的变更行数"|v-if="!task\.full_sync_only && stages\?\.change_written != null"/);
});

test('the snapshot read count is shown only while no snapshot percentage is known', async () => {
  const template = await readFile(new URL('../src/components/SyncRecoveryProgress.vue', import.meta.url), 'utf8');
  assert.match(template, /<span v-if="snapshotReadRows !== undefined && !status\?\.snapshot">快照读取 \{\{ rows\(snapshotReadRows\) \}\}<\/span>/);
  assert.match(template, /<span v-else>累计写入 \{\{ rows\(stages\?\.snapshot_written\) \}\}<\/span>/);
});

test('the recovery block renders the title, the public detail, the next step and the meter', async () => {
  const template = await readFile(new URL('../src/components/SyncRecoveryProgress.vue', import.meta.url), 'utf8');
  assert.match(template, /<section v-if="status && !status\.snapshot" class="recovery-progress" :class="\{ terminal: !status\.active \}" aria-label="任务状态">/);
  assert.match(template, /<strong>\{\{ status\.title \}\}<\/strong>/);
  assert.match(template, /<p>\{\{ publicMessage\(status\.detail\) \}\}<\/p>/);
  assert.match(template, /<progress v-if="status\.progress !== undefined" :value="status\.progress" max="100" aria-label="当前阶段进度" \/>/);
  assert.match(template, /<p>下一步：\{\{ status\.next \}\}<\/p>/);
});

test('a failed structure sync keeps every reason line and stays terminal', () => {
  const report = '结构同步失败（2 项）\ndb.a：缺少主键\ndb.b：目标列类型不匹配';
  const page = mount(reactive({ task: { state: 'failed', error: report } }));
  assert.equal(page.read('status.value.active'), false);
  assert.equal(page.read('status.value.title'), '结构同步失败（2 项）');
  assert.equal(page.read('status.value.detail'), 'db.a：缺少主键\ndb.b：目标列类型不匹配');
  assert.equal(page.read('status.value.progress'), undefined);
});

test('the now ref advances only while the task is live or waiting to resume', async () => {
  const timers = [];
  const cleared = [];
  const originalSetInterval = globalThis.setInterval;
  const scope = {
    exports: {}, computed, reactive, ref, watch, nextTick, Date, Math, Number, Intl, Object, Array, String, JSON,
    ...recovery, ...usability,
    props: reactive({ task: { state: 'running' } }),
    defineProps: () => scope.props,
    setInterval: (callback, delay) => { timers.push({ callback, delay }); return timers.length; },
    clearInterval: id => cleared.push(id),
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  assert.equal(timers.length, 1, 'a running task starts the clock');
  assert.equal(timers[0].delay, 1000);
  scope.props.task.state = 'failed';
  scope.props.task.error = '读取失败';
  scope.props.task.auto_resume = false;
  await nextTick();
  assert.equal(timers.length, 1, 'a terminal failure stops the clock');
  scope.props.task.state = 'failed';
  scope.props.task.auto_resume = true;
  scope.props.task.next_restart_at = new Date(Date.now() + 30_000).toISOString();
  await nextTick();
  assert.ok(timers.length >= 2, 'a queued automatic restart resumes the clock');
  originalSetInterval && void originalSetInterval;
  assert.equal(read('now.value') > 0, true);
});
