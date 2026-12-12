// Copyright 2026 TenSafe, Inc.
// The compare page's three states (loading / empty / error) and its retry
// semantics. sync-operations.test.mjs already covers the request race; this file
// covers the derived state a reader actually sees: which message is shown, when
// the stale rows are retained, and that the retry button re-reads only its own
// page.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref, watch } from 'vue';

const source = await readFile(new URL('../src/components/SyncPanel.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const ast = ts.createSourceFile('SyncPanel.ts', script, ts.ScriptTarget.Latest, true);

const names = ['comparePageFilters', 'comparePageQuery', 'currentComparePage', 'comparePageError',
  'comparePageTotal', 'comparePageCount', 'comparePageStart', 'compareRows', 'changeComparePage', 'loadComparePage'];
const declared = new Map();
for (const statement of ast.statements) {
  if (ts.isVariableStatement(statement)) {
    for (const declaration of statement.declarationList.declarations) {
      if (ts.isIdentifier(declaration.name)) declared.set(declaration.name.text, statement);
    }
  } else if (ts.isFunctionDeclaration(statement) && statement.name) {
    declared.set(statement.name.text, statement);
  }
}
const selected = [...declared.entries()].filter(([name]) => names.includes(name)).map(([, statement]) => statement.getText(ast));
const watchers = ast.statements.map(statement => statement.getText(ast))
  .filter(text => text.startsWith('watch([compareSearch, comparePageSize]') || text.startsWith('watch(comparePageCount,'));
const javascript = ts.transpileModule([...selected, ...watchers].join('\n'), {
  compilerOptions: { target: ts.ScriptTarget.ES2022 },
}).outputText;

function mount() {
  const requests = [];
  const scope = {
    exports: {}, computed, reactive, ref, watch, nextTick, URLSearchParams, Error, Object, Number, Math, Array, String,
    compareSearch: ref(''), comparePage: ref(1), comparePageSize: ref(10),
    lastComparePage: ref(), comparePageFailure: ref(), compareListRequestID: 0, pendingComparePageQuery: ref(''),
    tasks: ref([]),
    taskCompareExecution: task => ({ time: task.last_compared_at, event: '完成', kind: '手动执行', objects: task.objects?.length + ' 个对象', criteria: '未限定' }),
    compareFilterSummary: () => '',
    publicMessage: message => message,
    syncAPI: path => new Promise((resolve, reject) => requests.push({ path, resolve, reject })),
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { requests, read, scope };
}

async function settle() {
  for (let turn = 0; turn < 6; turn += 1) {
    await nextTick();
    await new Promise(resolve => setImmediate(resolve));
  }
}

test('before the first page the compare card is in its loading state', () => {
  const page = mount();
  assert.equal(page.read('currentComparePage.value'), undefined);
  assert.equal(page.read('comparePageError.value'), '');
  assert.equal(page.read('compareRows.value.length'), 0);
  assert.equal(page.read('comparePageTotal.value'), 0);
});

test('a successful first page fills the rows and clears the total from another filter', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [{ id: 'orders', compare: 'equal' }], total: 7 });
  await read;
  assert.equal(page.read('currentComparePage.value.items[0].id'), 'orders');
  assert.equal(page.read('comparePageTotal.value'), 7);
  assert.equal(page.read('comparePageCount.value'), 1);
  assert.equal(page.read('compareRows.value[0].task.id'), 'orders');
  assert.equal(page.read('pendingComparePageQuery.value'), '');
});

test('a page read for a different query is never shown as the current page', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [{ id: 'orders' }], total: 7 });
  await read;
  page.read('compareSearch.value = "payments"');
  await settle();
  assert.equal(page.read('currentComparePage.value'), undefined, 'the previous result is not presented as the new one');
  assert.equal(page.read('comparePageTotal.value'), 0, 'the pagination total belongs to the old filter');
  assert.equal(page.read('comparePageError.value'), '', 'a changed filter is not an error');
});

test('a failed read keeps the previous rows and names the failure for that query only', async () => {
  const page = mount();
  const first = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [{ id: 'orders' }], total: 7 });
  await first;
  const second = page.read('loadComparePage()');
  page.requests[1].reject(new Error('network unavailable'));
  await second;
  assert.equal(page.read('comparePageError.value'), 'network unavailable');
  assert.equal(page.read('currentComparePage.value.items[0].id'), 'orders', 'the last good page stays visible');
  assert.equal(page.read('compareRows.value.length'), 1);

  // Changing the filter moves away from the failed query: no error, no stale page.
  page.read('compareSearch.value = "payments"');
  await settle();
  assert.equal(page.read('comparePageError.value'), '');
  assert.equal(page.read('currentComparePage.value'), undefined);
});

test('a failed read with no previous result does not leave an error stuck on the old query', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].reject(new Error('connection refused'));
  await read;
  assert.equal(page.read('comparePageError.value'), 'connection refused');
  assert.equal(page.read('currentComparePage.value'), undefined);
  page.read('comparePage.value = 2');
  await settle();
  assert.equal(page.read('comparePageError.value'), '', 'the error belongs to the query that failed');
});

test('a rejected read is described with a fallback when the error carries no message', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].reject(new Error(''));
  await read;
  assert.equal(page.read('comparePageError.value'), '请稍后重试。', 'an empty reason is replaced by an actionable sentence');
});

test('retry re-reads the same query and keeps the retained rows until it answers', async () => {
  const page = mount();
  const first = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [{ id: 'orders' }], total: 7 });
  await first;
  const failed = page.read('loadComparePage()');
  page.requests[1].reject(new Error('connection lost'));
  await failed;
  const retry = page.read('loadComparePage()');
  assert.equal(page.read('pendingComparePageQuery.value'), page.read('comparePageQuery.value'), 'the retry is marked pending for its own query');
  assert.equal(page.read('comparePageError.value'), 'connection lost', 'the failure stays visible until the retry answers');
  assert.equal(page.read('compareRows.value.length'), 1, 'the stale rows stay on screen');
  page.requests[2].resolve({ items: [{ id: 'orders' }, { id: 'billing' }], total: 2 });
  await retry;
  assert.equal(page.read('comparePageError.value'), '');
  assert.equal(page.read('compareRows.value.length'), 2);
  assert.equal(page.read('pendingComparePageQuery.value'), '');
});

test('a superseded read cannot overwrite the page a newer read produced', async () => {
  const page = mount();
  const old = page.read('loadComparePage()');
  page.read('compareSearch.value = "payments"');
  await settle();
  const current = page.read('loadComparePage()');
  page.requests[1].resolve({ items: [{ id: 'payments' }], total: 1 });
  await current;
  page.requests[0].resolve({ items: [{ id: 'stale' }], total: 9 });
  await old;
  assert.equal(page.read('currentComparePage.value.items[0].id'), 'payments');
  assert.equal(page.read('comparePageTotal.value'), 1, 'the stale total is dropped with the stale page');
});

test('an empty page and a filtered-out page are distinct states', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [], total: 0 });
  await read;
  assert.equal(page.read('currentComparePage.value.total'), 0);
  assert.equal(page.read('compareRows.value.length'), 0);
  assert.equal(page.read('comparePageError.value'), '');
  page.read('compareSearch.value = "nothing-matches"');
  await settle();
  const filtered = page.read('loadComparePage()');
  page.requests[1].resolve({ items: [], total: 0 });
  await filtered;
  assert.equal(page.read('compareSearch.value.trim()'), 'nothing-matches');
  assert.equal(page.read('currentComparePage.value.total'), 0, 'a filtered zero is still a real answer, not a loading state');
});

test('changing the page size resets the page to the first one', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [], total: 45 });
  await read;
  assert.equal(page.read('comparePageCount.value'), 5);
  page.read('comparePage.value = 4');
  await settle();
  assert.equal(page.read('comparePage.value'), 4);
  page.read('comparePageSize.value = 50');
  await settle();
  assert.equal(page.read('comparePage.value'), 1, 'a larger page size returns to the first page');
});

test('a shrinking page count clamps the current page back into range', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [], total: 45 });
  await read;
  assert.equal(page.read('comparePageCount.value'), 5);
  page.read('comparePage.value = 5');
  await settle();
  const smaller = page.read('loadComparePage()');
  page.requests[1].resolve({ items: [], total: 3 });
  await smaller;
  assert.equal(page.read('comparePageCount.value'), 1);
  assert.equal(page.read('comparePage.value'), 1);
});

test('changeComparePage clamps to the valid range', () => {
  const page = mount();
  page.read('loadComparePage()');
  page.requests[0].resolve({ items: [], total: 25 });
  return Promise.resolve().then(async () => {
    await settle();
    assert.equal(page.read('comparePageCount.value'), 3);
    page.read('changeComparePage(99)');
    assert.equal(page.read('comparePage.value'), 3, 'a page past the end clamps to the last page');
    page.read('changeComparePage(-4)');
    assert.equal(page.read('comparePage.value'), 1, 'a page before the start clamps to the first page');
    page.read('changeComparePage(2)');
    assert.equal(page.read('comparePage.value'), 2);
  });
});

test('the page start offset follows the page and the page size', async () => {
  const page = mount();
  const read = page.read('loadComparePage()');
  page.requests[0].resolve({ items: [], total: 100 });
  await read;
  page.read('comparePage.value = 3');
  await settle();
  assert.equal(page.read('comparePageStart.value'), 20);
  page.read('comparePageSize.value = 20');
  await settle();
  assert.equal(page.read('comparePage.value'), 1);
  assert.equal(page.read('comparePageStart.value'), 0);
});

// ---------------------------------------------------------------------------
// Template: which of the three states a reader is shown, and the retry button.
// ---------------------------------------------------------------------------
const panel = source;

function block(anchor, until) {
  const start = panel.indexOf(anchor);
  assert.notEqual(start, -1, `missing template anchor: ${anchor}`);
  const end = panel.indexOf(until, start);
  assert.notEqual(end, -1, `missing template end: ${until}`);
  return panel.slice(start, end);
}

test('the compare card shows a loading line while the first page is unread', () => {
  const markup = block('<p v-else-if="!currentComparePage" class="sync-loading" role="status">', '<div v-if="compareRows.length"');
  assert.match(markup, /正在读取当前校验任务…/);
  assert.equal(/sync-empty/.test(markup), false, 'an unread page is not presented as an empty environment');
});

test('the compare card shows an empty state only for a page that answered with zero rows', () => {
  const markup = block('<div v-else-if="currentComparePage && !comparePageError && !currentComparePage.total" class="sync-empty" role="status">', '<nav v-if="comparePageTotal"');
  assert.match(markup, /compareSearch\.trim\(\) \? '没有匹配的校验任务' : '暂无可校验的同步任务'/);
  assert.match(markup, /v-if="!compareSearch\.trim\(\)">先创建同步任务/);
  assert.match(markup, /v-if="compareSearch\.trim\(\)" class="sync-link" @click="compareSearch = ''">清除搜索/);
  assert.match(markup, /v-else class="sync-link" @click="navigateToSection\('tasks'\)">前往同步任务/);
});

test('an empty environment and an unread environment cannot both be claimed', () => {
  assert.ok(panel.indexOf('class="sync-loading" role="status">正在读取当前校验任务…') < panel.indexOf('!currentComparePage.total" class="sync-empty" role="status"'),
    'the loading branch comes first, so a zero-row answer wins once it arrives');
  assert.match(panel, /v-else-if="!currentComparePage" class="sync-loading" role="status"/);
  assert.match(panel, /v-else-if="currentComparePage && !comparePageError && !currentComparePage\.total"/);
});

test('the compare read failure keeps the retained rows and says so', () => {
  const markup = block('<div v-if="comparePageError" class="sync-read-notice" role="status">', '<p v-else-if="!currentComparePage"');
  assert.match(markup, /无法读取校验任务：\{\{ comparePageError \}\}/);
  assert.match(markup, /<template v-if="compareRows.length">。以下保留该页上次结果。<\/template>/,
    'the retained-rows note is only shown when there are rows to retain');
  assert.match(markup, /:disabled="pendingComparePageQuery === comparePageQuery" @click="loadComparePage"/,
    'retry re-reads the compare page and cannot be double-submitted');
  assert.match(markup, /pendingComparePageQuery === comparePageQuery \? '重试中…' : '重试'/);
});

test('a stale compare page cannot start a repair or edit a schedule', () => {
  const rowStart = panel.indexOf('v-for="{ task, execution } in compareRows"');
  const rows = panel.slice(rowStart, panel.indexOf('</tbody>', rowStart));
  const scheduleDisabled = rows.match(/:disabled="!canManage \|\| !!busy \|\| !!comparePageError"/g) || [];
  assert.ok(scheduleDisabled.length >= 5, 'every schedule and range control is disabled while the page read is failing');
  assert.ok(rows.includes(':disabled="!canManage || !ordinaryTask(task) || !!busy || !!comparePageError ||'),
    'the repair button is disabled on a stale page');
});

test('the compare header refresh reads the whole task list and shows its own pending label', () => {
  const head = block('<div class="sync-card-head"><div><strong>任务校验</strong>', '<div v-if="comparePageError"');
  assert.match(head, /@click="loadTasks\(true\)"/);
  assert.match(head, /pendingComparePageQuery === comparePageQuery \? '读取中…' : '刷新'/);
});

test('the compare pagination reports the visible range only when rows exist', () => {
  const nav = block('<nav v-if="comparePageTotal" class="sync-pagination sync-task-pagination" aria-label="校验任务分页">', '</nav>');
  assert.match(nav, /<span v-if="compareRows\.length">共 \{\{ comparePageTotal \}\} 个任务 · 显示 \{\{ comparePageStart \+ 1 \}\}–\{\{ comparePageStart \+ compareRows\.length \}\} 项<\/span>/);
  assert.match(nav, /<span v-else>第 \{\{ comparePage \}\} 页<\/span>/);
  assert.match(nav, /:disabled="comparePage <= 1" @click="changeComparePage\(comparePage - 1\)"/);
  assert.match(nav, /:disabled="comparePage >= comparePageCount" @click="changeComparePage\(comparePage \+ 1\)"/);
});

test('the compare stats cards show a dash until the task list has been read', () => {
  const stats = block('<div v-if="compareStats.all" class="sync-stats">', '<div class="sync-card">');
  assert.match(stats, /\{\{ tasksLoaded \? compareStats\.all : '—' \}\}/);
  assert.match(stats, /\{\{ tasksLoaded \? compareStats\.equal : '—' \}\}/);
  assert.match(stats, /\{\{ tasksLoaded \? compareStats\.different : '—' \}\}/);
  assert.match(stats, /\{\{ tasksLoaded \? compareStats\.running : '—' \}\}/);
});
