// Copyright 2026 TenSafe, Inc.
// The compare statistics cards are gated on the read being complete. Before the
// fix the block was gated on `compareStats.all` alone, which becomes positive as
// soon as /tasks/options answers — before loadTasks() sets tasksLoaded. In that
// window the card was visible with four dashes, which reads as missing data
// rather than a pending read.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref } from 'vue';

const source = await readFile(new URL('../src/components/SyncPanel.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const ast = ts.createSourceFile('SyncPanel.ts', script, ts.ScriptTarget.Latest, true);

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
    if (found.has(name) || !declared.has(name)) continue;
    found.add(name);
    for (const identifier of declared.get(name).getText(ast).matchAll(/[A-Za-z_$][\w$]*/g)) {
      if (declared.has(identifier[0])) queue.push(identifier[0]);
    }
  }
  return [...found].map(name => declared.get(name).getText(ast)).join('\n');
}

const javascript = ts.transpileModule(closure(['compareStats']), { compilerOptions: { target: ts.ScriptTarget.ES2022 } }).outputText;

function mount() {
  const scope = {
    exports: {}, computed, reactive, ref, nextTick, Object, Array, Number, String,
    tasks: ref([]),
    tasksLoaded: ref(false),
    backendTaskSummary: ref(null),
  };
  // Contextify first: vm.runInNewContext would clone the object, so writes to
  // `scope.tasks` would not reach the refs the component closure reads.
  const context = vm.createContext(scope);
  vm.runInContext(javascript, context);
  const read = code => vm.runInContext(code, context);
  return { read, scope: context };
}

const statsStart = source.indexOf('<div v-if="compareStats.all');
const statsMarkup = source.slice(statsStart, source.indexOf('</div>', statsStart));

test('the statistics block is gated on the read being complete, not on the task count', () => {
  assert.ok(statsMarkup.startsWith('<div v-if="compareStats.all && tasksLoaded" class="sync-stats">'),
    'the block itself must wait for tasksLoaded; otherwise it renders four dashes');
  assert.equal(statsMarkup.includes("tasksLoaded ?"), false,
    'once the block is gated, the per-counter ternaries would be dead branches');
});

test('a populated task list before the read completes does not surface the block', () => {
  const page = mount();
  page.read("tasks.value = [{ id: 'orders' }, { id: 'billing' }]; tasksLoaded.value = false");
  assert.equal(page.read('compareStats.value.all'), 2, 'the count itself is already known');
  assert.equal(page.read('compareStats.value.all > 0 && tasksLoaded.value'), false,
    'the reader must not see a card full of dashes');
});

test('the block appears once the read is marked complete', () => {
  const page = mount();
  page.read("tasks.value = [{ id: 'orders', compare: 'equal' }]; tasksLoaded.value = true");
  assert.equal(page.read('compareStats.value.all > 0 && tasksLoaded.value'), true);
});

test('an empty task list never shows the block, even after the read completes', () => {
  const page = mount();
  page.read('tasksLoaded.value = true');
  assert.equal(page.read('compareStats.value.all'), 0);
  assert.equal(page.read('compareStats.value.all > 0 && tasksLoaded.value'), false);
});

test('the four counters count every task, so paging the list cannot change them', () => {
  // /tasks/options returns the whole task list (Controller.TaskOptions -> c.List()),
  // unlike /tasks/page. The counters are therefore independent of the list page.
  const page = mount();
  page.read(`tasks.value = [
    { id: 'a', compare: 'equal' },
    { id: 'b', compare: 'different' },
    { id: 'c', compare: 'running' },
    { id: 'd', compare: 'repairing' },
    { id: 'e', compare: 'failed:boom' },
    { id: 'f' },
  ]; tasksLoaded.value = true`);
  assert.equal(page.read('compareStats.value.all'), 6);
  assert.equal(page.read('compareStats.value.equal'), 1);
  assert.equal(page.read('compareStats.value.different'), 1, 'a failed comparison is not counted as a difference');
  assert.equal(page.read('compareStats.value.running'), 2, 'repairing counts as an active comparison');
});

test('the counters follow the task list reactively as comparisons finish', () => {
  const page = mount();
  page.read("tasksLoaded.value = true; tasks.value = [{ id: 'a', compare: 'running' }]");
  assert.equal(page.read('compareStats.value.running'), 1);
  page.read("tasks.value = [{ id: 'a', compare: 'equal' }]");
  assert.equal(page.read('compareStats.value.running'), 0);
  assert.equal(page.read('compareStats.value.equal'), 1);
});

test('the search toolbar waits for the same completed read', () => {
  // The stats block and the search toolbar both read compareStats.all, which
  // becomes positive as soon as /tasks/options answers. Both gates must wait
  // for tasksLoaded, otherwise the toolbar appears while the cards are hidden.
  const statsGate = source.match(/<div v-if="([^"]*compareStats\.all[^"]*)" class="sync-stats">/);
  assert.ok(statsGate, 'stats block gate not found');
  assert.ok(statsGate[1].includes('tasksLoaded'), `stats gate must include tasksLoaded, got: ${statsGate[1]}`);

  const toolbarGate = source.match(/<div v-if="([^"]*compareStats\.all \|\| comparePageTotal[^"]*)"/);
  assert.ok(toolbarGate, 'search toolbar gate not found');
  assert.ok(toolbarGate[1].includes('tasksLoaded'), `toolbar gate must include tasksLoaded, got: ${toolbarGate[1]}`);
});
