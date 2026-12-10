import { clear, el } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  notify,
  loadWhitelist,
  addWhitelistEntry,
  removeWhitelistEntry,
  pickFolder,
  loadHistory,
  formatApiError,
} from '../api.js';

let whitelistInput = '';

function actionBadgeClass(action) {
  switch (String(action || '').toLowerCase()) {
    case 'removed': return 'badge-danger';
    case 'recycled': return 'badge-info';
    case 'uninstalled': return 'badge-warning';
    case 'failed': return 'badge-danger';
    case 'skipped': return '';
    default: return 'badge-accent';
  }
}

export function renderWhitelistHistoryView(container, helpers) {
  const { t, showToast } = helpers;
  const subTab = store.history.subTab === 'history' ? 'history' : 'whitelist';

  container.appendChild(
    el('div', { className: 'toolbar' },
      el('div', { className: 'subtabs' },
        el('button', {
          type: 'button',
          className: `subtab${subTab === 'whitelist' ? ' active' : ''}`,
          text: t('wl_hist.tab_whitelist'),
          on: {
            click: () => {
              store.history.subTab = 'whitelist';
              notify();
            },
          },
        }),
        el('button', {
          type: 'button',
          className: `subtab${subTab === 'history' ? ' active' : ''}`,
          text: t('wl_hist.tab_history'),
          on: {
            click: () => {
              store.history.subTab = 'history';
              if (!store.history.data && !store.history.loading) {
                loadHistory(200).catch((err) => showToast(formatApiError(err), 'danger'));
              }
              notify();
            },
          },
        })
      )
    )
  );

  if (subTab === 'whitelist') {
    renderWhitelistSection(container, t, showToast);
  } else {
    renderHistorySection(container, t, showToast);
  }
}

function renderWhitelistSection(container, t, showToast) {
  const wl = store.whitelist;
  if (!wl.loaded && !wl.loading) {
    queueMicrotask(() => {
      loadWhitelist().catch((err) => showToast(formatApiError(err), 'danger'));
    });
  }

  const submitEntry = async (val) => {
    const trimmed = String(val || '').trim();
    if (!trimmed) return;
    try {
      await addWhitelistEntry(trimmed);
      whitelistInput = '';
      showToast(t('clean.whitelist_added', { path: trimmed }), 'success');
    } catch (err) {
      showToast(formatApiError(err), 'danger');
    }
  };

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'notice notice-info', style: { marginBottom: '12px' } },
        el('div', { className: 'notice-main' },
          icon('shield', 16),
          el('span', { text: t('wl_hist.wl_desc') })
        )
      ),
      el('div', { className: 'toolbar-group', style: { marginBottom: '14px' } },
        el('input', {
          type: 'text',
          className: 'input mono',
          style: { flex: '1', minWidth: '240px' },
          placeholder: t('wl_hist.wl_placeholder'),
          value: whitelistInput,
          dataset: { focusKey: 'wl-input' },
          on: {
            input: (e) => { whitelistInput = e.target.value; },
            keydown: (e) => {
              if (e.key === 'Enter' && whitelistInput.trim()) submitEntry(whitelistInput);
            },
          },
        }),
        el('button', {
          type: 'button',
          className: 'btn btn-primary',
          text: t('common.add'),
          on: { click: () => submitEntry(whitelistInput) },
        }),
        el('button', {
          type: 'button',
          className: 'btn',
          on: {
            click: async () => {
              try {
                const res = await pickFolder(t('wl_hist.tab_whitelist'));
                if (!res?.cancelled && res?.path) await submitEntry(res.path);
              } catch (err) {
                showToast(formatApiError(err), 'danger');
              }
            },
          },
        }, icon('folder', 14), el('span', { text: t('common.pick_folder') }))
      ),
      wl.loading && wl.entries.length === 0
        ? el('div', { className: 'empty-state', text: t('common.loading') })
        : wl.entries.length === 0
          ? el('div', { className: 'empty-state', text: t('wl_hist.wl_empty') })
          : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
              ...wl.entries.map((entry) => {
                const isWildcard = entry.includes('*') || entry.includes('?');
                return el('div', { className: 'path-row' },
                  el('div', { className: 'toolbar-group', style: { minWidth: '0', flex: '1' } },
                    icon('shield', 14),
                    el('span', { className: 'mono truncate', title: entry, text: entry }),
                    isWildcard ? el('span', { className: 'badge badge-accent', text: t('wl_hist.wildcard_badge') }) : null
                  ),
                  el('button', {
                    type: 'button',
                    className: 'btn btn-danger btn-xs',
                    text: t('common.remove'),
                    on: {
                      click: async () => {
                        try {
                          await removeWhitelistEntry(entry);
                          showToast(t('wl_hist.wl_removed'), 'info');
                        } catch (err) {
                          showToast(formatApiError(err), 'danger');
                        }
                      },
                    },
                  })
                );
              })
            )
    )
  );
}

function renderHistorySection(container, t, showToast) {
  const hs = store.history;
  if (!hs.data && !hs.loading && !hs.error) {
    queueMicrotask(() => {
      loadHistory(200).catch((err) => showToast(formatApiError(err), 'danger'));
    });
  }

  const data = hs.data || {};
  const sessions = Array.isArray(data.sessions) ? data.sessions : [];
  const operations = Array.isArray(data.operations) ? data.operations : [];

  const commands = Array.from(new Set(operations.map((op) => op.command).filter(Boolean)));
  const actions = Array.from(new Set(operations.map((op) => op.action).filter(Boolean)));

  const filterOpsList = () => {
    const query = hs.search.trim().toLowerCase();
    return operations.filter((op) => {
      if (hs.filterCommand !== 'all' && op.command !== hs.filterCommand) return false;
      if (hs.filterAction !== 'all' && op.action !== hs.filterAction) return false;
      if (!query) return true;
      return `${op.path || ''} ${op.detail || ''} ${op.command || ''}`.toLowerCase().includes(query);
    });
  };

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'toolbar' },
        data.logs?.operations
          ? el('span', { className: 'mono text-secondary', style: { fontSize: '12px' }, text: t('wl_hist.hist_log_path', { path: data.logs.operations }) })
          : el('span', { className: 'text-secondary', text: t('wl_hist.tab_history') }),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          disabled: hs.loading,
          on: { click: () => loadHistory(200).catch((err) => showToast(formatApiError(err), 'danger')) },
        }, icon('refresh', 13), el('span', { text: t('common.refresh') }))
      )
    )
  );

  if (hs.loading && !hs.data) {
    container.appendChild(
      el('div', { className: 'card empty-state' },
        el('span', { className: 'spinner' }),
        el('div', { text: t('common.loading') })
      )
    );
    return;
  }

  if (hs.error) {
    container.appendChild(
      el('div', { className: 'notice notice-danger' }, el('span', { text: hs.error }))
    );
  }

  // Sessions summary
  if (sessions.length > 0) {
    container.appendChild(
      el('div', { className: 'card' },
        el('div', { className: 'card-header' },
          el('h3', { className: 'card-title', text: t('wl_hist.hist_sessions', { count: sessions.length }) })
        ),
        el('div', { className: 'grid-3' },
          ...sessions.slice(0, 9).map((s) => {
            const act = s.actions || {};
            return el('div', { className: 'checkbox-row', style: { flexDirection: 'column', alignItems: 'stretch', gap: '6px' } },
              el('div', { className: 'toolbar' },
                el('span', { className: 'badge badge-accent', text: s.command || 'mole' }),
                el('span', { className: 'text-muted', style: { fontSize: '11.5px' }, text: s.started_at || '' })
              ),
              el('div', { className: 'toolbar-group', style: { gap: '5px' } },
                act.removed > 0 ? el('span', { className: 'badge badge-danger', text: `removed: ${act.removed}` }) : null,
                act.recycled > 0 ? el('span', { className: 'badge badge-info', text: `recycled: ${act.recycled}` }) : null,
                act.uninstalled > 0 ? el('span', { className: 'badge badge-warning', text: `uninstalled: ${act.uninstalled}` }) : null,
                act.skipped > 0 ? el('span', { className: 'badge', text: `skipped: ${act.skipped}` }) : null,
                act.failed > 0 ? el('span', { className: 'badge badge-danger', text: `failed: ${act.failed}` }) : null,
                (s.operation_count || 0) === 0 ? el('span', { className: 'badge', text: '0' }) : null
              )
            );
          })
        )
      )
    );
  }

  // Filterable Operations Table (incremental updates preserve IME composition on hist-search)
  const opsTitleEl = el('h3', { className: 'card-title' });
  const opsTableHost = el('div');

  const updateFilteredOpsView = () => {
    const filteredOps = filterOpsList();
    opsTitleEl.textContent = t('wl_hist.hist_ops', { count: filteredOps.length });
    clear(opsTableHost);
    if (filteredOps.length === 0) {
      opsTableHost.appendChild(el('div', { className: 'empty-state', text: t('wl_hist.hist_empty') }));
      return;
    }
    opsTableHost.appendChild(
      el('div', { className: 'table-wrap' },
        el('table', { className: 'data-table' },
          el('thead', null,
            el('tr', null,
              el('th', { text: t('wl_hist.col_time') }),
              el('th', { text: t('wl_hist.col_cmd') }),
              el('th', { text: t('wl_hist.col_action') }),
              el('th', { text: t('wl_hist.col_path') }),
              el('th', { text: t('wl_hist.col_detail') })
            )
          ),
          el('tbody', null,
            ...filteredOps.map((op) =>
              el('tr', null,
                el('td', { className: 'mono', style: { whiteSpace: 'nowrap' }, text: op.timestamp || '—' }),
                el('td', null, el('span', { className: 'badge', text: op.command || '—' })),
                el('td', null, el('span', { className: `badge ${actionBadgeClass(op.action)}`, text: op.action || '—' })),
                el('td', null, el('div', { className: 'mono truncate', title: op.path || '', text: op.path || '—' })),
                el('td', { className: 'text-secondary', text: op.detail || '—' })
              )
            )
          )
        )
      )
    );
  };

  updateFilteredOpsView();

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        opsTitleEl,
        el('div', { className: 'toolbar-group' },
          el('select', {
            className: 'select',
            value: hs.filterCommand,
            ariaLabel: t('wl_hist.hist_filter_cmd'),
            on: {
              change: (e) => {
                hs.filterCommand = e.target.value;
                updateFilteredOpsView();
              },
            },
          },
            el('option', { value: 'all', text: `${t('wl_hist.hist_filter_cmd')}: ${t('common.all')}`, selected: hs.filterCommand === 'all' }),
            ...commands.map((c) => el('option', { value: c, text: c, selected: hs.filterCommand === c }))
          ),
          el('select', {
            className: 'select',
            value: hs.filterAction,
            ariaLabel: t('wl_hist.hist_filter_action'),
            on: {
              change: (e) => {
                hs.filterAction = e.target.value;
                updateFilteredOpsView();
              },
            },
          },
            el('option', { value: 'all', text: `${t('wl_hist.hist_filter_action')}: ${t('common.all')}`, selected: hs.filterAction === 'all' }),
            ...actions.map((a) => el('option', { value: a, text: a, selected: hs.filterAction === a }))
          ),
          el('input', {
            type: 'search',
            className: 'input',
            placeholder: t('wl_hist.hist_search'),
            value: hs.search,
            dataset: { focusKey: 'hist-search' },
            on: {
              input: (e) => {
                hs.search = e.target.value;
                updateFilteredOpsView();
              },
            },
          })
        )
      ),
      opsTableHost
    )
  );
}
