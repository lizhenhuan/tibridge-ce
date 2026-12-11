// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';

const source = await readFile(new URL('../src/utils/clipboard.ts', import.meta.url), 'utf8');
const javascript = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText;

function harness({ clipboardAPI, execCommandResult = true, execCommandThrows = false, copyMovesFocus = true } = {}) {
  const created = [];
  const removed = [];
  class FakeHTMLElement {
    focus() {
      this.focusCalls = (this.focusCalls || 0) + 1;
      active.element = this;
    }
  }
  class FakeTextarea extends FakeHTMLElement {
    constructor() { super(); this.style = {}; created.push(this); }
    select() { this.selected = true; }
    remove() {
      removed.push(this);
      // A real browser moves focus to body when the focused node leaves the DOM.
      if (active.element === this) active.element = body;
    }
  }
  const focused = new FakeHTMLElement();
  const body = new FakeHTMLElement();
  body.appendChild = node => { body.appended = node; };
  const active = { element: focused };  const scope = {
    exports: {},
    navigator: clipboardAPI === undefined ? {} : { clipboard: clipboardAPI },
    document: {
      get activeElement() { return active.element; },
      createElement: () => new FakeTextarea(),
      body,
      execCommand() {
        if (execCommandThrows) throw new Error('blocked');
        if (copyMovesFocus) active.element = created.at(-1);
        return execCommandResult;
      },
    },
    HTMLElement: FakeHTMLElement,
  };
  vm.runInNewContext(javascript, scope);
  return { copyToClipboard: scope.exports.copyToClipboard, created, removed, active, focused };
}

test('the async Clipboard API is preferred and no fallback element is created', async () => {
  const calls = [];
  const { copyToClipboard, created } = harness({ clipboardAPI: { writeText: async text => calls.push(text) } });
  assert.equal(await copyToClipboard('GRANT SELECT ON app.t'), true);
  assert.deepEqual(calls, ['GRANT SELECT ON app.t']);
  assert.equal(created.length, 0, 'no hidden textarea when the Clipboard API works');
});

test('a rejected Clipboard API falls back to a temporary textarea and restores focus', async () => {
  const { copyToClipboard, created, removed, active, focused } = harness({
    clipboardAPI: { writeText: async () => { throw new Error('not allowed'); } },
  });
  assert.equal(await copyToClipboard('复制内容'), true);
  assert.equal(created.length, 1);
  assert.equal(created[0].value, '复制内容');
  assert.equal(created[0].readOnly, true, 'the fallback must not open a mobile keyboard');
  assert.equal(created[0].selected, true);
  assert.deepEqual(removed, [created[0]], 'the temporary textarea leaves the DOM');
  assert.equal(focused.focusCalls, 1, 'focus returns to the element that had it');
  assert.equal(active.element, focused);
  assert.equal(created[0].focusCalls, undefined, 'the temporary textarea is never the focus target');
});

test('a missing Clipboard API still copies through execCommand on plain HTTP', async () => {
  const { copyToClipboard, created } = harness();
  assert.equal(await copyToClipboard('http only'), true);
  assert.equal(created[0].value, 'http only');
});

test('a failed or throwing execCommand reports false instead of raising', async () => {
  assert.equal(await harness({ execCommandResult: false }).copyToClipboard('x'), false);
  assert.equal(await harness({ execCommandThrows: true }).copyToClipboard('x'), false);
});

test('a fallback that keeps focus does not move it back', async () => {
  const { copyToClipboard, focused } = harness({
    clipboardAPI: { writeText: async () => { throw new Error('denied'); } },
    copyMovesFocus: false,
  });
  assert.equal(await copyToClipboard('x'), true);
  assert.equal(focused.focusCalls || 0, 0, 'no redundant focus call when focus never moved');
});
