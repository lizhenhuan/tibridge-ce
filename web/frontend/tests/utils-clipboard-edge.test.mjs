// Copyright 2026 TenSafe, Inc.
// Edge cases of the clipboard fallback that the happy-path tests do not reach:
// an empty string, a multi-line SQL script, and a focus target that is not an
// HTMLElement (for example document.body itself).
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';

const source = await readFile(new URL('../src/utils/clipboard.ts', import.meta.url), 'utf8');
const javascript = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS } }).outputText;

function harness({ clipboardAPI, execCommandResult = true, activeIsHTMLElement = true } = {}) {
  const created = [];
  const focusCalls = [];
  class FakeHTMLElement {
    focus() { focusCalls.push(this); active.element = this; }
  }
  class FakeTextarea extends FakeHTMLElement {
    constructor() { super(); this.style = {}; created.push(this); }
    select() { this.selected = true; }
    remove() { if (active.element === this) active.element = body; }
  }
  const focused = activeIsHTMLElement ? new FakeHTMLElement() : { name: 'body', nodeType: 1 };
  const body = { appendChild: () => {}, nodeType: 1 };
  const active = { element: focused };
  const scope = {
    exports: {},
    navigator: clipboardAPI === undefined ? {} : { clipboard: clipboardAPI },
    document: {
      get activeElement() { return active.element; },
      createElement: () => new FakeTextarea(),
      body,
      execCommand: () => execCommandResult,
    },
    HTMLElement: FakeHTMLElement,
  };
  vm.runInNewContext(javascript, scope);
  return { copyToClipboard: scope.exports.copyToClipboard, created, active, focused, focusCalls };
}

test('an empty string is still copied rather than treated as a missing value', async () => {
  const { copyToClipboard, created } = harness();
  assert.equal(await copyToClipboard(''), true);
  assert.equal(created[0].value, '', 'the fallback writes the empty string into the textarea');
});

test('a multi-line SQL script survives the round trip byte for byte', async () => {
  const script = 'GRANT SELECT ON app.t TO reader;\n-- 注释\nGRANT INSERT, UPDATE ON app.t TO reader;\n';
  const { copyToClipboard, created } = harness();
  assert.equal(await copyToClipboard(script), true);
  assert.equal(created[0].value, script);
});

test('a non-HTMLElement focus target is not focused and the copy still succeeds', async () => {
  const { copyToClipboard, created, focusCalls } = harness({ activeIsHTMLElement: false });
  assert.equal(await copyToClipboard('x'), true);
  assert.equal(created.length, 1);
  assert.equal(focusCalls.length, 0, 'document.body is not an HTMLElement, so no focus call is made');
});

test('a clipboard object without writeText falls back instead of throwing a TypeError', async () => {
  const { copyToClipboard, created } = harness({ clipboardAPI: {} });
  assert.equal(await copyToClipboard('fallback'), true);
  assert.equal(created.length, 1, 'a present but incomplete clipboard object uses the textarea path');
});

test('a synchronous writeText is awaited and its result is honoured', async () => {
  const calls = [];
  const { copyToClipboard, created } = harness({ clipboardAPI: { writeText: text => { calls.push(text); } } });
  assert.equal(await copyToClipboard('sync api'), true);
  assert.deepEqual(calls, ['sync api']);
  assert.equal(created.length, 0);
});

test('the fallback textarea is positioned off-screen and non-interactive', async () => {
  const { copyToClipboard, created } = harness();
  await copyToClipboard('x');
  assert.match(created[0].style.cssText, /position:\s*fixed/);
  assert.match(created[0].style.cssText, /opacity:\s*0/);
  assert.match(created[0].style.cssText, /pointer-events:\s*none/);
});

test('two copies in a row each create and remove their own textarea', async () => {
  const { copyToClipboard, created } = harness();
  assert.equal(await copyToClipboard('first'), true);
  assert.equal(await copyToClipboard('second'), true);
  assert.equal(created.length, 2);
  assert.equal(created[0].value, 'first');
  assert.equal(created[1].value, 'second');
  assert.equal(created[0].selected && created[1].selected, true);
});
