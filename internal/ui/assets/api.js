import vi from './i18n/vi.js';
import en from './i18n/en.js';

const DICTS = { vi, en };

const VALID_TABS = new Set([
  'status',
  'clean',
  'uninstall',
  'analyze',
  'optimize',
  'purge',
  'installer',
  'whitelist_history',
  'settings',
]);

// Parse ?token= and ?tab= once at boot, then immediately strip token from URL bar/history.
function bootstrapLocationParams() {
  const url = new URL(window.location.href);
  const tok = url.searchParams.get('token') || '';
  const rawTab = (url.searchParams.get('tab') || '').trim().toLowerCase();
  if (url.searchParams.has('token')) {
    url.searchParams.delete('token');
    const search = url.searchParams.toString();
    const cleaned = url.pathname + (search ? `?${search}` : '') + url.hash;
    window.history.replaceState({}, document.title, cleaned);
  }
  return { tok, rawTab };
}

const bootParams = bootstrapLocationParams();
let authToken = bootParams.tok;

export function normalizeTabSlug(rawTab) {
  const slug = String(rawTab || '').trim().toLowerCase();
  if (slug === 'whitelist' || slug === 'history') {
    return { tab: 'whitelist_history', subTab: slug };
  }
  if (VALID_TABS.has(slug)) {
    return { tab: slug, subTab: null };
  }
  return { tab: 'status', subTab: null };
}

const initialRoute = normalizeTabSlug(bootParams.rawTab);

export const store = {
  ready: false,
  currentTab: initialRoute.tab,
  activeMutatingJob: null,
  relaunchingAdmin: false,
  appInfo: {
    version: 'dev',
    is_admin: false,
    is_installed_mode: false,
    github_repo: '',
    dev_build: true,
    integrity: { ok: true, dev_bypass: true, checked_count: 0 },
    active_mutating_job: null,
  },
  settings: {
    language: 'vi',
    theme: 'dark',
    minimize_to_tray: true,
    start_with_windows: false,
    auto_elevate_on_manual_launch: false,
    auto_check_updates: true,
    schedule_enabled: false,
    schedule_frequency: 'weekly',
    schedule_weekday: 0,
    schedule_time: '10:00',
    last_scheduled_run: '',
    local_telemetry_enabled: true,
    webhook_enabled: false,
    webhook_url: '',
  },
  status: {
    connected: false,
    error: null,
    snapshot: null,
    cpuHistory: [],
    memHistory: [],
    diskIOHistory: [],
    rxHistory: [],
    txHistory: [],
    procSort: { key: 'cpu', dir: 'desc' },
  },
  clean: {
    categories: {
      user: true,
      browsers: true,
      apps_cache: true,
      dev: true,
      apps: true,
    },
    gameMedia: false,
    gpuShaders: false,
    system: false,
    job: null,
    logs: [],
    previewResult: null,
    previewSignature: '',
    lastRunResult: null,
    expandedCategories: {},
  },
  uninstall: {
    apps: [],
    loaded: false,
    loading: false,
    error: null,
    search: '',
    filterSource: 'all',
    sortBy: 'size_desc',
    selectedKeys: new Set(),
    job: null,
    logs: [],
    previewResult: null,
    lastResult: null,
  },
  analyze: {
    currentPath: '',
    breadcrumbs: [],
    report: null,
    loading: false,
    error: null,
    activeSubTab: 'entries',
    selectedPaths: new Set(),
    recycleJob: null,
    recycleLogs: [],
    lastRecycleResult: null,
  },
  optimize: {
    tasks: {
      health: true,
      disk_health: true,
      disk_optimize: false,
      dns: true,
      network: false,
      startup: true,
      windows_update: true,
      dism: false,
      sfc: false,
    },
    job: null,
    logs: [],
    previewResult: null,
    lastRunResult: null,
    lastResultKind: null,
    showStartup: { preview: false, run: false },
  },
  purge: {
    configuredPaths: [],
    loadedPaths: false,
    scanJob: null,
    scanLogs: [],
    scanResult: null,
    removeJob: null,
    removeLogs: [],
    removeResult: null,
    selectedPaths: new Set(),
  },
  installer: {
    scanJob: null,
    scanLogs: [],
    scanResult: null,
    removeJob: null,
    removeLogs: [],
    removeResult: null,
    selectedPaths: new Set(),
  },
  whitelist: {
    entries: [],
    loaded: false,
    loading: false,
  },
  history: {
    data: null,
    loading: false,
    error: null,
    subTab: initialRoute.subTab || 'whitelist',
    filterCommand: 'all',
    filterAction: 'all',
    search: '',
  },
  settingsExtra: {
    schedulerStatus: null,
    updaterResult: null,
    updaterError: null,
    updaterChecking: false,
    updaterApplying: false,
    telemetrySummary: null,
    issueUrl: null,
    securityStatus: null,
  },
};

const listeners = new Set();

export function subscribe(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

export function notify() {
  for (const fn of listeners) {
    try {
      fn(store);
    } catch (err) {
      console.error('store listener error:', err);
    }
  }
}

export function t(key, vars = null) {
  const lang = store.settings.language === 'en' ? 'en' : 'vi';
  const dict = DICTS[lang] || DICTS.vi;
  let text = dict[key];
  if (text === undefined) text = DICTS.en[key];
  if (text === undefined) return key;
  if (vars && typeof vars === 'object') {
    for (const [k, v] of Object.entries(vars)) {
      text = text.replaceAll(`{${k}}`, String(v ?? ''));
    }
  }
  return text;
}

export class ApiError extends Error {
  constructor(status, code, message, data = null) {
    super(message || code || `HTTP ${status}`);
    this.status = status;
    this.code = code || 'api_error';
    this.data = data;
  }
}

export function formatApiError(err) {
  if (err instanceof ApiError) {
    if (err.code === 'mutating_job_active') {
      const mod = err.data?.active_job?.module;
      const modLabel = mod ? t(`job.module.${mod}`) : t('common.running');
      return t('err.mutating_active', { module: modLabel });
    }
    if (err.code === 'admin_required') {
      return t('err.admin_required');
    }
    if (err.code === 'whitelisted_path') {
      return t('err.whitelisted_path', { msg: err.message });
    }
    return err.message;
  }
  return err?.message ? String(err.message) : String(err);
}

export async function fetchJSON(path, opts = {}) {
  const headers = new Headers(opts.headers || {});
  if (authToken) {
    headers.set('X-Mole-Token', authToken);
  }
  const init = {
    method: opts.method || 'GET',
    headers,
    signal: opts.signal,
  };
  if (opts.body !== undefined) {
    headers.set('Content-Type', 'application/json');
    init.body = typeof opts.body === 'string' ? opts.body : JSON.stringify(opts.body);
  }

  const res = await fetch(path, init);
  let data = null;
  const ct = res.headers.get('Content-Type') || '';
  if (ct.includes('application/json')) {
    try {
      data = await res.json();
    } catch {
      data = null;
    }
  } else {
    const raw = await res.text();
    if (raw) {
      try {
        data = JSON.parse(raw);
      } catch {
        data = { message: raw };
      }
    }
  }

  if (!res.ok) {
    if (res.status === 409 && data?.active_job) {
      store.activeMutatingJob = data.active_job;
      attachJobStream(data.active_job);
      notify();
    }
    throw new ApiError(res.status, data?.error || `http_${res.status}`, data?.message || res.statusText, data);
  }
  return data;
}

export function applyThemeAndLang() {
  const theme = store.settings.theme === 'light' ? 'light' : 'dark';
  const lang = store.settings.language === 'en' ? 'en' : 'vi';
  document.documentElement.setAttribute('data-theme', theme);
  document.documentElement.setAttribute('lang', lang);
}

export function syncOptimizeAdminDefaults() {
  const isAdmin = Boolean(store.appInfo.is_admin);
  if (!isAdmin) {
    store.optimize.tasks.disk_optimize = false;
    store.optimize.tasks.network = false;
    store.optimize.tasks.dism = false;
    store.optimize.tasks.sfc = false;
    store.clean.system = false;
  } else {
    // Enable standard admin optimizations when elevated, while keeping DISM & SFC unchecked by default.
    store.optimize.tasks.disk_optimize = true;
    store.optimize.tasks.network = true;
  }
}

export async function loadAppInfo() {
  const info = await fetchJSON('/api/app/info');
  store.appInfo = info;
  store.activeMutatingJob = info.active_mutating_job || null;
  store.settingsExtra.securityStatus = info.integrity || null;
  syncOptimizeAdminDefaults();
  if (store.activeMutatingJob) {
    attachJobStream(store.activeMutatingJob);
  }
  notify();
  return info;
}

export async function loadSettings() {
  const settings = await fetchJSON('/api/settings');
  store.settings = { ...store.settings, ...settings };
  applyThemeAndLang();
  notify();
  return store.settings;
}

export async function saveSettings(partial) {
  const next = await fetchJSON('/api/settings', {
    method: 'PUT',
    body: { ...store.settings, ...partial },
  });
  store.settings = { ...store.settings, ...next };
  applyThemeAndLang();
  notify();
  return store.settings;
}

export function isAdminRelaunchDisabled() {
  return Boolean(store.activeMutatingJob) || Boolean(store.relaunchingAdmin);
}

export async function relaunchAsAdmin(tab = store.currentTab) {
  if (isAdminRelaunchDisabled()) {
    return null;
  }
  store.relaunchingAdmin = true;
  notify();
  try {
    const res = await fetchJSON('/api/app/relaunch-admin', {
      method: 'POST',
      body: { tab },
    });
    if (res?.already_admin) {
      store.relaunchingAdmin = false;
      notify();
    }
    return res;
  } catch (err) {
    store.relaunchingAdmin = false;
    notify();
    throw err;
  }
}

export async function loadWhitelist() {
  store.whitelist.loading = true;
  notify();
  try {
    const data = await fetchJSON('/api/whitelist');
    store.whitelist.entries = Array.isArray(data?.entries) ? data.entries : [];
    store.whitelist.loaded = true;
    return store.whitelist.entries;
  } finally {
    store.whitelist.loading = false;
    notify();
  }
}

export async function addWhitelistEntry(entry) {
  const data = await fetchJSON('/api/whitelist', {
    method: 'POST',
    body: { entry },
  });
  store.whitelist.entries = Array.isArray(data?.entries) ? data.entries : [];
  store.whitelist.loaded = true;
  notify();
  return store.whitelist.entries;
}

export async function removeWhitelistEntry(entry) {
  const data = await fetchJSON('/api/whitelist', {
    method: 'DELETE',
    body: { entry },
  });
  store.whitelist.entries = Array.isArray(data?.entries) ? data.entries : [];
  store.whitelist.loaded = true;
  notify();
  return data;
}

export async function loadPurgePaths() {
  const data = await fetchJSON('/api/purge-paths');
  store.purge.configuredPaths = Array.isArray(data?.paths) ? data.paths : [];
  store.purge.loadedPaths = true;
  notify();
  return store.purge.configuredPaths;
}

export async function savePurgePaths(paths) {
  const data = await fetchJSON('/api/purge-paths', {
    method: 'PUT',
    body: { paths },
  });
  store.purge.configuredPaths = Array.isArray(data?.paths) ? data.paths : [];
  store.purge.loadedPaths = true;
  notify();
  return store.purge.configuredPaths;
}

export async function pickFolder(title = '') {
  return fetchJSON('/api/pick-folder', {
    method: 'POST',
    body: { title },
  });
}

export async function loadHistory(limit = 200) {
  store.history.loading = true;
  store.history.error = null;
  notify();
  try {
    const data = await fetchJSON(`/api/history?limit=${encodeURIComponent(limit)}`);
    store.history.data = data;
    return data;
  } catch (err) {
    store.history.error = formatApiError(err);
    throw err;
  } finally {
    store.history.loading = false;
    notify();
  }
}

export async function loadSecurityStatus() {
  const status = await fetchJSON('/api/security/status');
  store.settingsExtra.securityStatus = status;
  notify();
  return status;
}

export async function loadSchedulerStatus() {
  const st = await fetchJSON('/api/scheduler/status');
  store.settingsExtra.schedulerStatus = st;
  notify();
  return st;
}

export async function setSchedulerPaused(paused) {
  const st = await fetchJSON('/api/scheduler/pause', {
    method: 'POST',
    body: { paused: Boolean(paused) },
  });
  store.settingsExtra.schedulerStatus = st;
  notify();
  return st;
}

export async function checkUpdates() {
  store.settingsExtra.updaterChecking = true;
  store.settingsExtra.updaterError = null;
  notify();
  try {
    const res = await fetchJSON('/api/updater/check');
    store.settingsExtra.updaterResult = res;
    return res;
  } catch (err) {
    store.settingsExtra.updaterError = formatApiError(err);
    throw err;
  } finally {
    store.settingsExtra.updaterChecking = false;
    notify();
  }
}

export async function applyUpdate() {
  store.settingsExtra.updaterApplying = true;
  notify();
  try {
    return await fetchJSON('/api/updater/apply', {
      method: 'POST',
      body: {},
    });
  } finally {
    store.settingsExtra.updaterApplying = false;
    notify();
  }
}

export async function loadTelemetrySummary() {
  const sum = await fetchJSON('/api/telemetry/summary');
  store.settingsExtra.telemetrySummary = sum;
  notify();
  return sum;
}

export async function clearTelemetryData() {
  await fetchJSON('/api/telemetry', { method: 'DELETE' });
  return loadTelemetrySummary();
}

export async function loadIssueURL() {
  const res = await fetchJSON('/api/telemetry/issue-url');
  store.settingsExtra.issueUrl = res;
  notify();
  return res;
}

// --- Status SSE Stream ---

let statusEventSource = null;

export function startStatusStream(interval = '1s') {
  stopStatusStream();
  const url = `/api/status/stream?interval=${encodeURIComponent(interval)}&token=${encodeURIComponent(authToken)}`;
  const es = new EventSource(url);
  statusEventSource = es;

  es.onopen = () => {
    store.status.connected = true;
    store.status.error = null;
    notify();
  };

  es.onmessage = (ev) => {
    try {
      const snap = JSON.parse(ev.data);
      store.status.connected = true;
      store.status.error = null;
      store.status.snapshot = snap;
      pushStatusSample(snap);
      notify();
    } catch {
      // Ignore malformed frame
    }
  };

  es.addEventListener('stream_error', (ev) => {
    try {
      const data = JSON.parse(ev.data);
      store.status.error = data?.message || t('status.disconnected');
    } catch {
      store.status.error = t('status.disconnected');
    }
    notify();
  });

  es.onerror = () => {
    if (statusEventSource !== es) return;
    store.status.connected = false;
    if (!store.status.error) {
      store.status.error = t('status.disconnected');
    }
    notify();
  };
}

export function stopStatusStream() {
  if (statusEventSource) {
    statusEventSource.close();
    statusEventSource = null;
  }
}

function pushStatusSample(snap) {
  const pushBounded = (arr, val) => {
    arr.push(Number(val || 0));
    if (arr.length > 60) arr.splice(0, arr.length - 60);
  };
  pushBounded(store.status.cpuHistory, snap?.cpu?.usage);
  pushBounded(store.status.memHistory, snap?.memory?.used_percent);
  const ioTotal = Number(snap?.disk_io?.read_rate || 0) + Number(snap?.disk_io?.write_rate || 0);
  pushBounded(store.status.diskIOHistory, ioTotal);

  const rxHist = snap?.network_history?.rx_history;
  const txHist = snap?.network_history?.tx_history;
  if (Array.isArray(rxHist) && rxHist.length > 0) {
    store.status.rxHistory = rxHist.slice(-60);
    store.status.txHistory = Array.isArray(txHist) ? txHist.slice(-60) : [];
  } else {
    const nets = Array.isArray(snap?.network) ? snap.network : [];
    const rx = nets.reduce((acc, n) => acc + Number(n.rx_rate_mbs || 0), 0);
    const tx = nets.reduce((acc, n) => acc + Number(n.tx_rate_mbs || 0), 0);
    pushBounded(store.status.rxHistory, rx);
    pushBounded(store.status.txHistory, tx);
  }
}

// --- Central Job Streams & State Management ---

const activeJobStreams = new Map();

export async function syncActiveJobs() {
  try {
    const data = await fetchJSON('/api/jobs/active');
    const prev = store.activeMutatingJob;
    const next = data?.active_mutating || null;
    if (next) {
      const sameStream =
        prev &&
        prev.id === next.id &&
        prev.state === next.state &&
        Boolean(prev.cancel_requested) === Boolean(next.cancel_requested) &&
        activeJobStreams.has(next.id);
      if (!sameStream) {
        attachJobStream(next);
        notify();
      }
    } else if (prev !== null) {
      store.activeMutatingJob = null;
      notify();
    }
  } catch {
    // Ignore transient polling failures
  }
}

export function attachJobStream(jobSnap, meta = {}) {
  if (!jobSnap || !jobSnap.id) return;
  applyJobSnapshotToStore(jobSnap, meta);

  if (jobSnap.state !== 'running') {
    return;
  }
  if (activeJobStreams.has(jobSnap.id)) {
    return;
  }

  const url = `/api/jobs/${encodeURIComponent(jobSnap.id)}/stream?token=${encodeURIComponent(authToken)}`;
  const es = new EventSource(url);
  let finished = false;
  const streamLogs = [];

  activeJobStreams.set(jobSnap.id, { es, meta });

  es.addEventListener('log', (e) => {
    try {
      const ev = JSON.parse(e.data);
      streamLogs.push(ev);
      applyJobLogsToStore(jobSnap.module, streamLogs, ev);
      notify();
    } catch {
      // ignore invalid log JSON
    }
  });

  es.addEventListener('done', (e) => {
    finished = true;
    es.close();
    activeJobStreams.delete(jobSnap.id);
    try {
      const finalSnap = JSON.parse(e.data);
      applyJobSnapshotToStore(finalSnap, meta);
      notify();
    } catch {
      // fallback fetch
      pollJobOnce(jobSnap.id, meta);
    }
  });

  es.onerror = () => {
    if (finished) return;
    es.close();
    activeJobStreams.delete(jobSnap.id);
    setTimeout(() => pollJobOnce(jobSnap.id, meta), 700);
  };
}

async function pollJobOnce(jobId, meta) {
  try {
    const snap = await fetchJSON(`/api/jobs/${encodeURIComponent(jobId)}`);
    applyJobSnapshotToStore(snap, meta);
    if (snap.state === 'running') {
      attachJobStream(snap, meta);
    }
    notify();
  } catch {
    // ignore
  }
}

function applyJobLogsToStore(moduleName, logs, latestEvent) {
  const copy = logs.slice();
  if (store.activeMutatingJob && store.activeMutatingJob.module === moduleName) {
    store.activeMutatingJob = {
      ...store.activeMutatingJob,
      logs: copy,
      _latestMessage: latestEvent?.message || '',
    };
  }
  switch (moduleName) {
    case 'clean':
      store.clean.logs = copy;
      break;
    case 'uninstall':
      store.uninstall.logs = copy;
      break;
    case 'optimize':
      store.optimize.logs = copy;
      break;
    case 'purge_scan':
      store.purge.scanLogs = copy;
      break;
    case 'purge_remove':
      store.purge.removeLogs = copy;
      break;
    case 'installer_scan':
      store.installer.scanLogs = copy;
      break;
    case 'installer_remove':
      store.installer.removeLogs = copy;
      break;
    case 'analyze_recycle':
      store.analyze.recycleLogs = copy;
      break;
  }
}

function applyJobSnapshotToStore(snap, meta = {}) {
  if (!snap) return;
  if (snap.kind === 'mutating') {
    if (snap.state === 'running') {
      const prevMsg = store.activeMutatingJob?.id === snap.id ? store.activeMutatingJob._latestMessage : '';
      const lastLog = Array.isArray(snap.logs) && snap.logs.length > 0 ? snap.logs[snap.logs.length - 1].message : prevMsg;
      store.activeMutatingJob = { ...snap, _latestMessage: lastLog };
    } else if (store.activeMutatingJob && store.activeMutatingJob.id === snap.id) {
      store.activeMutatingJob = null;
    }
  }

  const isTerminal = snap.state !== 'running';
  const hasLogs = Array.isArray(snap.logs) && snap.logs.length > 0;

  switch (snap.module) {
    case 'clean': {
      store.clean.job = snap;
      if (hasLogs) store.clean.logs = snap.logs;
      if (isTerminal && snap.result) {
        if (snap.result.dry_run || meta.dryRun) {
          store.clean.previewResult = snap.result;
          if (meta.signature) store.clean.previewSignature = meta.signature;
        } else {
          store.clean.lastRunResult = snap.result;
        }
      }
      break;
    }
    case 'uninstall': {
      store.uninstall.job = snap;
      if (hasLogs) store.uninstall.logs = snap.logs;
      if (isTerminal && snap.result) {
        if (meta.dryRun) {
          store.uninstall.previewResult = snap.result;
        } else {
          store.uninstall.lastResult = snap.result;
          if ((snap.result.success_count || 0) > 0 || (snap.result.partial_count || 0) > 0) {
            store.uninstall.selectedKeys.clear();
            listUninstallApps(true).catch(() => {});
          }
        }
      }
      break;
    }
    case 'optimize': {
      store.optimize.job = snap;
      if (hasLogs) store.optimize.logs = snap.logs;
      if (isTerminal && snap.result) {
        if (snap.result.dry_run || meta.dryRun) {
          store.optimize.previewResult = snap.result;
          store.optimize.lastResultKind = 'preview';
        } else {
          store.optimize.lastRunResult = snap.result;
          store.optimize.lastResultKind = 'run';
        }
      }
      break;
    }
    case 'purge_scan': {
      store.purge.scanJob = snap;
      if (hasLogs) store.purge.scanLogs = snap.logs;
      if (isTerminal && snap.result) {
        store.purge.scanResult = snap.result;
        store.purge.selectedPaths = new Set();
      }
      break;
    }
    case 'purge_remove': {
      store.purge.removeJob = snap;
      if (hasLogs) store.purge.removeLogs = snap.logs;
      if (isTerminal && snap.result) {
        store.purge.removeResult = snap.result;
        store.purge.selectedPaths = new Set();
        prunePurgeScanAfterRemove(snap.result);
      }
      break;
    }
    case 'installer_scan': {
      store.installer.scanJob = snap;
      if (hasLogs) store.installer.scanLogs = snap.logs;
      if (isTerminal && snap.result) {
        store.installer.scanResult = snap.result;
        store.installer.selectedPaths = new Set();
      }
      break;
    }
    case 'installer_remove': {
      store.installer.removeJob = snap;
      if (hasLogs) store.installer.removeLogs = snap.logs;
      if (isTerminal && snap.result) {
        store.installer.removeResult = snap.result;
        store.installer.selectedPaths = new Set();
        pruneInstallerScanAfterRemove(snap.result);
      }
      break;
    }
    case 'analyze_recycle': {
      store.analyze.recycleJob = snap;
      if (hasLogs) store.analyze.recycleLogs = snap.logs;
      if (isTerminal && snap.result) {
        store.analyze.lastRecycleResult = snap.result;
        store.analyze.selectedPaths = new Set();
        loadAnalyze(store.analyze.currentPath).catch(() => {});
      }
      break;
    }
  }
}

function prunePurgeScanAfterRemove(removeRes) {
  if (!store.purge.scanResult || !Array.isArray(removeRes?.results)) return;
  const removed = new Set(
    removeRes.results.filter((r) => r.status === 'removed').map((r) => String(r.path).toLowerCase())
  );
  if (removed.size === 0) return;
  const remaining = (store.purge.scanResult.artifacts || []).filter(
    (a) => !removed.has(String(a.path).toLowerCase())
  );
  const totalBytes = remaining.reduce((sum, a) => sum + Number(a.size_bytes || 0), 0);
  store.purge.scanResult = {
    ...store.purge.scanResult,
    artifacts: remaining,
    total_size_bytes: totalBytes,
  };
}

function pruneInstallerScanAfterRemove(removeRes) {
  if (!store.installer.scanResult || !Array.isArray(removeRes?.results)) return;
  const recycled = new Set(
    removeRes.results.filter((r) => r.status === 'recycled').map((r) => String(r.path).toLowerCase())
  );
  if (recycled.size === 0) return;
  const remaining = (store.installer.scanResult.items || []).filter(
    (it) => !recycled.has(String(it.path).toLowerCase())
  );
  const totalBytes = remaining.reduce((sum, it) => sum + Number(it.size_bytes || 0), 0);
  store.installer.scanResult = {
    ...store.installer.scanResult,
    items: remaining,
    count: remaining.length,
    total_bytes: totalBytes,
  };
}

export async function cancelJob(jobId) {
  const snap = await fetchJSON(`/api/jobs/${encodeURIComponent(jobId)}/cancel`, {
    method: 'POST',
  });
  applyJobSnapshotToStore(snap);
  notify();
  return snap;
}

// --- Module Operations ---

export function buildCleanSignature(opts) {
  const cats = [...(opts.categories || [])].sort().join(',');
  return `${cats}|gm:${Boolean(opts.game_media)}|gs:${Boolean(opts.gpu_shaders)}|sys:${Boolean(opts.system)}`;
}

export async function startCleanJob(opts) {
  store.clean.logs = [];
  const snap = await fetchJSON('/api/clean', {
    method: 'POST',
    body: opts,
  });
  attachJobStream(snap, {
    dryRun: Boolean(opts.dry_run),
    signature: buildCleanSignature(opts),
  });
  notify();
  return snap;
}

export async function listUninstallApps(rescan = false) {
  store.uninstall.loading = true;
  store.uninstall.error = null;
  notify();
  try {
    const data = await fetchJSON(`/api/uninstall/apps?rescan=${rescan ? 'true' : 'false'}`);
    store.uninstall.apps = Array.isArray(data?.apps) ? data.apps : [];
    store.uninstall.loaded = true;
    return store.uninstall.apps;
  } catch (err) {
    store.uninstall.error = formatApiError(err);
    throw err;
  } finally {
    store.uninstall.loading = false;
    notify();
  }
}

export async function startUninstallJob(keys, dryRun = false) {
  store.uninstall.logs = [];
  if (!dryRun) store.uninstall.lastResult = null;
  else store.uninstall.previewResult = null;

  const snap = await fetchJSON('/api/uninstall/run', {
    method: 'POST',
    body: { keys, dry_run: Boolean(dryRun) },
  });
  attachJobStream(snap, { dryRun: Boolean(dryRun) });
  notify();
  return snap;
}

export async function loadAnalyze(targetPath = '') {
  store.analyze.loading = true;
  store.analyze.error = null;
  store.analyze.currentPath = targetPath;
  store.analyze.selectedPaths = new Set();
  updateAnalyzeBreadcrumbs(targetPath);
  notify();

  try {
    const query = targetPath ? `?path=${encodeURIComponent(targetPath)}` : '';
    const report = await fetchJSON(`/api/analyze${query}`);
    store.analyze.report = report;
    store.analyze.activeSubTab = 'entries';
    return report;
  } catch (err) {
    store.analyze.error = formatApiError(err);
    throw err;
  } finally {
    store.analyze.loading = false;
    notify();
  }
}

function updateAnalyzeBreadcrumbs(targetPath) {
  if (!targetPath) {
    store.analyze.breadcrumbs = [];
    return;
  }
  const normalized = targetPath.replace(/\//g, '\\');
  const crumbs = [];
  if (normalized.startsWith('\\\\')) {
    crumbs.push({ label: normalized, path: normalized });
    store.analyze.breadcrumbs = crumbs;
    return;
  }
  const parts = normalized.split('\\').filter(Boolean);
  if (parts.length === 0) {
    store.analyze.breadcrumbs = [];
    return;
  }
  let acc = parts[0].endsWith(':') ? `${parts[0]}\\` : parts[0];
  crumbs.push({ label: acc, path: acc });
  for (let i = 1; i < parts.length; i++) {
    acc = acc.endsWith('\\') ? `${acc}${parts[i]}` : `${acc}\\${parts[i]}`;
    crumbs.push({ label: parts[i], path: acc });
  }
  store.analyze.breadcrumbs = crumbs;
}

export async function recycleAnalyzeItems(items) {
  store.analyze.recycleLogs = [];
  store.analyze.lastRecycleResult = null;
  const snap = await fetchJSON('/api/analyze/recycle', {
    method: 'POST',
    body: { items },
  });
  attachJobStream(snap);
  notify();
  return snap;
}

export async function revealInExplorer(path) {
  return fetchJSON('/api/analyze/reveal', {
    method: 'POST',
    body: { path },
  });
}

export async function startOptimizeJob(tasks, dryRun = false) {
  store.optimize.logs = [];
  const snap = await fetchJSON('/api/optimize', {
    method: 'POST',
    body: { tasks, dry_run: Boolean(dryRun) },
  });
  attachJobStream(snap, { dryRun: Boolean(dryRun) });
  notify();
  return snap;
}

export async function startPurgeScan() {
  store.purge.scanLogs = [];
  const snap = await fetchJSON('/api/purge/scan', { method: 'POST' });
  attachJobStream(snap);
  notify();
  return snap;
}

export async function startPurgeRemove(paths) {
  store.purge.removeLogs = [];
  store.purge.removeResult = null;
  const snap = await fetchJSON('/api/purge/remove', {
    method: 'POST',
    body: { paths },
  });
  attachJobStream(snap);
  notify();
  return snap;
}

export async function startInstallerScan() {
  store.installer.scanLogs = [];
  const snap = await fetchJSON('/api/installer/scan', { method: 'POST' });
  attachJobStream(snap);
  notify();
  return snap;
}

export async function startInstallerRemove(paths) {
  store.installer.removeLogs = [];
  store.installer.removeResult = null;
  const snap = await fetchJSON('/api/installer/remove', {
    method: 'POST',
    body: { paths },
  });
  attachJobStream(snap);
  notify();
  return snap;
}

export function jobModuleRoute(moduleName) {
  switch (moduleName) {
    case 'clean': return 'clean';
    case 'uninstall': return 'uninstall';
    case 'optimize': return 'optimize';
    case 'purge_scan':
    case 'purge_remove': return 'purge';
    case 'installer_scan':
    case 'installer_remove': return 'installer';
    case 'analyze_recycle': return 'analyze';
    default: return 'status';
  }
}
