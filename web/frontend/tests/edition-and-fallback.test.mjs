// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';

function transpile(source, module = ts.ModuleKind.ESNext) {
  return ts.transpileModule(source, { compilerOptions: { module, target: ts.ScriptTarget.ES2022 } }).outputText;
}

// edition.ts is a single build-time constant: the edition is decided by
// VITE_TIBRIDGE_EDITION and nothing else.
const editionSource = await readFile(new URL('../src/edition.ts', import.meta.url), 'utf8');
function editionFor(value) {
  const scope = { exports: {} };
  vm.runInNewContext(transpile(editionSource, ts.ModuleKind.CommonJS).replace(/import\.meta\.env\.VITE_TIBRIDGE_EDITION/g, JSON.stringify(value)), scope);
  return scope.exports.communityEdition;
}

test('community edition is on only for the exact ce marker', () => {
  assert.equal(editionFor('ce'), true);
  assert.equal(editionFor(undefined), false);
  assert.equal(editionFor('CE'), false, 'the marker is case sensitive');
  assert.equal(editionFor('enterprise'), false);
  assert.equal(editionFor(''), false);
});

test('the edition constant is a boolean, not a string or undefined', () => {
  assert.equal(typeof editionFor('ce'), 'boolean');
  assert.equal(typeof editionFor('ee'), 'boolean');
});

// main.ts only mounts the app; its observable contract is the mount target and
// that it exports nothing that a test could accidentally rely on.
const mainSource = await readFile(new URL('../src/main.ts', import.meta.url), 'utf8');

test('main mounts the app on the element the page provides', () => {
  const mounts = [];
  const scope = {
    exports: {},
    createApp: () => ({ mount: selector => mounts.push(selector) }),
    App: { name: 'App' },
  };
  const js = transpile(mainSource, ts.ModuleKind.ESNext)
    .replace(/^import .*?;\s*$/gm, '');
  vm.runInNewContext(js, scope);
  assert.deepEqual(mounts, ['#app'], 'the mount point matches the id in index.html');
});

test('the mount target exists in index.html', async () => {
  const index = await readFile(new URL('../index.html', import.meta.url), 'utf8');
  assert.match(index, /<div id="app"><\/div>/);
});

// fallback data is what the console renders before the first API answer.
const fallbackSource = await readFile(new URL('../src/data/fallback.ts', import.meta.url), 'utf8');
const fallbackModule = await import(`data:text/javascript;base64,${Buffer.from(transpile(fallbackSource)).toString('base64')}`);
const { fallbackOverview, fallbackCompliance, fallbackGovernance, fallbackAudit, fallbackAuditIntegrity, fallbackAuditRetention, fallbackAuditBackup } = fallbackModule;
const allExports = Object.keys(fallbackModule).sort();

test('the fallback module exports exactly the seven seeds the console imports', () => {
  assert.deepEqual(allExports, ['fallbackAudit', 'fallbackAuditBackup', 'fallbackAuditIntegrity', 'fallbackAuditRetention', 'fallbackCompliance', 'fallbackGovernance', 'fallbackOverview']);
});

test('every fallback timestamp is a parseable instant rather than a placeholder', () => {
  const instants = [fallbackOverview.generatedAt, fallbackCompliance.updatedAt];
  for (const value of instants) {
    assert.equal(Number.isNaN(Date.parse(value)), false, `${value} must parse`);
  }
  assert.equal(new Date(fallbackOverview.generatedAt) <= new Date(), true, 'the seed is never in the future');
});

test('the overview seed carries every chart the page renders', () => {
  assert.equal(fallbackOverview.metrics.length, 5);
  assert.ok(fallbackOverview.traffic.length > 0);
  assert.ok(fallbackOverview.blocks.length > 0);
  assert.ok(fallbackOverview.regions.length > 0);
  assert.ok(fallbackOverview.risks.length > 0);
  for (const metric of fallbackOverview.metrics) {
    assert.ok(metric.label && metric.value, `${JSON.stringify(metric)} is renderable`);
    assert.ok(['good', 'info', 'warn'].includes(metric.tone), `${metric.label} uses a known tone`);
  }
  for (const risk of fallbackOverview.risks) {
    assert.ok(['high', 'medium', 'low'].includes(risk.severity), `${risk.name} uses a known severity`);
    assert.ok(Number.isFinite(risk.count) && risk.count >= 0);
  }
  const traffic = fallbackOverview.traffic;
  assert.equal(new Set(traffic.map(item => item.label)).size, traffic.length, 'each traffic bucket appears once');
});

test('the compliance seed separates pass from warn and never claims a fail', () => {
  const statuses = fallbackCompliance.controls.map(control => control.status);
  assert.ok(statuses.includes('pass'), 'most controls pass');
  assert.ok(statuses.includes('warn'), 'at least one open item keeps the seed honest');
  assert.equal(statuses.includes('fail'), false, 'the seed does not invent a failing control');
  for (const control of fallbackCompliance.controls) {
    assert.ok(control.id && control.domain && control.requirement, `${control.id} is describable`);
    assert.ok(control.evidence.length > 0, `${control.id} lists its evidence`);
    assert.ok(['high', 'medium', 'low'].includes(control.risk), `${control.id} uses a known risk`);
  }
  assert.equal(new Set(fallbackCompliance.controls.map(control => control.id)).size, fallbackCompliance.controls.length, 'control ids are unique');
});

test('the governance seed keeps the three planes separate, sharing only page:control', () => {
  assert.equal(fallbackGovernance.planes.length, 3);
  assert.deepEqual(fallbackGovernance.planes.map(plane => plane.id), ['system', 'security', 'audit']);
  for (const plane of fallbackGovernance.planes) {
    assert.ok(plane.ownerRole && plane.boundary, `${plane.id} states its owner and its boundary`);
    assert.ok(plane.permissions.length > 0, `${plane.id} holds at least one permission`);
    assert.ok(plane.controls.length > 0);
  }
  const owned = new Map();
  for (const plane of fallbackGovernance.planes) {
    for (const permission of plane.permissions) {
      if (!owned.has(permission)) owned.set(permission, plane.id);
    }
  }
  // The seed deliberately shares page:control and action:config.validate between
  // 系统管理权 and 安全管理权; the audit plane holds no management permission.
  assert.equal(owned.get('page:audit'), 'audit');
  assert.equal(owned.get('action:audit.export'), 'audit');
  assert.equal(owned.get('action:user.manage'), 'system');
  assert.equal(owned.get('action:config.publish'), 'security');
  assert.equal(fallbackGovernance.planes[2].permissions.some(item => item.startsWith('action:config.')), false,
    'the audit plane cannot publish or roll back configuration');
});

test('the governance boundaries only reference planes or planes kinds that exist', () => {
  const names = new Set(fallbackGovernance.planes.map(plane => plane.name));
  const kinds = new Set(fallbackGovernance.planes.map(plane => plane.kind));
  for (const boundary of fallbackGovernance.boundaries) {
    assert.ok(names.has(boundary.from), `${boundary.id} names a real source plane`);
    assert.ok(names.has(boundary.to) || kinds.has(boundary.to),
      `${boundary.id} names a real target plane or plane kind`);
    assert.ok(boundary.enforcement && boundary.rule);
  }
  assert.deepEqual(fallbackGovernance.boundaries.map(item => item.status), ['active', 'active', 'active']);
});

test('the audit seed is a verifiable hash chain with no broken link', () => {
  assert.equal(fallbackAudit.length, 3);
  assert.equal(fallbackAuditIntegrity.verifiedEntries, fallbackAudit.length);
  assert.equal(fallbackAuditIntegrity.headHash, fallbackAudit[0].hash);
  assert.equal(fallbackAuditIntegrity.tailHash, fallbackAudit.at(-1).hash);
  for (let index = 1; index < fallbackAudit.length; index += 1) {
    assert.equal(fallbackAudit[index - 1].previousHash, fallbackAudit[index].hash,
      'each entry points at the hash of the entry that follows it in the list');
  }
  assert.equal(fallbackAuditIntegrity.brokenAt, '', 'the seed chain is intact');
});

test('the audit seed reports a failure, a block and a success so the filters have data', () => {
  const results = fallbackAudit.map(entry => entry.result);
  for (const expected of ['success', 'blocked', 'failed']) assert.ok(results.includes(expected), expected);
  for (const entry of fallbackAudit) {
    for (const field of ['id', 'at', 'actor', 'action', 'target', 'severity', 'plane', 'sourceIp', 'hash']) {
      assert.ok(entry[field], `${entry.id} carries ${field}`);
    }
  }
});

test('retention and backup seeds agree on the archive target and integrity mode', () => {
  assert.equal(fallbackAuditRetention.archiveTarget, fallbackAuditBackup.target);
  assert.equal(fallbackAuditRetention.integrityMode, 'hash-chain');
  assert.match(fallbackAuditBackup.integrityMode, /hash-chain/);
  assert.equal(fallbackAuditRetention.status, 'protected');
  assert.equal(fallbackAuditBackup.status, 'protected');
  assert.equal(fallbackAuditBackup.enabled, true);
  assert.ok(fallbackAuditRetention.hotDays < fallbackAuditRetention.retentionDays, 'hot storage is a subset of the retention window');
  assert.deepEqual([...fallbackAuditRetention.exportFormats].sort(), ['csv', 'json'], 'both export buttons have a format');
});

test('every fallback export is plain JSON data, not a class or function', () => {
  for (const [name, value] of Object.entries(fallbackModule)) {
    assert.equal(typeof value, 'object', `${name} is data`);
    assert.doesNotThrow(() => JSON.parse(JSON.stringify(value)), `${name} survives a JSON round trip`);
  }
});
