// Copyright 2026 TenSafe, Inc.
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

test('the task list renders an explicit pending state before the first page arrives', () => {
  const markup = block('<template v-if="taskListMode && !tasksLoaded && !currentTaskPage && !taskPageError">', '<template v-else-if="taskListMode && emptyTaskList">');
  assert.match(markup, /class="sync-card sync-loading"/);
  assert.match(markup, /正在读取同步任务…/);
  assert.match(markup, /任务暂时无法读取，请重试。/, 'an earlier global read failure is still explained');
});

test('an empty first page shows the onboarding card only when no filter hides the tasks', () => {
  const empty = panel.slice(panel.indexOf('v-else-if="taskListMode && emptyTaskList"'));
  const card = empty.slice(0, empty.indexOf('</details>'));
  assert.match(card, /class="sync-card sync-welcome"/);
  assert.match(card, /<h2>还没有同步任务<\/h2>/);
  assert.match(card, /在画布中连接数据库、选表并启动同步。/);
  assert.match(card, /当前账号可以查看同步任务。/, 'a read-only account is not offered creation');
  assert.match(card, /<button v-if="canManage"[^>]*class="sync-button primary"/);
  assert.match(empty, /v-else-if="currentTaskPage && !taskPageError && !currentTaskPage\.total" class="sync-empty" role="status"/,
    'a filtered result with zero rows is a different message from a brand-new installation');
  assert.match(empty, /taskFiltersActive \? '没有匹配的任务' : '暂无同步任务'/);
});

test('a failed page read keeps the previous rows and names the retry action', () => {
  const start = panel.indexOf('<div v-if="taskPageError" class="sync-read-notice" role="status">');
  const notice = panel.slice(start, panel.indexOf('</div>', panel.indexOf('</button>', start)));
  assert.match(notice, /无法读取任务列表：\{\{ taskPageError \}\}/);
  assert.match(notice, /以下保留该页上次结果。/, 'the reader is told the rows below are stale, not live');
  assert.match(notice, /:disabled="pendingTaskPageQuery === taskPageQuery"/, 'retry cannot be double-submitted');
  assert.match(notice, /pendingTaskPageQuery === taskPageQuery \? '重试中…' : '重试'/);
});

test('a global task read failure explains that earlier results are retained', () => {
  const alert = panel.match(/<p v-if="taskLoadError" class="sync-alert">[\s\S]*?<\/p>/)[0];
  assert.match(alert, /任务读取失败：\{\{ taskLoadError \}\}/);
  assert.match(alert, /<span v-if="tasksLoaded">，保留上次成功读取的任务。<\/span>/);
  assert.match(alert, /@click="retryTaskList"/);
});

test('task row actions are disabled while the page read is failing', () => {
  // Anchor on the real page renderer. The previous anchor ('currentTaskPage?.items')
  // never existed, so the slice started at -1 and asserted against the whole file.
  const rowStart = panel.indexOf('v-for="task in currentTaskPage.items"');
  const rows = panel.slice(rowStart, panel.indexOf('</tbody>', rowStart));
  assert.ok(rows.includes(':disabled="!canManage || !ordinaryTask(task) || !!busy || !!taskPageError ||'),
    'a stale page must not offer start/pause/resume');
  assert.ok(rows.includes(':disabled="!canManage || !!busy || !!taskPageError" @click="cloneTask(task)"'),
    'cloning from a stale page must also be blocked');
});

test('the compare page mirrors the same pending, retained and retry semantics', () => {
  assert.ok(panel.includes('<button class="sync-button" :disabled="pendingComparePageQuery === comparePageQuery" @click="loadTasks(true)">'));
  assert.match(panel, /无法读取校验任务：\{\{ comparePageError \}\}/);
  assert.match(panel, /以下保留该页上次结果。/);
  assert.match(panel, /@click="loadComparePage">\{\{ pendingComparePageQuery === comparePageQuery \? '重试中…' : '重试' }}/,
    'the compare retry re-reads only its own page');
  assert.ok(panel.includes(':disabled="!canManage || !ordinaryTask(task) || !!busy || !!comparePageError ||'),
    'a stale compare page cannot launch a repair');
});

test('the monitor page distinguishes an unread list from a list with no tasks', () => {
  const pending = panel.match(/<div v-else class="sync-probe-pending" role="status">[\s\S]*?<\/div>/)[0];
  assert.match(pending, /<template v-if="taskLoadError"><strong>无法读取任务列表<\/strong>/);
  assert.match(pending, /<strong v-else-if="!tasksLoaded">正在读取任务列表…<\/strong>/);
  assert.match(pending, /<strong>指定任务不可用<\/strong>/);
  assert.match(pending, /<strong>暂无同步任务<\/strong>/);
  assert.match(pending, /前往同步任务/, 'the empty state links to the page where a task can be created');
});
