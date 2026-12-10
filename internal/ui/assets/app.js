import { clear, el } from './dom.js';
import { icon } from './icons.js';
import {
  store,
  subscribe,
  notify,
  t,
  normalizeTabSlug,
  loadAppInfo,
  loadSettings,
  saveSettings,
  loadWhitelist,
  relaunchAsAdmin,
  isAdminRelaunchDisabled,
  syncActiveJobs,
  startStatusStream,
  stopStatusStream,
  cancelJob,
  checkUpdates,
  jobModuleRoute,
  formatApiError,
} from './api.js';

import { renderStatusView } from './views/status.js';
import { renderCleanView } from './views/clean.js';
import { renderUninstallView } from './views/uninstall.js';
import { renderAnalyzeView } from './views/analyze.js';
import { renderOptimizeView } from './views/optimize.js';
import { renderPurgeView } from './views/purge.js';
import { renderInstallerView } from './views/installer.js';
import { renderWhitelistHistoryView } from './views/whitelist_history.js';
import { renderSettingsView } from './views/settings.js';

const NAV_TABS = [
  'status',
  'clean',
  'uninstall',
  'analyze',
  'optimize',
  'purge',
  'installer',
  'whitelist_history',
  'settings',
];

const VIEW_RENDERERS = {
  status: renderStatusView,
  clean: renderCleanView,
  uninstall: renderUninstallView,
  analyze: renderAnalyzeView,
  optimize: renderOptimizeView,
  purge: renderPurgeView,
  installer: renderInstallerView,
  whitelist_history: renderWhitelistHistoryView,
  settings: renderSettingsView,
};

let pendingAction = null;
let pendingNavCall = null;
let mountedShell = false;
let contentHost = null;
let bannerHost = null;
let topbarTitleEl = null;
let topbarSubtitleEl = null;
let topbarActionsHost = null;
let sidebarNavHost = null;
let sidebarFooterHost = null;
let brandVerEl = null;

export function showToast(message, tone = 'info', durationMs = 4500) {
  const root = document.getElementById('toast-root');
  if (!root) return;
  const toastNode = el('div', { className: `toast ${tone}` },
    el('span', { text: String(message) }),
    el('button', {
      type: 'button',
      className: 'btn btn-ghost btn-xs',
      text: '×',
      ariaLabel: t('common.close'),
      on: { click: () => toastNode.remove() },
    })
  );
  root.appendChild(toastNode);
  if (durationMs > 0) {
    setTimeout(() => {
      if (toastNode.isConnected) toastNode.remove();
    }, durationMs);
  }
}

export function openConfirmModal({
  title,
  body,
  warning = '',
  tone = 'primary',
  items = [],
  confirmText = null,
  cancelText = null,
  onConfirm,
}) {
  const modalRoot = document.getElementById('modal-root');
  if (!modalRoot) return;
  clear(modalRoot);

  const closeModal = () => {
    clear(modalRoot);
    document.removeEventListener('keydown', onKeyDown);
  };
  const onKeyDown = (ev) => {
    if (ev.key === 'Escape') closeModal();
  };
  document.addEventListener('keydown', onKeyDown);

  const confirmBtnClass = tone === 'danger' ? 'btn btn-danger' : 'btn btn-primary';
  const confirmBtn = el('button', {
    type: 'button',
    className: confirmBtnClass,
    text: confirmText || t('common.confirm'),
    on: {
      click: async () => {
        closeModal();
        if (typeof onConfirm === 'function') {
          await onConfirm();
        }
      },
    },
  });

  const cancelBtn = el('button', {
    type: 'button',
    className: 'btn',
    text: cancelText || t('common.cancel'),
    on: { click: closeModal },
  });

  const listNode = items.length > 0
    ? el('div', { className: 'modal-list' },
        ...items.slice(0, 120).map((item) => {
          if (typeof item === 'string') {
            return el('div', { className: 'mono', text: item });
          }
          return el('div', { className: 'path-row' },
            el('span', { className: 'mono truncate', text: item.label || item.path || '', title: item.detail || item.path || '' }),
            item.meta ? el('span', { className: 'text-secondary', text: item.meta }) : null
          );
        }),
        items.length > 120
          ? el('div', { className: 'text-muted', text: `+${items.length - 120} ...` })
          : null
      )
    : null;

  const warningNode = warning
    ? el('div', { className: `notice ${tone === 'danger' ? 'notice-danger' : 'notice-warning'}` },
        el('div', { className: 'notice-main' },
          icon('alert', 16),
          el('span', { text: warning })
        )
      )
    : null;

  const card = el('div', {
    className: 'modal-card',
    role: 'dialog',
    'aria-modal': 'true',
    on: { click: (e) => e.stopPropagation() },
  },
    el('div', { className: 'modal-header' },
      el('h3', { className: 'modal-title', text: title }),
      el('button', { type: 'button', className: 'btn btn-ghost btn-xs', text: '×', ariaLabel: t('common.close'), on: { click: closeModal } })
    ),
    el('div', { className: 'modal-body' },
      body ? el('div', { text: body }) : null,
      warningNode,
      listNode
    ),
    el('div', { className: 'modal-footer' },
      cancelBtn,
      confirmBtn
    )
  );

  const backdrop = el('div', {
    className: 'modal-backdrop',
    on: { click: closeModal },
  }, card);

  modalRoot.appendChild(backdrop);
  cancelBtn.focus();
}

export async function triggerAdminRelaunch(tab = store.currentTab) {
  if (isAdminRelaunchDisabled()) {
    return;
  }
  try {
    showToast(t('app.relaunch_pending'), 'info', 4000);
    const res = await relaunchAsAdmin(tab);
    if (res?.already_admin) {
      await loadAppInfo();
    }
  } catch (err) {
    const msg = formatApiError(err);
    if (/cancel/i.test(msg) || /1223/.test(msg)) {
      showToast(t('app.relaunch_cancelled'), 'warning', 5000);
    } else {
      showToast(t('common.error_prefix', { msg }), 'danger', 6000);
    }
  }
}

export function navigate(tab, autoAction = null) {
  const resolved = normalizeTabSlug(tab);
  if (resolved.subTab) {
    store.history.subTab = resolved.subTab;
  }
  const prevTab = store.currentTab;
  store.currentTab = resolved.tab;
  pendingAction = autoAction || null;

  if (prevTab === 'status' && resolved.tab !== 'status') {
    stopStatusStream();
  }
  if (resolved.tab === 'status' && (prevTab !== 'status' || !store.status.connected)) {
    startStatusStream('1s');
  }

  renderApp();
}

// Global hook callable from Go WebView2 Eval() (e.g. tray "Quét dọn nhanh (Xem trước)").
window.__moleNavigate = (tab, autoAction = null) => {
  if (!store.ready) {
    pendingNavCall = { tab, autoAction };
    return;
  }
  navigate(tab, autoAction);
};

function buildShellIfNeeded() {
  if (mountedShell) return;
  const root = document.getElementById('app');
  if (!root) return;
  clear(root);

  brandVerEl = el('div', { className: 'brand-ver', text: 'v...' });
  sidebarNavHost = el('nav', { className: 'nav-list', ariaLabel: 'Primary Navigation' });
  sidebarFooterHost = el('div', { className: 'sidebar-footer' });

  const sidebar = el('aside', { className: 'sidebar' },
    el('div', { className: 'brand' },
      el('div', { className: 'brand-logo' }, icon('mole', 20)),
      el('div', { className: 'brand-meta' },
        el('div', { className: 'brand-name', text: 'Mole Desktop' }),
        brandVerEl
      )
    ),
    sidebarNavHost,
    sidebarFooterHost
  );

  topbarTitleEl = el('h1', { className: 'topbar-title' });
  topbarSubtitleEl = el('p', { className: 'topbar-subtitle' });
  topbarActionsHost = el('div', { className: 'topbar-actions' });
  bannerHost = el('div');
  contentHost = el('main', { className: 'content-scroll' });

  const mainCol = el('div', { className: 'main-col' },
    el('header', { className: 'topbar' },
      el('div', { className: 'topbar-title-group' }, topbarTitleEl, topbarSubtitleEl),
      topbarActionsHost
    ),
    bannerHost,
    contentHost
  );

  root.appendChild(sidebar);
  root.appendChild(mainCol);
  mountedShell = true;
}

function renderSidebar() {
  if (!sidebarNavHost || !sidebarFooterHost) return;
  const ver = store.appInfo.version || 'dev';
  brandVerEl.textContent = store.appInfo.dev_build ? `v${ver} · DEV` : `v${ver}`;

  clear(sidebarNavHost);
  for (const tab of NAV_TABS) {
    const active = store.currentTab === tab;
    sidebarNavHost.appendChild(
      el('button', {
        type: 'button',
        className: `nav-item${active ? ' active' : ''}`,
        dataset: { tab },
        on: { click: () => navigate(tab) },
      },
        el('span', { className: 'nav-icon' }, icon(tab, 17)),
        el('span', { className: 'nav-label', text: t(`nav.${tab}`) })
      )
    );
  }

  clear(sidebarFooterHost);
  const integrity = store.appInfo.integrity || {};
  let intClass = 'badge-success';
  let intText = t('app.integrity.ok');
  if (integrity.dev_bypass) {
    intClass = 'badge-info';
    intText = t('app.integrity.dev');
  } else if (!integrity.ok) {
    intClass = 'badge-danger';
    intText = t('app.integrity.fail');
  }

  sidebarFooterHost.appendChild(
    el('div', { className: `badge ${intClass}` },
      icon('shield', 13),
      el('span', { className: 'sidebar-footer-text', text: intText })
    )
  );
}

function renderTopbar() {
  if (!topbarTitleEl || !topbarSubtitleEl || !topbarActionsHost) return;
  const tab = store.currentTab;
  topbarTitleEl.textContent = t(`title.${tab}`);
  topbarSubtitleEl.textContent = t(`subtitle.${tab}`);

  clear(topbarActionsHost);

  const isAdmin = Boolean(store.appInfo.is_admin);
  topbarActionsHost.appendChild(
    el('span', { className: `badge ${isAdmin ? 'badge-warning' : ''}` },
      icon('shield', 13),
      el('span', { text: isAdmin ? t('app.mode.admin') : t('app.mode.user') })
    )
  );

  if (!isAdmin) {
    topbarActionsHost.appendChild(
      el('button', {
        type: 'button',
        className: 'btn btn-warning-soft btn-sm',
        disabled: isAdminRelaunchDisabled(),
        on: { click: () => triggerAdminRelaunch(store.currentTab) },
      },
        icon('lock', 13),
        el('span', { text: t('app.relaunch_admin') })
      )
    );
  }

  const nextLang = store.settings.language === 'en' ? 'vi' : 'en';
  topbarActionsHost.appendChild(
    el('button', {
      type: 'button',
      className: 'btn btn-sm',
      on: {
        click: async () => {
          try {
            await saveSettings({ language: nextLang });
          } catch (err) {
            showToast(formatApiError(err), 'danger');
          }
        },
      },
    }, el('span', { text: t('app.lang.label') }))
  );

  const isDark = store.settings.theme !== 'light';
  const nextTheme = isDark ? 'light' : 'dark';
  topbarActionsHost.appendChild(
    el('button', {
      type: 'button',
      className: 'btn btn-sm',
      on: {
        click: async () => {
          try {
            await saveSettings({ theme: nextTheme });
          } catch (err) {
            showToast(formatApiError(err), 'danger');
          }
        },
      },
    },
      icon(isDark ? 'moon' : 'sun', 14),
      el('span', { text: t(isDark ? 'app.theme.dark' : 'app.theme.light') })
    )
  );
}

function renderGlobalJobBanner() {
  if (!bannerHost) return;
  clear(bannerHost);
  const job = store.activeMutatingJob;
  if (!job || job.state !== 'running') return;

  const modLabel = t(`job.module.${job.module}`);
  const statusMsg = job.cancel_requested
    ? t('job.banner.cancelling')
    : (job._latestMessage || t('common.running'));

  const targetTab = jobModuleRoute(job.module);

  bannerHost.appendChild(
    el('div', { className: 'global-job-banner' },
      el('div', { className: 'global-job-info' },
        el('span', { className: 'spinner' }),
        el('strong', { text: t('job.banner.running', { module: modLabel }) }),
        el('span', { className: 'global-job-msg', text: statusMsg })
      ),
      el('div', { className: 'global-job-actions' },
        store.currentTab !== targetTab
          ? el('button', {
              type: 'button',
              className: 'btn btn-sm',
              text: t('common.view_tab'),
              on: { click: () => navigate(targetTab) },
            })
          : null,
        el('button', {
          type: 'button',
          className: 'btn btn-danger btn-sm',
          disabled: Boolean(job.cancel_requested),
          text: job.cancel_requested ? t('job.banner.cancelling') : t('job.banner.cancel_btn'),
          on: {
            click: async () => {
              try {
                await cancelJob(job.id);
              } catch (err) {
                showToast(formatApiError(err), 'danger');
              }
            },
          },
        })
      )
    )
  );
}

let activeViewHelpers = null;

function renderActiveView() {
  if (!contentHost) return;
  const renderer = VIEW_RENDERERS[store.currentTab] || renderStatusView;
  const actionToPass = pendingAction;
  pendingAction = null;

  const prevScroll = contentHost.scrollTop;
  const activeEl = document.activeElement;
  const focusKey = activeEl && contentHost.contains(activeEl) ? activeEl.dataset?.focusKey : null;
  const selStart = activeEl && typeof activeEl.selectionStart === 'number' ? activeEl.selectionStart : null;
  const selEnd = activeEl && typeof activeEl.selectionEnd === 'number' ? activeEl.selectionEnd : null;

  const prevLogBoxes = new Map();
  for (const box of contentHost.querySelectorAll('.log-box')) {
    const key = box.dataset?.logKey || 'log';
    const atBottom = box.scrollHeight - box.clientHeight - box.scrollTop <= 12;
    prevLogBoxes.set(key, {
      logCount: Number(box.dataset?.logCount || 0),
      wasAtBottom: atBottom,
      scrollTop: box.scrollTop,
    });
  }

  clear(contentHost);
  const container = el('div', { className: 'view-container' });
  contentHost.appendChild(container);

  if (!activeViewHelpers) {
    activeViewHelpers = {
      t,
      navigate,
      showToast,
      openConfirmModal,
      triggerAdminRelaunch,
      notify,
    };
  }
  renderer(container, activeViewHelpers, actionToPass);

  contentHost.scrollTop = prevScroll;
  for (const box of contentHost.querySelectorAll('.log-box')) {
    const key = box.dataset?.logKey || 'log';
    const nextCount = Number(box.dataset?.logCount || 0);
    const prev = prevLogBoxes.get(key);
    if (!prev || nextCount > prev.logCount || prev.wasAtBottom) {
      box.scrollTop = box.scrollHeight;
    } else {
      box.scrollTop = prev.scrollTop;
    }
  }
  if (focusKey) {
    const escaped = typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(focusKey) : focusKey.replace(/"/g, '\\"');
    const nextEl = contentHost.querySelector(`[data-focus-key="${escaped}"]`);
    if (nextEl && typeof nextEl.focus === 'function') {
      nextEl.focus({ preventScroll: true });
      if (selStart !== null && typeof nextEl.setSelectionRange === 'function') {
        try {
          nextEl.setSelectionRange(selStart, selEnd ?? selStart);
        } catch {
          // input type may not support selection range (e.g. time)
        }
      }
    }
  }
}

function renderApp() {
  buildShellIfNeeded();
  renderSidebar();
  renderTopbar();
  renderGlobalJobBanner();
  renderActiveView();
}

let renderScheduled = false;
function scheduleRender() {
  if (renderScheduled) return;
  renderScheduled = true;
  queueMicrotask(() => {
    renderScheduled = false;
    if (store.ready) {
      renderApp();
    }
  });
}

subscribe(() => {
  scheduleRender();
});

async function init() {
  buildShellIfNeeded();
  try {
    await Promise.all([
      loadAppInfo(),
      loadSettings(),
      loadWhitelist().catch(() => []),
    ]);
  } catch (err) {
    showToast(formatApiError(err), 'danger', 7000);
  }

  store.ready = true;
  if (pendingNavCall) {
    const nav = pendingNavCall;
    pendingNavCall = null;
    navigate(nav.tab, nav.autoAction);
  } else {
    if (store.currentTab === 'status') {
      startStatusStream('1s');
    }
    renderApp();
  }

  if (store.settings.auto_check_updates) {
    checkUpdates().catch(() => {});
  }

  // Keep global active mutating job banner synced even for background scheduled cleans.
  setInterval(() => {
    syncActiveJobs();
  }, 15000);
}

init();
