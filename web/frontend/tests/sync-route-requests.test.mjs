// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref, watch } from 'vue';

const panelSource = await readFile(new URL('../src/components/SyncPanel.vue', import.meta.url), 'utf8');
const script = panelSource.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const ast = ts.createSourceFile('SyncPanel.ts', script, ts.ScriptTarget.Latest, true);

// Collect the declarations a statement needs, following identifiers it reads.
// Only the page-request machinery is under test; the filter refs, task list and
// props are injected so the test does not depend on the whole panel closure.
const injected = new Set(['search', 'statusFilter', 'taskKindFilter', 'dataSourceTaskFilter', 'restoredTaskList',
  'taskPage', 'taskPageSize', 'taskQuickFilter', 'tasks', 'tasksLoaded', 'props', 'mode', 'syncAPI', 'apiBase', 'getAuthToken']);
const names = ['taskListMode', 'taskPageFilters', 'taskPageQuery', 'currentTaskPage', 'taskPageError',
  'taskPageTotal', 'taskFiltersActive', 'loadTaskPage', 'taskListRequestID', 'lastTaskPage',
  'taskPageFailure', 'pendingTaskPageQuery', 'emptyTaskList'];
function closure(names) {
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
  const found = new Set();
  const queue = [...names];
  while (queue.length) {
    const name = queue.pop();
    if (found.has(name) || !declared.has(name) || injected.has(name)) continue;
    found.add(name);
    const text = declared.get(name).getText(ast);
    for (const identifier of text.matchAll(/[A-Za-z_$][\w$]*/g)) {
      if (declared.has(identifier[0])) queue.push(identifier[0]);
    }
  }
  const statements = [...found].map(name => declared.get(name).getText(ast));
  // The list-opening watcher is a bare statement; append it so the test exercises
  // the real entry point instead of calling loadTaskPage by hand.
  for (const statement of ast.statements) {
    const text = statement.getText(ast);
    if (text.startsWith('watch([taskListMode, taskPageQuery]')) statements.push(text);
  }
  return statements.join('\n');
}

const javascript = ts.transpileModule(closure(names), { compilerOptions: { target: ts.ScriptTarget.ES2022 } }).outputText;

function mount() {
  const requests = [];
  const props = reactive({ section: 'tasks', routePath: '/sync/tasks', draftScope: 'operator' });
  // Start off the task list so entering it is a real transition for the watcher.
  const mode = ref('compare');
  const scope = {
    computed, ref, watch, reactive, URLSearchParams, Error, props, mode,
    publicMessage: message => message,
    syncAPI: path => new Promise((resolve, reject) => requests.push({ path, resolve, reject })),
    search: ref(''), statusFilter: ref('all'), taskKindFilter: ref('all'), dataSourceTaskFilter: ref(''),
    restoredTaskList: { search: '', state: 'all', kind: 'all', source: '', page: 1, pageSize: 10 },
    taskPage: ref(1), taskPageSize: ref(10), routeReady: true, tasksLoaded: ref(false),
    tasks: ref([]), taskQuickFilter: ref(''), saveTaskListView: () => {},
  };
  vm.runInNewContext(javascript, scope);
  const read = code => vm.runInContext(code, scope);
  return { requests, props, mode, read, scope };
}

test('opening the task list issues exactly one page request', async () => {
  const page = mount();
  page.read("mode.value = 'tasks'");
  await nextTick();
  assert.equal(page.requests.length, 1, 'the list opens with a single request, not one per watcher');
  assert.match(page.requests[0].path, /^\/tasks\/page\?/);
  page.requests[0].resolve({ items: [], total: 0 });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(page.read('taskPageError.value'), '');
});

test('returning to the list refreshes once without flashing an empty page', async () => {
  const page = mount();
  page.read("mode.value = 'tasks'");
  await nextTick();
  page.requests[0].resolve({ items: [{ id: 'orders' }], total: 1 });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(page.requests.length, 1);

  // Navigate away to a task detail, then come back to the same list query.
  page.read("mode.value = 'detail'");
  await nextTick();
  assert.equal(page.read('currentTaskPage.value.items[0].id'), 'orders', 'leaving the list keeps the retained page');
  page.read("mode.value = 'tasks'");
  await nextTick();
  assert.equal(page.requests.length, 2, 'returning to the list refreshes it once');
  assert.equal(page.read('currentTaskPage.value.items[0].id'), 'orders',
    'the retained rows stay visible while the refresh is in flight instead of flashing empty');
  page.requests[1].resolve({ items: [{ id: 'orders' }], total: 1 });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(page.requests.length, 2, 'the refresh does not fan out into extra requests');
});

test('changing a filter re-reads once and does not stack a second request for the same query', async () => {
  const page = mount();
  page.read("mode.value = 'tasks'");
  await nextTick();
  page.requests[0].resolve({ items: [], total: 0 });
  await new Promise(resolve => setImmediate(resolve));

  page.read('search.value = "orders"');
  await nextTick();
  assert.equal(page.requests.length, 2);
  assert.match(page.requests[1].path, /search=orders/);
  // A second reactive tick for the same query must not fire a third request.
  await nextTick();
  assert.equal(page.requests.length, 2);
});

test('a superseded request resolves into nothing rather than overwriting the current page', async () => {
  const page = mount();
  page.read("mode.value = 'tasks'");
  await nextTick();
  page.read('search.value = "orders"');
  await nextTick();
  assert.equal(page.requests.length, 2);
  // The older request settles last; it must not replace the newer result.
  page.requests[1].resolve({ items: [{ id: 'orders' }], total: 1 });
  await new Promise(resolve => setImmediate(resolve));
  page.requests[0].resolve({ items: [{ id: 'everything' }], total: 9 });
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(page.read('currentTaskPage.value.items[0].id'), 'orders');
  assert.equal(page.read('currentTaskPage.value.total'), 1);
});
