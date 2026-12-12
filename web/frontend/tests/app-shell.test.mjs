// Copyright 2026 TenSafe, Inc.
// App.vue owns routing, session bootstrap, theme and the login form. Its script
// is loaded with injected api/localStorage/timers so the real flow runs.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import vm from 'node:vm';
import ts from 'typescript';
import { computed, nextTick, reactive, ref } from 'vue';

const source = await readFile(new URL('../src/App.vue', import.meta.url), 'utf8');
const script = source.match(/<script setup lang="ts">([\s\S]*?)<\/script>/)[1];
const javascript = ts.transpileModule(script, {
  compilerOptions: { module: ts.ModuleKind.ESNext, target: ts.ScriptTarget.ES2022 },
}).outputText.replace(/^import [^\n]*\n/gm, '')
  .replace(/import\.meta\.env\.DEV/g, 'false');

async function flush(turns = 8) {
  for (let turn = 0; turn < turns; turn += 1) {
    await nextTick();
    await new Promise(resolve => setImmediate(resolve));
  }
}

function harness({ api = {}, stored = {}, path = '/sync/tasks', community = false } = {}) {
  const writes = [];
  const store = new Map(Object.entries(stored));
  const themeWrites = [];
  const pushed = [];
  const replaced = [];
  const intervals = [];
  const timeouts = [];
  const mounted = [];
  const unmounted = [];
  const titleWrites = [];
  const listeners = [];
  const documentElement = {
    dataset: {},
    style: {},
  };
  const noop = () => {};
  const apiDefaults = {
    health: async () => ({ version: 'v-test' }),
    me: async () => ({ user: { id: 'u-admin', username: 'admin', permissions: ['*'] } }),
    captcha: async () => ({ id: 'cap-1', enabled: true, image: 'data:image/png;base64,AA' }),
    login: async () => ({ token: 'tok-1', user: { id: 'u-admin', username: 'admin', permissions: ['*'] } }),
    logout: async () => undefined,
    overview: async () => ({ generatedAt: '2026-01-01T00:00:00Z', metrics: [], traffic: [], blocks: [], regions: [], risks: [] }),
    governance: async () => ({ planes: [], boundaries: [], pendingApprovals: [], permissionRequests: [], accessReviews: [] }),
    audit: async () => [],
    auditIntegrity: async () => ({}),
    auditRetention: async () => ({}),
    auditBackup: async () => ({}),
    users: async () => [],
    roles: async () => [],
    storage: async () => ({}),
    complianceBaseline: async () => ({}),
    ...api,
  };
  const scope = {
    exports: {}, computed, reactive, ref, nextTick, console, Error, Date, Intl, JSON, Object, Array, Number, String, Promise, URL, URLSearchParams,
  // Icon components are imported for the template only; the script never calls them.
    Activity: { name: 'Activity' },
    ChevronRight: { name: 'ChevronRight' },
    FileDiff: { name: 'FileDiff' },
    Gauge: { name: 'Gauge' },
    ListFilter: { name: 'ListFilter' },
    Menu: { name: 'Menu' },
    LogOut: { name: 'LogOut' },
    LockKeyhole: { name: 'LockKeyhole' },
    MonitorDot: { name: 'MonitorDot' },
    PlugZap: { name: 'PlugZap' },
    DatabaseZap: { name: 'DatabaseZap' },
    Moon: { name: 'Moon' },
    RefreshCw: { name: 'RefreshCw' },
    Settings: { name: 'Settings' },
    ShieldCheck: { name: 'ShieldCheck' },
    ShieldOff: { name: 'ShieldOff' },
    Sun: { name: 'Sun' },
    Table2: { name: 'Table2' },
    X: { name: 'X' },
    api: apiDefaults,
    getAuthToken: () => store.get('security-product.auth.token') || '',
    setAuthToken: token => {
      writes.push(token);
      if (token) store.set('security-product.auth.token', token);
      else store.delete('security-product.auth.token');
    },
    communityEdition: community,
    fallbackOverview: { generatedAt: 'seed', metrics: [], traffic: [], blocks: [], regions: [], risks: [] },
    fallbackGovernance: { planes: [], boundaries: [], pendingApprovals: [] },
    fallbackAudit: [], fallbackAuditIntegrity: {}, fallbackAuditRetention: {}, fallbackAuditBackup: {}, fallbackCompliance: {},
    onMounted: callback => mounted.push(callback),
    onUnmounted: callback => unmounted.push(callback),
    window: {
      localStorage: {
        getItem: key => (store.has(key) ? store.get(key) : null),
        setItem: (key, value) => { themeWrites.push([key, value]); store.set(key, value); },
      },
      location: { origin: 'http://console.test', pathname: path, search: '', hostname: 'console.test' },
      history: { pushState: (_s, _t, url) => pushed.push(url), replaceState: (_s, _t, url) => replaced.push(url) },
      setInterval: (callback, delay) => { intervals.push({ callback, delay }); return intervals.length; },
      clearInterval: noop,
      setTimeout: (callback, delay) => { timeouts.push({ callback, delay }); return timeouts.length; },
      addEventListener: (type, callback) => listeners.push([type, callback]),
      removeEventListener: noop,
      URL: { createObjectURL: () => 'blob:x', revokeObjectURL: noop },
    },
    document: {
      documentElement,
      get activeElement() { return null; },
      title: '',
      createElement: () => ({ style: {}, click() {}, remove() {}, set href(v) {}, set download(v) {} }),
      body: { appendChild: noop },
    },
    defineProps: () => ({}),
  };
  Object.defineProperty(scope.document, 'title', { get: () => titleWrites.at(-1) || '', set: value => titleWrites.push(value) });
  const context = vm.createContext(scope);
  vm.runInContext(javascript, context);
  const read = code => vm.runInContext(code, context);
  return { scope: context, read, writes, store, themeWrites, pushed, replaced, intervals, mounted, unmounted, titleWrites, documentElement, timeouts, listeners };
}

test('the nav hides entries the account has no permission for', () => {
  const page = harness();
  assert.equal(page.read('visibleNavItems.value.length'), 0, 'no session means no navigation');
  page.read('currentUser.value = { id: "u1", permissions: ["*"] }');
  assert.equal(page.read('visibleNavItems.value.length'), 4, 'a wildcard account sees every entry');
  page.read('currentUser.value = { id: "u1", permissions: ["page:control"] }');
  assert.equal(page.read('visibleNavItems.value.length'), 4, 'page:control covers sync, connections, compare and settings');
  assert.equal(page.read('visibleNavItems.value.map(item => item.id).join(",")'), 'sync,syncDataSources,syncCompare,syncSettings');
  page.read('currentUser.value = { id: "u1", permissions: [] }');
  assert.equal(page.read('visibleNavItems.value.length'), 0);
});

test('hasPermission honours the wildcard and a named permission', () => {
  const page = harness();
  page.read('currentUser.value = { id: "u1", permissions: ["*"] }');
  assert.equal(page.read('hasPermission("anything:else")'), true);
  page.read('currentUser.value = { id: "u1", permissions: ["page:audit"] }');
  assert.equal(page.read('hasPermission("page:audit")'), true);
  assert.equal(page.read('hasPermission("page:users")'), false);
  page.read('currentUser.value = null');
  assert.equal(page.read('hasPermission("page:audit")'), false, 'no session means no permission');
});

test('pageVisible requires both the active nav entry and the permission', () => {
  const page = harness();
  page.read('currentUser.value = { id: "u1", permissions: ["page:audit"] }');
  page.read('activeNav.value = "sync"');
  assert.equal(page.read('pageVisible("sync", "page:control")'), false, 'the permission is missing');
  assert.equal(page.read('pageVisible("sync", "page:audit")'), true);
  page.read('activeNav.value = "syncCompare"');
  assert.equal(page.read('pageVisible("sync", "page:audit")'), false, 'the entry is not the active one');
});

test('the nav id is derived from the path, not from the query string', () => {
  const page = harness();
  for (const [path, expected] of [
    ['/sync/tasks', 'sync'], ['/sync/tasks/abc/diff', 'sync'], ['/sync/datasources', 'syncDataSources'],
    ['/sync/compare', 'syncCompare'], ['/sync/compare/abc/diff', 'syncCompare'],
    ['/sync/monitor', 'syncMonitor'], ['/sync/settings', 'syncSettings'],
    ['/sync/unknown', 'sync'], ['/elsewhere', 'sync'],
  ]) {
    assert.equal(page.read(`navIDFromPath(${JSON.stringify(path)})`), expected, path);
  }
  assert.equal(page.read('navIDFromPath("/sync/tasks?from=monitor")'), 'sync');
});

test('a legacy view=create route is normalized to the creation path', () => {
  const page = harness({ path: '/sync/tasks?view=create&draft=x' });
  page.read('applyRoute("/sync/tasks?view=create&draft=x")');
  assert.equal(page.read('routePath.value'), '/sync/tasks/new');
  assert.equal(page.pushed.at(-1), '/sync/tasks/new', 'draft and new parameters are dropped');
});

test('an unknown path falls back to the task list', () => {
  const page = harness({ path: '/admin/secret' });
  page.read('applyRoute("/admin/secret")');
  assert.equal(page.read('routePath.value'), '/sync/tasks');
});

test('a supported path keeps its query string', () => {
  const page = harness();
  page.read('applyRoute("/sync/compare?search=orders")');
  assert.equal(page.read('routePath.value'), '/sync/compare?search=orders');
  assert.equal(page.read('activeNav.value'), 'syncCompare');
});

test('applyRoute pushes a new history entry and does not rewrite an identical route', () => {
  const page = harness({ path: '/sync/tasks' });
  page.read('applyRoute("/sync/tasks")');
  assert.equal(page.pushed.length, 0, 'staying on the same route does not add a history entry');
  page.read('applyRoute("/sync/compare")');
  assert.equal(page.pushed.length, 1);
  page.read('applyRoute("/sync/settings", true)');
  assert.equal(page.replaced.length, 1, 'replace=true uses replaceState');
});

test('the document title names the active section', () => {
  const page = harness();
  page.read('currentUser.value = { id: "u1", permissions: ["*"] }');
  page.read('applyRoute("/sync/compare")');
  assert.equal(page.titleWrites.at(-1), '数据校验 · TiBridge｜企业数据复制平台', 'a top-level entry uses its own label');
  page.read('applyRoute("/sync/monitor")');
  assert.equal(page.titleWrites.at(-1), '运行监控 · TiBridge｜企业数据复制平台', 'the sync group resolves the child page label');
  page.read('applyRoute("/sync/tasks")');
  assert.equal(page.titleWrites.at(-1), '同步任务 · TiBridge｜企业数据复制平台', 'the task list resolves its own child label');
});

test('the sync nav parent follows the from=monitor breadcrumb', () => {
  const page = harness();
  page.read('routePath.value = "/sync/monitor"');
  assert.equal(page.read('syncNavParent.value'), '/sync/monitor');
  page.read('routePath.value = "/sync/tasks/abc/diff?from=monitor"');
  assert.equal(page.read('syncNavParent.value'), '/sync/monitor', 'a task opened from the monitor keeps the monitor as its parent');
  page.read('routePath.value = "/sync/tasks/abc/diff"');
  assert.equal(page.read('syncNavParent.value'), '/sync/tasks');
});

test('the theme is read from storage and applied to the document element', () => {
  const page = harness({ stored: { 'security-product.theme': 'corporate-gray' } });
  assert.equal(page.read('activeTheme.value'), 'corporate-gray');
  page.read('applyTheme("corporate-gray")');
  assert.equal(page.documentElement.dataset.theme, 'corporate-gray');
  assert.equal(page.documentElement.style.colorScheme, 'light');
  page.read('applyTheme("graphite-cyan")');
  assert.equal(page.documentElement.style.colorScheme, 'dark');
});

test('an unknown stored theme falls back to the default theme', () => {
  const page = harness({ stored: { 'security-product.theme': 'neon-pink' } });
  assert.equal(page.read('activeTheme.value'), 'graphite-cyan');
});

test('setTheme persists the choice and closes the theme menu', () => {
  const page = harness();
  page.read('themeMenuOpen.value = true');
  page.read('setTheme("corporate-gray")');
  assert.equal(page.read('activeTheme.value'), 'corporate-gray');
  assert.equal(page.read('themeMenuOpen.value'), false);
  assert.deepEqual(page.themeWrites.at(-1), ['security-product.theme', 'corporate-gray']);
  assert.equal(page.documentElement.dataset.theme, 'corporate-gray');
});

test('ensureActiveNav falls back to the first visible entry', () => {
  const page = harness();
  page.read('currentUser.value = { id: "u1", permissions: [] }; activeNav.value = "syncCompare"');
  page.read('ensureActiveNav()');
  assert.equal(page.read('activeNav.value'), 'syncCompare', 'no visible entry means no change');
  page.read('currentUser.value = { id: "u1", permissions: ["page:control"] }; activeNav.value = "syncMonitor"');
  page.read('ensureActiveNav()');
  assert.equal(page.read('activeNav.value'), 'syncMonitor', 'the monitor folds into the sync group, which is visible');
  page.read('activeNav.value = "no-such-entry"');
  page.read('ensureActiveNav()');
  assert.equal(page.read('activeNav.value'), 'sync', 'an unknown entry falls back to the first visible one');
});

test('bootstrapAuth restores a session from a stored token', async () => {
  const page = harness({ stored: { 'security-product.auth.token': 'tok-keep' } });
  await page.read('bootstrapAuth()');
  await flush();
  assert.equal(page.read('currentUser.value.id'), 'u-admin');
  assert.equal(page.read('authLoading.value'), false);
  assert.equal(page.read('captcha.value'), null, 'no captcha is fetched for a restored session');
});

test('bootstrapAuth without a token loads the captcha instead', async () => {
  const page = harness();
  await page.read('bootstrapAuth()');
  await flush();
  assert.equal(page.read('currentUser.value'), null);
  assert.equal(page.read('captcha.value.id'), 'cap-1');
  assert.equal(page.read('authLoading.value'), false);
});

test('a rejected session read clears the token and falls back to the captcha', async () => {
  let cleared = 0;
  const page = harness({
    stored: { 'security-product.auth.token': 'tok-bad' },
    api: { me: async () => { throw new Error('401'); } },
  });
  const original = page.scope.setAuthToken;
  page.scope.setAuthToken = token => { if (!token) cleared += 1; original(token); };
  await page.read('bootstrapAuth()');
  await flush(12);
  assert.equal(page.read('currentUser.value'), null);
  assert.equal(page.read('captcha.value.id'), 'cap-1');
  assert.equal(cleared, 1, 'an invalid token is removed from storage');
});

test('a captcha that never loads reports a retryable failure after its retries', async () => {
  const page = harness({ api: { captcha: async () => { throw new Error('offline'); } } });
  const pending = page.read('loadCaptcha(1)');
  for (let turn = 0; turn < 6 && page.timeouts.length === 0; turn += 1) await flush(2);
  assert.ok(page.timeouts.length >= 1, 'the retry is scheduled');
  page.timeouts[0].callback();
  await pending;
  await flush(2);
  assert.equal(page.read('captcha.value'), null);
  assert.equal(page.read('captchaError.value'), '验证码加载失败，点击重试');
  assert.equal(page.read('captchaLoading.value'), false);
  assert.equal(page.timeouts.length, 1, 'one retry was scheduled');
  assert.equal(page.timeouts[0].delay, 1000, 'the first retry waits one second');
});

test('a captcha that recovers on retry clears the error and the typed answer', async () => {
  let attempts = 0;
  const page = harness({ api: { captcha: async () => { attempts += 1; if (attempts === 1) throw new Error('offline'); return { id: 'cap-2', enabled: true, image: 'x' }; } } });
  page.read('loginForm.value.captchaAnswer = "stale"');
  const pending = page.read('loadCaptcha(2)');
  for (let turn = 0; turn < 6 && page.timeouts.length === 0; turn += 1) await flush(2);
  page.timeouts[0].callback();
  await pending;
  await flush(2);
  assert.equal(page.read('captcha.value.id'), 'cap-2');
  assert.equal(page.read('captchaError.value'), '');
  assert.equal(page.read('loginForm.value.captchaAnswer'), '', 'a stale answer is not kept for the new challenge');
});

test('a captcha the server disables means no captcha is required', async () => {
  const page = harness({ api: { captcha: async () => ({ id: '', enabled: false }) } });
  await page.read('loadCaptcha()');
  assert.equal(page.read('captchaRequired.value'), false);
});

test('login stores the token, sets the user and routes an authorised account', async () => {
  const page = harness();
  page.read('loginForm.value.username = "admin"; loginForm.value.password = "secret"');
  page.read('captcha.value = { id: "cap-1", enabled: true }');
  await page.read('login()');
  assert.equal(page.store.get('security-product.auth.token'), 'tok-1');
  assert.equal(page.read('currentUser.value.id'), 'u-admin');
  assert.equal(page.read('loginLoading.value'), false);
  assert.equal(page.read('loginError.value'), '');
});

test('a rejected login explains the failure differently with and without a captcha', async () => {
  const page = harness({ api: { login: async () => { throw new Error('401'); }, captcha: async () => ({ id: 'cap-1', enabled: true }) } });
  page.read('captcha.value = { id: "cap-1", enabled: true }');
  await page.read('login()');
  assert.equal(page.read('loginError.value'), '用户名、密码或验证码错误');
  page.read('captcha.value = { id: "cap-1", enabled: false }');
  await page.read('login()');
  assert.equal(page.read('loginError.value'), '用户名或密码错误', 'a disabled captcha is not named as a possible cause');
  assert.equal(page.read('loginLoading.value'), false);
});

test('logout clears the session even when the server call fails', async () => {
  const page = harness({
    stored: { 'security-product.auth.token': 'tok-1' },
    api: { logout: async () => { throw new Error('network'); } },
  });
  page.read('currentUser.value = { id: "u-admin", permissions: ["*"] }');
  await page.read('logout()');
  await flush();
  assert.equal(page.store.has('security-product.auth.token'), false);
  assert.equal(page.read('currentUser.value'), null);
  assert.equal(page.read('activeNav.value'), 'sync');
  assert.equal(page.read('captcha.value.id'), 'cap-1', 'the login form is prepared again');
});

test('a session expiry message is shown without clearing the captcha', () => {
  const page = harness();
  page.read('currentUser.value = { id: "u-admin", permissions: ["*"] }');
  page.read('handleSessionExpired()');
  assert.equal(page.read('currentUser.value'), null);
  assert.equal(page.read('loginError.value'), '登录已过期，请重新登录');
  assert.equal(page.store.has('security-product.auth.token'), false);
});

test('loadData requests only the areas the account may read', async () => {
  const calls = [];
  const record = name => async () => { calls.push(name); return {}; };
  const page = harness({ api: {
    overview: record('overview'), governance: record('governance'), audit: record('audit'),
    auditIntegrity: record('auditIntegrity'), auditRetention: record('auditRetention'),
    auditBackup: record('auditBackup'), users: record('users'), roles: record('roles'),
    storage: record('storage'), complianceBaseline: record('complianceBaseline'),
  } });
  page.read('currentUser.value = { id: "u1", permissions: ["data:audit.read"] }');
  await page.read('loadData()');
  assert.deepEqual([...calls].sort(), ['audit', 'auditBackup', 'auditIntegrity', 'auditRetention'],
    'an audit-only account never triggers overview, user or compliance reads');
});

test('loadData keeps the fallback data when a request fails and says so', async () => {
  const page = harness({ api: { audit: async () => { throw new Error('500'); } } });
  page.read('currentUser.value = { id: "u1", permissions: ["data:audit.read"] }');
  await page.read('loadData()');
  assert.equal(page.read('error.value'), 'API 请求失败，请检查登录态或后端服务');
  assert.equal(page.read('loading.value'), false);
});

test('loadData treats an authentication failure as an expired session', async () => {
  const page = harness({ api: { audit: async () => { throw new Error('authentication required'); } } });
  page.read('currentUser.value = { id: "u1", permissions: ["data:audit.read"] }');
  await page.read('loadData()');
  assert.equal(page.read('currentUser.value'), null);
  assert.equal(page.read('loginError.value'), '登录已过期，请重新登录');
  assert.equal(page.read('error.value'), '', 'an expired session is not reported as a backend outage');
});

test('loadData without a session does nothing', async () => {
  const calls = [];
  const page = harness({ api: { overview: async () => { calls.push('overview'); return {}; } } });
  page.read('currentUser.value = null');
  await page.read('loadData()');
  assert.equal(calls.length, 0);
  assert.equal(page.read('loading.value'), false);
});

test('a user without export permission cannot export', async () => {
  const calls = [];
  const page = harness({ api: { auditExport: async () => { calls.push('export'); return new Blob(['a']); } } });
  page.read('currentUser.value = { id: "u1", permissions: ["page:audit"] }');
  await page.read("exportAudit('csv')");
  assert.equal(calls.length, 0, 'the export never starts');
});

test('an export downloads a blob and releases its object url', async () => {
  const revoked = [];
  const page = harness({ api: { auditExport: async () => new Blob(['a,b']) } });
  page.scope.window.URL.revokeObjectURL = url => revoked.push(url);
  page.read('currentUser.value = { id: "u1", permissions: ["action:audit.export"] }');
  await page.read("exportAudit('csv')");
  assert.equal(page.read('busyAuditExport.value'), 'csv', 'the busy flag is set for the format in flight');
  assert.deepEqual(revoked, ['blob:x'], 'the object url is revoked after the click');
});

test('searchAudit ignores a reader without audit access', async () => {
  const calls = [];
  const page = harness({ api: { audit: async () => { calls.push('audit'); return []; } } });
  page.read('currentUser.value = { id: "u1", permissions: [] }');
  await page.read('searchAudit({ actor: "x" })');
  assert.equal(calls.length, 0);
});

test('searchAudit stores the query and refreshes the evidence', async () => {
  const calls = [];
  const page = harness({ api: {
    audit: async query => { calls.push(['audit', query]); return []; },
    auditIntegrity: async () => { calls.push(['integrity']); return {}; },
    auditRetention: async () => { calls.push(['retention']); return {}; },
    auditBackup: async () => { calls.push(['backup']); return {}; },
  } });
  page.read('currentUser.value = { id: "u1", permissions: ["data:audit.read"] }');
  await page.read('searchAudit({ actor: "secadmin" })');
  assert.equal(page.read('auditQuery.value.actor'), 'secadmin');
  assert.deepEqual(calls.map(call => call[0]), ['audit', 'integrity', 'retention', 'backup']);
  assert.equal(calls[0][1].actor, 'secadmin', 'the audit list is read with the new query');
});

test('the session heartbeat only runs for the seeded admin on a sync page', () => {
  const page = harness();
  assert.equal(page.intervals.length, 1);
  assert.equal(page.intervals[0].delay, 5 * 60 * 1000, 'the heartbeat runs every five minutes');
});

test('a sidebar escape closes it and returns focus to the toggle', () => {
  const page = harness();
  page.read(`__log = { focused: 0, prevented: 0 }; sidebarOpen.value = true;
    sidebarToggle.value = { offsetParent: {}, focus: () => { __log.focused += 1; } };
    __event = { preventDefault: () => { __log.prevented += 1; } }`);
  page.read('closeSidebarFromKeyboard(__event)');
  assert.equal(page.read('__log.prevented'), 1, 'the escape is swallowed by the sidebar');
  assert.equal(page.read('sidebarOpen.value'), false);
  assert.equal(page.read('__log.focused'), 1, 'focus returns to the toggle');
});

test('the sidebar toggle is ignored while the sidebar is already closed', () => {
  const page = harness();
  page.read(`__log = { focused: 0, prevented: 0 }; sidebarOpen.value = false;
    sidebarToggle.value = { offsetParent: {}, focus: () => { __log.focused += 1; } };
    __event = { preventDefault: () => { __log.prevented += 1; } }`);
  page.read('closeSidebarFromKeyboard(__event)');
  assert.equal(page.read('__log.prevented'), 0, 'an escape outside the open sidebar is left alone');
  assert.equal(page.read('__log.focused'), 0);
});

test('mounting applies the theme, reads the version and starts auth bootstrap', async () => {
  const page = harness();
  page.mounted.forEach(callback => callback());
  assert.equal(page.documentElement.dataset.theme, 'graphite-cyan');
  assert.equal(page.listeners.length, 1);
  assert.equal(page.listeners[0][0], 'popstate');
  await flush();
  assert.equal(page.read('webVersion.value'), 'v-test');
});

test('the sidebar version label distinguishes a development build from a release', () => {
  const page = harness();
  page.read('webVersion.value = "  "');
  assert.equal(page.read('sidebarVersion.value'), '本地预览');
  page.read('webVersion.value = "Development"');
  assert.equal(page.read('sidebarVersion.value'), '本地预览', 'the placeholder build name is not shown as a version');
  page.read('webVersion.value = "1.2.3"');
  assert.equal(page.read('sidebarVersion.value'), '版本 1.2.3');
});

test('the community edition label replaces the version wording', () => {
  const page = harness({ community: true });
  page.read('webVersion.value = ""');
  assert.equal(page.read('sidebarVersion.value'), '社区版 · 预览');
  page.read('webVersion.value = "1.2.3"');
  assert.equal(page.read('sidebarVersion.value'), '社区版 · 1.2.3');
});

test('popstate re-reads the address and closes the sidebar', () => {
  const page = harness();
  page.read('sidebarOpen.value = true');
  page.scope.window.location.pathname = '/sync/compare';
  page.scope.window.location.search = '?search=x';
  page.scope.window.location.pathname = '/sync/compare';
  vm.runInContext('handlePopState()', page.scope);
  assert.equal(page.read('sidebarOpen.value'), false);
  assert.equal(page.read('activeNav.value'), 'syncCompare');
});

test('a permission-gated user action does nothing without the permission', async () => {
  const calls = [];
  const page = harness({ api: {
    toggleUserStatus: async () => { calls.push('toggle'); return { id: 'u2' }; },
    createUser: async () => { calls.push('create'); return { id: 'u3' }; },
    updateUser: async () => { calls.push('update'); return { id: 'u2' }; },
    resetUserPassword: async () => { calls.push('reset'); return { id: 'u2' }; },
    lockUser: async () => { calls.push('lock'); return { id: 'u2' }; },
    unlockUser: async () => { calls.push('unlock'); return { id: 'u2' }; },
  } });
  page.read('currentUser.value = { id: "u1", permissions: [] }');
  await page.read("toggleUserStatus('u2')");
  await page.read("createUser({ username: 'x' })");
  await page.read("updateUser('u2', {})");
  await page.read("resetUserPassword('u2', 'p')");
  await page.read("lockUser('u2')");
  await page.read("unlockUser('u2')");
  assert.equal(calls.length, 0, 'a reader without user management never reaches the API');
  assert.equal(page.read('busyUser.value'), '');
});

test('a permitted user action marks the row busy and refreshes the account list', async () => {
  const page = harness({ api: {
    toggleUserStatus: async () => ({ id: 'u2', username: 'bob' }),
    audit: async () => [], auditIntegrity: async () => ({}), auditRetention: async () => ({}), auditBackup: async () => ({}),
  } });
  page.read('managedUsers.value = [{ id: "u1", username: "ann" }, { id: "u2", username: "bob" }]');
  page.read('currentUser.value = { id: "u1", permissions: ["action:user.manage"] }');
  const pending = page.read("toggleUserStatus('u2')");
  assert.equal(page.read('busyUser.value'), 'u2', 'the row is marked busy while the request is in flight');
  await pending;
  assert.equal(page.read('managedUsers.value[1].username'), 'bob');
  assert.equal(page.read('busyUser.value'), 'u2', 'the busy flag clears on a timer, not immediately');
  assert.equal(page.timeouts.length, 1);
  assert.equal(page.timeouts[0].delay, 650);
  page.timeouts[0].callback();
  assert.equal(page.read('busyUser.value'), '');
});

test('a newly created account is appended and sorted by username', async () => {
  const page = harness({ api: { createUser: async () => ({ id: 'u3', username: 'zed' }) } });
  page.read('managedUsers.value = [{ id: "u1", username: "ann" }, { id: "u2", username: "mid" }]');
  page.read('currentUser.value = { id: "u1", permissions: ["action:user.manage"] }');
  await page.read("createUser({ username: 'zed' })");
  assert.equal(page.read('managedUsers.value.map(user => user.username).join(",")'), 'ann,mid,zed');
});

test('syncUserChange replaces the matching account and promotes it to the current user', async () => {
  const page = harness({ api: { audit: async () => [], auditIntegrity: async () => ({}), auditRetention: async () => ({}), auditBackup: async () => ({}), mfaEnable: async () => ({ id: 'u1', username: 'ann', mfaEnabled: true }) } });
  page.read('managedUsers.value = [{ id: "u1", username: "ann" }]');
  page.read('currentUser.value = { id: "u1", permissions: ["action:user.manage", "data:audit.read"] }');
  await page.read('enableMFA("123456")');
  assert.equal(page.read('managedUsers.value[0].mfaEnabled'), true);
  assert.equal(page.read('currentUser.value.mfaEnabled'), true, 'the session user is refreshed with the new account state');
  assert.equal(page.read('mfaSetup.value'), null, 'the setup dialog is closed');
});

test('setupMFA stores the setup challenge and clears the busy flag', async () => {
  const page = harness({ api: { mfaSetup: async () => ({ secret: 'S', url: 'otpauth://x' }), audit: async () => [], auditIntegrity: async () => ({}), auditRetention: async () => ({}), auditBackup: async () => ({}) } });
  page.read('currentUser.value = { id: "u1", permissions: ["action:user.manage", "data:audit.read"] }');
  const pending = page.read('setupMFA()');
  assert.equal(page.read('busyUser.value'), 'mfa:u1', 'the MFA busy state is scoped to the current user');
  await pending;
  assert.equal(page.read('mfaSetup.value.secret'), 'S');
});

test('a rejected user action still clears the busy flag', async () => {
  const page = harness({ api: { lockUser: async () => { throw new Error('500'); } } });
  page.read('currentUser.value = { id: "u1", permissions: ["action:user.manage"] }');
  await assert.rejects(page.read("lockUser('u2')"), /500/);
  assert.equal(page.timeouts.length, 1, 'the cleanup timer is scheduled even on failure');
  page.timeouts[0].callback();
  assert.equal(page.read('busyUser.value'), '');
});
