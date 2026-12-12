// Copyright 2026 TenSafe, Inc.
// Script-level behaviour of the small components that only compute a value from
// props. The templates are asserted separately where the computed value decides
// what a reader sees.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref, watch } from 'vue';

const helpers = {};
for (const [name, path] of [
  ['objectEditor', '../src/sync/object-editor.ts'],
  ['scnPoint', '../src/sync/scn-point.ts'],
  ['snapshotWatch', '../src/sync/snapshot-watch.ts'],
  ['time', '../src/utils/time.ts'],
]) {
  const source = await readFile(new URL(path, import.meta.url), 'utf8');
  const js = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } }).outputText;
  helpers[name] = await import(`data:text/javascript;base64,${Buffer.from(js).toString('base64')}`);
}

function scriptOf(file) {
  return readFile(new URL(`../src/components/${file}`, import.meta.url), 'utf8').then(source =>
    source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1]);
}

async function compile(file) {
  const script = await scriptOf(file);
  return ts.transpileModule(script, { compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 } })
    .outputText.replace(/^import [^\n]*\n/gm, '');
}

function run(javascript, scope) {
  vm.runInNewContext(javascript, scope);
  return code => vm.runInContext(code, scope);
}

const helperValues = Object.values(helpers).reduce((all, module) => ({ ...all, ...module }), {});
const baseScope = extras => ({ exports: {}, computed, reactive, ref, watch, nextTick, JSON, Error, Object, Array, Number, String, Date, ...helperValues, ...extras });

// ---------------------------------------------------------------------------
// SyncDeleteFields
// ---------------------------------------------------------------------------
const deleteFieldsJS = await compile('SyncDeleteFields.vue');

test('soft delete is offered for an ordinary MySQL table', async () => {
  const object = reactive({ kind: 'table', name: 'db.a' });
  const props = reactive({ object, engine: 'mysql' });
  const read = run(deleteFieldsJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('unavailable.value'), '');
  const template = await readFile(new URL('../src/components/SyncDeleteFields.vue', import.meta.url), 'utf8');
  assert.match(template, /<option :value="true" :disabled="!!unavailable">软删除<\/option>/);
  assert.match(template, /<p v-if="unavailable">\{\{ unavailable \}\}<\/p>/);
});

test('a TiDB source explains that soft delete is not available', () => {
  const props = reactive({ object: reactive({ kind: 'table', name: 'db.a' }), engine: 'tidb' });
  const read = run(deleteFieldsJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('unavailable.value'), 'TiDB 原生链路暂不支持软删除');
});

test('a cache or Dameng view is a full reload, so soft delete is unavailable', () => {
  for (const engine of ['cache', 'dameng']) {
    const props = reactive({ object: reactive({ kind: 'view', name: 'db.v' }), engine });
    const read = run(deleteFieldsJS, baseScope({ props, defineProps: () => props }));
    assert.equal(read('unavailable.value'), '该视图采用整表清空重载，暂不支持软删除', engine);
  }
});

test('a missing engine falls back to the same rule as an unknown engine', () => {
  const props = reactive({ object: reactive({ kind: 'table', name: 'db.a' }), engine: undefined });
  const read = run(deleteFieldsJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('unavailable.value'), '');
  props.engine = '';
  assert.equal(read('unavailable.value'), '');
});

test('the unavailable reason tracks the engine prop reactively', () => {
  const props = reactive({ object: reactive({ kind: 'view', name: 'db.v' }), engine: 'mysql' });
  const read = run(deleteFieldsJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('unavailable.value'), '');
  props.engine = 'cache';
  assert.equal(read('unavailable.value'), '该视图采用整表清空重载，暂不支持软删除');
});

// ---------------------------------------------------------------------------
// SyncTargetColumns
// ---------------------------------------------------------------------------
const targetColumnsJS = await compile('SyncTargetColumns.vue');

test('downstream-maintained fields are offered for an ordinary table', () => {
  const props = reactive({ object: reactive({ kind: 'table' }), engine: 'mysql' });
  const read = run(targetColumnsJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('unavailable.value'), '');
});

test('a cache or Dameng view cannot keep downstream-maintained fields', () => {
  for (const engine of ['cache', 'dameng']) {
    const props = reactive({ object: reactive({ kind: 'view' }), engine });
    const read = run(targetColumnsJS, baseScope({ props, defineProps: () => props }));
    assert.equal(read('unavailable.value'), '该视图采用整表清空重载，暂不支持保留下游维护字段', engine);
  }
  const props = reactive({ object: reactive({ kind: 'table' }), engine: 'cache' });
  const read = run(targetColumnsJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('unavailable.value'), '', 'a cache table is not a full reload');
});

test('the target-columns input is disabled and explained when unavailable', async () => {
  const template = await readFile(new URL('../src/components/SyncTargetColumns.vue', import.meta.url), 'utf8');
  assert.match(template, /:disabled="!!unavailable" aria-label="下游维护字段"/);
  assert.match(template, /<p v-if="unavailable">\{\{ unavailable \}\}<\/p>/);
  assert.match(template, /v-if="engine === 'tidb' && object.ignoredTargetColumnsText\?.trim\(\)"/, 'the TiDB hint only shows once a field is typed');
});

// ---------------------------------------------------------------------------
// SyncScnPoint
// ---------------------------------------------------------------------------
const scnPointJS = await compile('SyncScnPoint.vue');

function scnProps(checkpoints, checkpointError = '') {
  return reactive({ taskId: 'orders', checkpoints, checkpointError });
}

test('the panel reports the slowest checkpoint as the task SCN point', () => {
  const props = scnProps([
    { applier_name: 'orders_table', kind: 'table', position_file: 'scn', position_offset: 500, updated_at: '2026-11-04T09:00:00Z' },
    { applier_name: 'orders_table.oi.c1', kind: 'table', position_file: 'scn', position_offset: 900, updated_at: '2026-11-04T09:01:00Z' },
  ]);
  const read = run(scnPointJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('state.value.slowest.scn'), '500');
  assert.equal(read('state.value.points.length'), 2);
  assert.equal(read('snapshotting.value'), false);
});

test('a snapshot checkpoint marks the panel as still in the full copy', () => {
  const props = scnProps([{ applier_name: 'orders_table', kind: 'table', position_file: 'snapshot:1209', updated_at: '2026-11-04T09:00:00Z' }]);
  const read = run(scnPointJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('snapshotting.value'), true);
  assert.equal(read('state.value.slowest'), undefined, 'a snapshot checkpoint is not an SCN point');
});

test('a missing checkpoint list leaves the panel empty without throwing', () => {
  const props = scnProps(undefined);
  const read = run(scnPointJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('state.value.slowest'), undefined);
  assert.equal(read('state.value.points.length'), 0);
  assert.equal(read('snapshotting.value'), false);
});

test('the empty state names the checkpoint error before the snapshot explanation', async () => {
  const props = scnProps(undefined, '权限不足');
  const read = run(scnPointJS, baseScope({ props, defineProps: () => props }));
  const template = await readFile(new URL('../src/components/SyncScnPoint.vue', import.meta.url), 'utf8');
  assert.match(template, /checkpointError \? `SCN 检查点暂不可读：\$\{checkpointError\}` : snapshotting \? '全量快照进行中，尚未进入 SCN 增量同步。' : '尚无 SCN 检查点。'/);
  assert.equal(props.checkpointError, '权限不足');
});

test('a table and a view are both listed, with the view labelled', () => {
  const props = scnProps([
    { applier_name: 'orders_table', kind: 'table', position_file: 'scn', position_offset: 100, updated_at: '2026-11-04T09:00:00Z' },
    { applier_name: 'orders_view', kind: 'view', position_file: 'scn', position_offset: 50, updated_at: '2026-11-04T09:02:00Z' },
  ]);
  const read = run(scnPointJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('state.value.points.map(point => point.label).join("|")'), '视图|表');
  assert.equal(read('state.value.slowest.label'), '视图', 'the lower SCN belongs to the view');
});

// ---------------------------------------------------------------------------
// SnapshotWatchPanel
// ---------------------------------------------------------------------------
const watchJS = await compile('SnapshotWatchPanel.vue');

function watchProps(watches, taskState = 'running') {
  return reactive({ watches, taskState });
}

test('a watch is only listed once it carries a state or a reported detail', () => {
  const props = watchProps({
    table: { state: 'copying', copied: 1, objects: 2, copying: [{ name: 'a', rows: 1, seconds: 2 }] },
    view: { waiting: 0, copied: 0, objects: 0 },
    empty: {},
  });
  const read = run(watchJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('entries.value.map(([kind]) => kind).join(",")'), 'table');
});

test('a watch with no state is still listed when it reports timings', () => {
  const props = watchProps({ view: { slowest_copied: [{ name: 'v', rows: 1, seconds: 1 }] } });
  const read = run(watchJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('entries.value.length'), 1);
});

test('a blocked watch is only marked while the task is live', () => {
  const watch = { state: 'blocking', copied: 4, objects: 6, waiting: 0, unchanged_seconds: 400, copying: [{ name: 'a', rows: 1, seconds: 400 }] };
  const live = watchProps({ table: watch }, 'running');
  const readLive = run(watchJS, baseScope({ props: live, defineProps: () => live }));
  assert.equal(readLive('blocked(props.watches.table)'), true);
  const paused = watchProps({ table: watch }, 'paused');
  const readPaused = run(watchJS, baseScope({ props: paused, defineProps: () => paused }));
  assert.equal(readPaused('blocked(props.watches.table)'), false, 'a paused task shows no active bottleneck warning');
});

test('starting counts as live for the bottleneck marking', () => {
  const watch = { state: 'blocking', copied: 1, objects: 2, waiting: 0, unchanged_seconds: 400, copying: [{ name: 'a', rows: 1, seconds: 400 }] };
  const props = watchProps({ table: watch }, 'starting');
  const read = run(watchJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('live.value'), true);
  assert.equal(read('blocked(props.watches.table)'), true);
});

test('a row waiting for its first row is only blocked once the whole snapshot waits for it', () => {
  const item = { name: 'a', rows: 0, seconds: 400, no_row_yet: true };
  const watch = { state: 'blocking', copied: 4, objects: 6, waiting: 0, unchanged_seconds: 400, copying: [item] };
  const props = watchProps({ table: watch });
  const read = run(watchJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('rowBlocked(props.watches.table, props.watches.table.copying[0])'), true);
  assert.equal(read('rowBlocked(props.watches.table, { name: "b", rows: 10, seconds: 10 })'), false);
});

test('a copying row that stops advancing is marked stalled', () => {
  const item = { name: 'a', rows: 10, seconds: 400 };
  const watch = { state: 'copying', copied: 1, objects: 3, waiting: 1, unchanged_seconds: 400, copying: [item] };
  const props = watchProps({ table: watch });
  const read = run(watchJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('rowBlocked(props.watches.table, props.watches.table.copying[0])'), true);
});

test('view and table watches are named in Chinese', () => {
  const props = watchProps({});
  const read = run(watchJS, baseScope({ props, defineProps: () => props }));
  assert.equal(read('kindName("view")'), '视图同步');
  assert.equal(read('kindName("table")'), '表同步');
  assert.equal(read('kindName("anything-else")'), '表同步', 'an unknown kind falls back to the table label');
});

test('the panel renders nothing until a watch exists', async () => {
  const template = await readFile(new URL('../src/components/SnapshotWatchPanel.vue', import.meta.url), 'utf8');
  assert.match(template, /<section v-if="entries.length" class="snapshot-watch" aria-label="全量对象进度">/);
  assert.match(template, /<p v-if="live && snapshotObjectProgress\(watch\)" class="muted">\{\{ snapshotObjectProgress\(watch\) \}\}<\/p>/);
});

// ---------------------------------------------------------------------------
// AuditTable
// ---------------------------------------------------------------------------
const auditJS = await compile('AuditTable.vue');

function auditMount(initialFilters) {
  const emitted = [];
  const scope = baseScope({
    exports: {},
    defineProps: () => ({}),
    defineEmits: () => (name, payload) => emitted.push([name, payload]),
  });
  const read = run(auditJS, scope);
  if (initialFilters) read(Object.entries(initialFilters).map(([key, value]) => `filters.${key} = ${JSON.stringify(value)}`).join('; '));
  return { read, emitted, scope };
}

test('the audit filter starts empty and is submitted as a copy', () => {
  const page = auditMount();
  assert.equal(page.read('Object.values(filters).every(value => value === "")'), true);
  page.read('filters.actor = "secadmin"; filters.severity = "high"');
  page.read('submitSearch()');
  assert.equal(page.emitted.length, 1);
  assert.equal(page.emitted[0][0], 'search');
  assert.equal(page.emitted[0][1].actor, 'secadmin');
  assert.equal(page.emitted[0][1].severity, 'high');
  page.read('filters.actor = "changed-after-submit"');
  assert.equal(page.emitted[0][1].actor, 'secadmin', 'the emitted query is a copy, not the live draft');
});

test('resetting the search clears every field and emits an empty query', () => {
  const page = auditMount({ actor: 'a', action: 'b', target: 'c', result: 'd', severity: 'e', plane: 'f', sourceIp: 'g', from: 'h', to: 'i' });
  page.read('resetSearch()');
  assert.equal(page.read('Object.values(filters).every(value => value === "")'), true);
  assert.equal(page.emitted.length, 1);
  assert.equal(page.emitted[0][0], 'search');
  assert.equal(Object.keys(page.emitted[0][1]).length, 0);
});

test('a hash is shortened without its algorithm prefix and a missing hash becomes a dash', () => {
  const page = auditMount();
  assert.equal(page.read('shortHash("sha256:fallback-10021")'), 'fallback-100');
  assert.equal(page.read('shortHash("")'), '-');
  assert.equal(page.read('shortHash("sha256:short")'), 'short');
  assert.equal(page.read('shortHash("plainhashvalue1234")'), 'plainhashval', 'a hash without the prefix is still shortened to 12 characters');
});

test('the audit table exposes search and reset with their accessible names', async () => {
  const template = await readFile(new URL('../src/components/AuditTable.vue', import.meta.url), 'utf8');
  assert.match(template, /<form class="audit-filter" @submit\.prevent="submitSearch">/);
  assert.match(template, /@click="resetSearch"/);
  assert.match(template, /aria-label="级别"/);
  assert.match(template, /aria-label="平面"/);
  assert.match(template, /:disabled="!canExport \|\| busyFormat === 'csv'"/, 'a reader without export permission cannot start a CSV export');
  assert.ok(template.includes(":title=\"canExport ? '导出 CSV' : '当前账号无审计导出权限'\""), 'the disabled button explains why');
});

// ---------------------------------------------------------------------------
// AuthzPanel
// ---------------------------------------------------------------------------
const authzJS = await compile('AuthzPanel.vue');

function authzMount({ user, users = [], policy, canManage = true } = {}) {
  const fullUser = { id: 'u-admin', permissions: ['*'], ...user };
  const props = reactive({
    user: fullUser,
    users,
    roles: [{ id: 'security-auditor', name: '安全审计员' }],
    policy: policy || { permissionCatalog: [] },
    storage: {}, canManage, busyUser: '', mfaSetup: null,
  });
  const emitted = [];
  const scope = baseScope({
    props,
    defineProps: () => props,
    defineEmits: () => (name, ...args) => emitted.push([name, ...args]),
  });
  const read = run(authzJS, scope);
  return { props, read, emitted, scope };
}

const account = (id, extra = {}) => ({
  id, username: id, displayName: id.toUpperCase(), email: `${id}@example.com`,
  roles: [{ id: 'security-auditor' }], status: 'active', mustChangePassword: false,
  mfaEnabled: false, passwordChangedAt: '2026-07-01T00:00:00Z', failedLogins: 0, ...extra,
});

test('the first account is selected when the list arrives', async () => {
  const page = authzMount({ users: [account('alice'), account('bob')] });
  await nextTick();
  assert.equal(page.read('selectedUserId.value'), 'alice');
  assert.equal(page.read('editForm.value.displayName'), 'ALICE');
  assert.equal(page.read('editForm.value.roleId'), 'security-auditor');
});

test('an empty account list leaves nothing selected and does not throw', () => {
  const page = authzMount({ users: [] });
  assert.equal(page.read('selectedUserId.value'), '');
  assert.equal(page.read('selectedUser.value'), undefined);
});

test('selecting an account fills the edit form from that account', () => {
  const page = authzMount({ users: [account('alice'), account('bob', { displayName: 'BOB', roles: [{ id: 'other-role' }] })] });
  page.read('selectUser(props.users[1])');
  assert.equal(page.read('selectedUserId.value'), 'bob');
  assert.equal(page.read('editForm.value.displayName'), 'BOB');
  assert.equal(page.read('editForm.value.email'), 'bob@example.com');
  assert.equal(page.read('editForm.value.roleId'), 'other-role');
});

test('the password state card reports must-change, MFA, change time and failures', () => {
  const page = authzMount({ users: [account('alice', { mustChangePassword: true, mfaEnabled: true, failedLogins: 3, passwordChangedAt: '2026-07-02T03:04:05Z' })] });
  page.read('selectUser(props.users[0])');
  const rows = page.read('selectedPasswordState.value.map(row => row.label + "=" + row.value).join("|")');
  assert.match(rows, /^口令状态=需修改\|MFA=已启用\|变更时间=.*\|失败次数=3$/);
});

test('an account without a password change time shows the placeholder dash', () => {
  const page = authzMount({ users: [account('alice', { passwordChangedAt: undefined })] });
  page.read('selectUser(props.users[0])');
  assert.equal(page.read('selectedPasswordState.value.find(row => row.label === "变更时间").value'), '-');
});

test('a locked account reports locked regardless of its stored status', () => {
  const future = new Date(Date.now() + 60_000).toISOString();
  const page = authzMount({ users: [account('alice', { lockedUntil: future, status: 'active' })] });
  assert.equal(page.read('isLocked(props.users[0])'), true);
  assert.equal(page.read('accountState(props.users[0])'), 'locked');
  assert.equal(page.read('accountStateLabel(props.users[0])'), 'locked');
  const past = new Date(Date.now() - 60_000).toISOString();
  page.props.users = [account('bob', { lockedUntil: past, status: 'disabled' })];
  assert.equal(page.read('isLocked(props.users[0])'), false);
  assert.equal(page.read('accountState(props.users[0])'), 'disabled');
});

test('an account with no lock timestamp is not locked', () => {
  const page = authzMount({ users: [account('alice', { lockedUntil: undefined })] });
  assert.equal(page.read('isLocked(props.users[0])'), false);
});

test('a wildcard permission grants everything and a named permission grants only that', () => {
  const wildcard = authzMount({ user: { permissions: ['*'] } });
  assert.equal(wildcard.read('hasPermission("action:user.manage")'), true);
  assert.equal(wildcard.read('hasPermission("page:audit")'), true);
  const named = authzMount({ user: { permissions: ['page:users'] } });
  assert.equal(named.read('hasPermission("page:users")'), true);
  assert.equal(named.read('hasPermission("action:user.manage")'), false);
  const none = authzMount({ user: { permissions: [] } });
  assert.equal(none.read('hasPermission("page:users")'), false);
});

test('the permission catalog is grouped by layer in a fixed order, dropping unknown layers', () => {
  const policy = { permissionCatalog: [
    { permission: 'page:users', layer: 'page' },
    { permission: 'action:user.manage', layer: 'action' },
    { permission: 'page:roles' },
    { permission: 'page:audit', layer: 'page' },
    { permission: 'weird:thing', layer: 'unknown-layer' },
  ] };
  const page = authzMount({ policy });
  const groups = page.read('catalogStats.value.map(item => item.layer + ":" + item.label + ":" + item.count).join("|")');
  assert.equal(groups, 'page:页面:3|action:动作:1',
    'page comes before action and a permission whose layer is not in the fixed order is not listed');
});

test('a permission with no layer is grouped by the prefix before the colon', () => {
  const policy = { permissionCatalog: [{ permission: 'data:audit.read' }, { permission: 'config:validate' }] };
  const page = authzMount({ policy });
  assert.equal(page.read('catalogStats.value.map(item => item.layer).join(",")'), 'data,config');
  assert.equal(page.read('catalogStats.value.map(item => item.label).join(",")'), '数据,配置');
});

test('high-risk and approval-required counts are independent', () => {
  const policy = { permissionCatalog: [
    { permission: 'a', risk: 'high', approvalRequired: true },
    { permission: 'b', risk: 'low', approvalRequired: true },
    { permission: 'c', risk: 'high', approvalRequired: false },
  ] };
  const page = authzMount({ policy });
  assert.equal(page.read('highRiskPermissionCount.value'), 2);
  assert.equal(page.read('approvalPermissionCount.value'), 2);
});

test('creating a user emits one role id and resets the form to its defaults', () => {
  const page = authzMount();
  page.read('createForm.value.username = "carol"; createForm.value.displayName = "Carol"; createForm.value.roleId = "ops"');
  page.read('submitCreate()');
  assert.equal(page.emitted.length, 1);
  assert.equal(page.emitted[0][0], 'createUser');
  assert.equal(page.emitted[0][1].username, 'carol');
  assert.equal(page.emitted[0][1].roleIds.join(','), 'ops');
  assert.equal(page.read('createForm.value.username'), '');
  assert.equal(page.read('createForm.value.password'), 'Security2026', 'the default password is restored, not the typed one');
  assert.equal(page.read('createForm.value.roleId'), 'security-auditor');
});

test('an update without a selected account emits nothing', () => {
  const page = authzMount({ users: [] });
  page.read('submitUpdate()');
  page.read('submitResetPassword()');
  assert.equal(page.emitted.length, 0);
});

test('an update sends the selected account id with a single role', () => {
  const page = authzMount({ users: [account('alice')] });
  page.read('selectUser(props.users[0])');
  page.read('editForm.value.displayName = "Renamed"; editForm.value.roleId = "ops"');
  page.read('submitUpdate()');
  assert.equal(page.emitted.length, 1);
  assert.equal(page.emitted[0][0], 'updateUser');
  assert.equal(page.emitted[0][1], 'alice');
  assert.equal(page.emitted[0][2].displayName, 'Renamed');
  assert.equal(page.emitted[0][2].roleIds.join(','), 'ops');
});

test('a password reset sends the selected id and the typed password', () => {
  const page = authzMount({ users: [account('alice')] });
  page.read('selectUser(props.users[0]); resetPasswordValue.value = "NewPass2026"');
  page.read('submitResetPassword()');
  assert.equal(page.emitted[0][0], 'resetPassword');
  assert.equal(page.emitted[0][1], 'alice');
  assert.equal(page.emitted[0][2], 'NewPass2026');
});

test('changing the own password clears only the current password field', () => {
  const page = authzMount();
  page.read('passwordForm.value.currentPassword = "old"; passwordForm.value.newPassword = "NewPass2026"');
  page.read('submitChangePassword()');
  assert.equal(page.emitted[0][0], 'changePassword');
  assert.equal(page.emitted[0][1].currentPassword, 'old');
  assert.equal(page.emitted[0][1].newPassword, 'NewPass2026');
  assert.equal(page.read('passwordForm.value.currentPassword'), '');
  assert.equal(page.read('passwordForm.value.newPassword'), 'NewPass2026', 'the new password is kept for a retry');
});

test('an MFA code is emitted once and then cleared', () => {
  const page = authzMount();
  page.read('mfaCode.value = "123456"');
  page.read('submitEnableMFA()');
  assert.equal(page.emitted[0][0], 'enableMfa');
  assert.equal(page.emitted[0][1], '123456');
  assert.equal(page.read('mfaCode.value'), '');
  page.read('mfaCode.value = "654321"');
  page.read('submitDisableMFA()');
  assert.equal(page.emitted[1][0], 'disableMfa');
  assert.equal(page.emitted[1][1], '654321');
  assert.equal(page.read('mfaCode.value'), '');
});

test('the MFA busy flag is scoped to the current user', () => {
  const page = authzMount();
  page.props.busyUser = 'mfa:u-admin';
  assert.equal(page.read('mfaBusy.value'), true);
  page.props.busyUser = 'mfa:u-other';
  assert.equal(page.read('mfaBusy.value'), false);
  page.props.busyUser = 'u-admin';
  assert.equal(page.read('mfaBusy.value'), false, 'a non-MFA action on the same user is not an MFA busy state');
});

test('formatDate falls back to a human phrase for a missing timestamp', () => {
  const page = authzMount();
  assert.equal(page.read('formatDate(undefined)'), '从未登录');
  assert.equal(page.read('formatDate(null)'), '从未登录');
  assert.match(page.read('formatDate("2026-07-02T03:04:05Z")'), /\d{4}/);
});

// ---------------------------------------------------------------------------
// GovernancePanel
// ---------------------------------------------------------------------------
test('the governance panel renders the three planes, their boundaries and pending approvals', async () => {
  const template = await readFile(new URL('../src/components/GovernancePanel.vue', import.meta.url), 'utf8');
  assert.match(template, /v-for="plane in governance.planes"/);
  assert.match(template, /\{\{ plane\.ownerRole \}\} · \{\{ plane\.kind \}\}/);
  assert.match(template, /v-for="boundary in governance.boundaries"/);
  assert.match(template, /\{\{ boundary\.from \}\} → \{\{ boundary\.to \}\}/);
  assert.match(template, /v-for="approval in governance.pendingApprovals"/);
  assert.match(template, /\{\{ approval\.requester \}\} → \{\{ approval\.requiredRole \}\} · \{\{ approval\.desiredStatus \}\} · \{\{ approval\.age \}\}/);
});

test('the governance panel declares the governance prop and nothing else', async () => {
  const script = await scriptOf('GovernancePanel.vue');
  assert.match(script, /defineProps<\{\s*governance: GovernanceSummary;\s*\}\>/);
  assert.equal(/defineEmits/.test(script), false, 'the summary panel is read-only');
});
