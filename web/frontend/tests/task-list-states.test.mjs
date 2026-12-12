// Copyright 2026 TenSafe, Inc.
// The task list's loading / empty / error states and the retry semantics, as a
// reader sees them. sync-route-requests.test.mjs covers the request lifecycle;
// this file covers which message, control and stale row a state produces.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';

const panel = await readFile(new URL('../src/components/SyncPanel.vue', import.meta.url), 'utf8');

function block(anchor, until) {
  const start = panel.indexOf(anchor);
  assert.notEqual(start, -1, `missing template anchor: ${anchor}`);
  const end = panel.indexOf(until, start);
  assert.notEqual(end, -1, `missing template end: ${until}`);
  return panel.slice(start, end);
}

test('the task list pending state names the read and the retained earlier failure', () => {
  const markup = block('<template v-if="taskListMode && !tasksLoaded && !currentTaskPage && !taskPageError">', '<template v-else-if="taskListMode && emptyTaskList">');
  assert.match(markup, /class="sync-card sync-loading"/);
  assert.match(markup, /正在读取同步任务…/);
  assert.match(markup, /任务暂时无法读取，请重试。/, 'an earlier global failure is still explained while the first page loads');
});

test('an empty task list offers creation only to an account that may manage', () => {
  const empty = panel.slice(panel.indexOf('v-else-if="taskListMode && emptyTaskList"'));
  const card = empty.slice(0, empty.indexOf('</details>'));
  assert.match(card, /class="sync-card sync-welcome"/);
  assert.match(card, /<h2>还没有同步任务<\/h2>/);
  assert.match(card, /当前账号可以查看同步任务。/, 'a read-only account is told it can look, not create');
  assert.match(card, /<button v-if="canManage"[^>]*class="sync-button primary"/);
});

test('a filtered list with zero rows is not presented as an empty installation', () => {
  const empty = panel.slice(panel.indexOf('v-else-if="currentTaskPage && !taskPageError && !currentTaskPage.total" class="sync-empty" role="status"'));
  const box = empty.slice(0, empty.indexOf('</div>', empty.indexOf('</button>')));
  assert.match(box, /taskFiltersActive \? '没有匹配的任务' : '暂无同步任务'/);
  assert.match(box, /清除筛选/, 'a filter that hides every task can be cleared in place');
});

test('a failed page read keeps the rows and explains that they are stale', () => {
  const start = panel.indexOf('<div v-if="taskPageError" class="sync-read-notice" role="status">');
  const notice = panel.slice(start, panel.indexOf('</div>', panel.indexOf('</button>', start)));
  assert.match(notice, /无法读取任务列表：\{\{ taskPageError \}\}/);
  assert.match(notice, /以下保留该页上次结果。/);
  assert.match(notice, /:disabled="pendingTaskPageQuery === taskPageQuery"/, 'retry cannot be double-submitted');
  assert.match(notice, /pendingTaskPageQuery === taskPageQuery \? '重试中…' : '重试'/);
});

test('the global read failure keeps the last successful task list', () => {
  const alert = panel.match(/<p v-if="taskLoadError" class="sync-alert">[\s\S]*?<\/p>/)[0];
  assert.match(alert, /任务读取失败：\{\{ taskLoadError \}\}/);
  assert.match(alert, /<span v-if="tasksLoaded">，保留上次成功读取的任务。<\/span>/);
  assert.match(alert, /@click="retryTaskList"/);
});

test('row actions and cloning are blocked while the page read is failing', () => {
  const rowStart = panel.indexOf('v-for="task in currentTaskPage.items"');
  const rows = panel.slice(rowStart, panel.indexOf('</tbody>', rowStart));
  assert.ok(rows.includes(':disabled="!canManage || !ordinaryTask(task) || !!busy || !!taskPageError ||'),
    'a stale page must not offer start/pause/resume');
  assert.ok(rows.includes(':disabled="!canManage || !!busy || !!taskPageError" @click="cloneTask(task)"'),
    'cloning from a stale page is blocked too');
});

test('the monitor empty state distinguishes an unread list from a list with no tasks', () => {
  const pending = panel.match(/<div v-else class="sync-probe-pending" role="status">[\s\S]*?<\/div>/)[0];
  assert.match(pending, /<template v-if="taskLoadError"><strong>无法读取任务列表<\/strong>/);
  assert.match(pending, /<strong v-else-if="!tasksLoaded">正在读取任务列表…<\/strong>/);
  assert.match(pending, /<strong>指定任务不可用<\/strong>/);
  assert.match(pending, /<strong>暂无同步任务<\/strong>/);
  assert.match(pending, /前往同步任务/, 'the empty state links to where a task can be created');
});

// ---------------------------------------------------------------------------
// SyncObjectStatus markup
// ---------------------------------------------------------------------------
const objectStatus = await readFile(new URL('../src/components/SyncObjectStatus.vue', import.meta.url), 'utf8');

test('the object status header separates failed, checking, snapshot and incremental counts', () => {
  assert.match(objectStatus, /失败 \{\{ report\.failed \}\} · 检查中 \{\{ report\.initializing - snapshotting \}\} · 全量同步 \{\{ snapshotting \}\} · 增量监听 \{\{ report\.running \}\}/);
  assert.match(objectStatus, /<template v-if="awaitingReport"> · 等待状态报告 \{\{ awaitingReport \}\}<\/template>/);
});

test('a partial report is an alert, not a passive count', () => {
  assert.match(objectStatus, /<p v-if="report\.partial" role="alert">/);
  assert.match(objectStatus, /有 \{\{ report\.failed \}\} 个对象失败，展开查看原因与恢复操作。/);
  assert.match(objectStatus, /失败对象尚未完成同步。/);
  assert.match(objectStatus, /任务当前未运行；恢复任务后可重试失败对象。/);
});

test('the retry button is disabled for a read-only account, a non-running task or a pending retry', () => {
  assert.match(objectStatus, /:disabled="!canManage \|\| busy \|\| taskState !== 'running' \|\| obj\.retry_pending"/);
  assert.match(objectStatus, /\{\{ obj\.retry_pending \? '等待引擎处理重试' : '修复后重试此对象' \}\}/);
});

test('the failed-object filter is announced and its choice is remembered', () => {
  assert.match(objectStatus, /<select v-if="expanded" v-model="filter" aria-label="对象状态筛选" @change="filterTouched = true">/);
  assert.match(objectStatus, /<option value="all">全部对象<\/option><option value="failed">仅失败对象<\/option>/);
});

test('the expand button reports its state to assistive technology', () => {
  assert.match(objectStatus, /:aria-expanded="expanded"/);
  assert.match(objectStatus, /\{\{ expanded \? '收起对象' : '展开对象' \}\} <span aria-hidden="true">\{\{ expanded \? '▴' : '▾' \}\}<\/span>/);
});

test('an unknown object state is explained instead of being counted as running', () => {
  assert.match(objectStatus, /引擎尚未报告 \{\{ awaitingReport \}\} 个对象的状态；不代表这些对象未初始化。/);
});

test('a failed object shows its reason, error code and retry action', () => {
  assert.match(objectStatus, /<p>\{\{ obj\.reason \|\| '请查看该对象的运行日志' \}\}<\/p>/);
  assert.match(objectStatus, /<small v-if="obj\.code">错误代码：\{\{ obj\.code \}\}<\/small>/);
  assert.match(objectStatus, /<span v-else>\{\{ obj\.retry_pending \? '已提交重试，等待确认' : '—' \}\}<\/span>/);
});
