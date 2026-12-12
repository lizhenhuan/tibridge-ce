// Copyright 2026 TenSafe, Inc.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';

const source = await readFile(new URL('../src/api/client.ts', import.meta.url), 'utf8');
const javascript = ts.transpileModule(source, { compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 } }).outputText;

// The module reads import.meta.env and window.localStorage at load time and
// calls the global fetch. Both are injected per test so the real module body
// runs unchanged.
const TOKEN_KEY = 'security-product.auth.token';
function load({ apiBase = '', stored, fetch } = {}) {
  const writes = [];
  const store = new Map(stored === undefined ? [] : [[TOKEN_KEY, stored]]);
  const calls = [];
  const scope = {
    exports: {}, console, Error, Headers, URLSearchParams, JSON, Promise, Blob,
    fetch: (url, init) => {
      calls.push({ url, init });
      return fetch ? fetch(url, init) : Promise.resolve({ ok: true, status: 200, statusText: 'OK', text: async () => '{}', json: async () => ({}), blob: async () => new Blob(['']) });
    },
    window: {
      localStorage: {
        getItem: key => (store.has(key) ? store.get(key) : null),
        setItem: (key, value) => { writes.push([key, value]); store.set(key, value); },
        removeItem: key => { writes.push([key, null]); store.delete(key); },
      },
    },
  };
  vm.runInNewContext(javascript.replace(/import\.meta\.env\.VITE_API_BASE/g, JSON.stringify(apiBase)), scope);
  return { api: scope.exports.api, request: scope.exports.request, calls, writes, setToken: scope.exports.setAuthToken, getToken: scope.exports.getAuthToken };
}

function respond({ ok = true, status = 200, statusText = 'OK', body = '{}' } = {}) {
  return async () => ({ ok, status, statusText, text: async () => body, json: async () => JSON.parse(body), blob: async () => new Blob([body]) });
}

test('a request sends JSON content type and the stored bearer token', async () => {
  const client = load({ stored: 'token-abc' });
  await client.api.health();
  assert.equal(client.calls.length, 1);
  assert.equal(client.calls[0].url, '/api/health');
  assert.equal(client.calls[0].init.headers.get('Content-Type'), 'application/json');
  assert.equal(client.calls[0].init.headers.get('Authorization'), 'Bearer token-abc');
});

test('a request without a stored token sends no authorization header at all', async () => {
  const client = load();
  await client.api.health();
  assert.equal(client.calls[0].init.headers.get('Authorization'), null);
});

test('the configured API base prefixes every path, including downloads', async () => {
  const client = load({ apiBase: 'https://console.example.com' });
  await client.api.auditExport('csv', { actor: 'secadmin' });
  assert.equal(client.calls[0].url, 'https://console.example.com/api/audit/export?format=csv&actor=secadmin');
});

test('a post body is passed through and caller headers survive the merge', async () => {
  const client = load();
  await client.api.login('admin', 'secret', 'cap-1', '1234');
  assert.equal(client.calls[0].init.method, 'POST');
  assert.equal(client.calls[0].init.body, JSON.stringify({ username: 'admin', password: 'secret', captchaId: 'cap-1', captchaAnswer: '1234' }));
  await client.request('/api/x', { headers: { 'X-Trace': 't1' } });
  assert.equal(client.calls[1].init.headers.get('X-Trace'), 't1', 'caller headers are kept');
  assert.equal(client.calls[1].init.headers.get('Content-Type'), 'application/json', 'json content type is forced');
});

test('a non-2xx response rejects with the server error text', async () => {
  const client = load({ fetch: respond({ ok: false, status: 403, statusText: 'Forbidden', body: 'permission denied' }) });
  await assert.rejects(client.api.users(), /permission denied/);
});

test('a non-2xx response with an empty body falls back to the HTTP status text', async () => {
  const client = load({ fetch: respond({ ok: false, status: 502, statusText: 'Bad Gateway', body: '' }) });
  await assert.rejects(client.api.overview(), error => {
    assert.equal(error.message, 'Bad Gateway');
    return true;
  });
});

test('only the download path unwraps a JSON error envelope', async () => {
  const payload = JSON.stringify({ error: '审计导出被拒绝' });
  const download = load({ fetch: respond({ ok: false, status: 403, statusText: 'Forbidden', body: payload }) });
  await assert.rejects(download.api.auditExport('json'), /审计导出被拒绝/);
  // request() does not unwrap the envelope: the raw JSON text becomes the message.
  const plain = load({ fetch: respond({ ok: false, status: 403, statusText: 'Forbidden', body: payload }) });
  await assert.rejects(plain.api.users(), error => {
    assert.equal(error.message, payload);
    return true;
  });
});

test('a successful request parses the JSON body', async () => {
  const client = load({ fetch: respond({ body: JSON.stringify({ status: 'ok', version: 'v1' }) }) });
  assert.deepEqual(await client.api.health(), { status: 'ok', version: 'v1' });
});

test('a 204 response resolves to undefined instead of parsing an empty body', async () => {
  const client = load({ fetch: async () => ({ ok: true, status: 204, statusText: 'No Content', text: async () => '', json: async () => { throw new SyntaxError('Unexpected end of JSON input'); } }) });
  assert.equal(await client.api.logout(), undefined);
});

test('a body that is not valid JSON rejects instead of resolving a partial value', async () => {
  const client = load({ fetch: respond({ body: '<html>proxy error</html>' }) });
  await assert.rejects(client.api.roles(), SyntaxError);
});

test('a transport failure is reported through the original error', async () => {
  const failure = new TypeError('Failed to fetch');
  const client = load({ fetch: async () => { throw failure; } });
  await assert.rejects(client.api.license(), error => error === failure);
});

test('an aborted request surfaces the abort reason instead of a stale value', async () => {
  const client = load({ fetch: async () => { throw new DOMException('The operation was aborted.', 'AbortError'); } });
  await assert.rejects(client.api.auditRetention(), error => error.name === 'AbortError');
});

test('audit queries skip empty values and encode what remains', async () => {
  const client = load();
  await client.api.audit({ actor: '  secadmin  ', action: '', result: undefined, severity: '   ', plane: '审计面', from: '2026-07-01', to: '2026-07-05' });
  const url = new URL(client.calls[0].url, 'http://test.invalid');
  assert.equal(url.pathname, '/api/audit');
  assert.deepEqual([...url.searchParams.keys()], ['actor', 'plane', 'from', 'to'], 'empty and blank filters never reach the wire');
  assert.equal(url.searchParams.get('actor'), 'secadmin', 'values are trimmed');
  assert.equal(url.searchParams.get('plane'), '审计面');
});

test('an audit query with nothing set produces no query string at all', async () => {
  const client = load();
  await client.api.audit({});
  assert.equal(client.calls[0].url, '/api/audit');
  await client.api.audit();
  assert.equal(client.calls[1].url, '/api/audit');
});

test('the export format always precedes the audit filters', async () => {
  const client = load();
  await client.api.auditExport('json', { target: 'security-product', sourceIp: '192.0.2.10' });
  const url = new URL(client.calls[0].url, 'http://test.invalid');
  assert.equal(url.pathname, '/api/audit/export');
  assert.equal(url.search, '?format=json&target=security-product&sourceIp=192.0.2.10');
});

test('setAuthToken persists a token and removes the key when emptied', () => {
  const client = load({ stored: 'old' });
  assert.equal(client.getToken(), 'old');
  client.setToken('new');
  assert.equal(client.getToken(), 'new');
  assert.deepEqual(client.writes.at(-1), [TOKEN_KEY, 'new']);
  client.setToken('');
  assert.equal(client.getToken(), '');
  assert.deepEqual(client.writes.at(-1), [TOKEN_KEY, null], 'an empty token removes the key instead of storing ""');
});

test('a token set after load is used by the following request', async () => {
  const client = load();
  client.setToken('issued-later');
  await client.api.me();
  assert.equal(client.calls[0].init.headers.get('Authorization'), 'Bearer issued-later');
});

test('a download resolves the body as a blob and sends the bearer token', async () => {
  const client = load({ stored: 'tok', fetch: respond({ body: 'a,b\n1,2\n' }) });
  const blob = await client.api.auditExport('csv');
  assert.ok(blob instanceof Blob);
  assert.equal(await blob.text(), 'a,b\n1,2\n');
  assert.equal(client.calls[0].init.headers.get('Authorization'), 'Bearer tok');
  assert.equal(client.calls[0].init.headers.get('Content-Type'), null, 'a GET download does not declare a JSON body');
});

test('a successful download does not need a JSON body', async () => {
  const client = load({ fetch: async () => ({ ok: true, status: 200, statusText: 'OK', blob: async () => new Blob(['binary']), json: async () => { throw new SyntaxError('not json'); } }) });
  assert.equal(await (await client.api.auditExport('csv')).text(), 'binary');
});

test('the download error path reads the plain text of a non-JSON failure', async () => {
  const client = load({ fetch: respond({ ok: false, status: 500, statusText: 'Server Error', body: 'export handler crashed' }) });
  await assert.rejects(client.api.auditExport('csv'), /export handler crashed/);
});
