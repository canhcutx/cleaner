import { clear, el, buildJobProgressCard } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  listUninstallApps,
  startUninstallJob,
  cancelJob,
  formatApiError,
  isAdminRelaunchDisabled,
} from '../api.js';

function getFilteredAndSortedApps(st) {
  const query = st.search.trim().toLowerCase();
  const filtered = st.apps.filter((app) => {
    if (st.filterSource !== 'all' && app.source !== st.filterSource) return false;
    if (!query) return true;
    const hay = `${app.name || ''} ${app.publisher || ''} ${app.path || ''} ${app.id || ''}`.toLowerCase();
    return hay.includes(query);
  });

  filtered.sort((a, b) => {
    if (st.sortBy === 'name_asc') return String(a.name || '').localeCompare(String(b.name || ''));
    if (st.sortBy === 'name_desc') return String(b.name || '').localeCompare(String(a.name || ''));
    const sa = a.size_bytes === null || a.size_bytes === undefined ? -1 : Number(a.size_bytes);
    const sb = b.size_bytes === null || b.size_bytes === undefined ? -1 : Number(b.size_bytes);
    if (st.sortBy === 'size_asc') {
      if (sa < 0 && sb >= 0) return 1;
      if (sb < 0 && sa >= 0) return -1;
      return sa - sb;
    }
    return sb - sa;
  });
  return filtered;
}

export function renderUninstallView(container, helpers) {
  const { t, showToast, openConfirmModal, triggerAdminRelaunch } = helpers;
  const st = store.uninstall;
  const isAdmin = Boolean(store.appInfo.is_admin);
  const job = st.job;
  const isRunning = job?.state === 'running';
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');

  if (!st.loaded && !st.loading && !st.error) {
    queueMicrotask(() => {
      listUninstallApps(false).catch((err) => showToast(formatApiError(err), 'danger'));
    });
  }

  if (!isAdmin) {
    container.appendChild(
      el('div', { className: 'notice notice-info' },
        el('div', { className: 'notice-main' },
          icon('alert', 16),
          el('span', { text: t('uninstall.non_admin_notice') })
        ),
        el('button', {
          type: 'button',
          className: 'btn btn-warning-soft btn-sm',
          disabled: isAdminRelaunchDisabled(),
          on: { click: () => triggerAdminRelaunch('uninstall') },
        }, icon('lock', 13), el('span', { text: t('app.relaunch_admin') }))
      )
    );
  }

  const getSelectedApps = () => st.apps.filter((a) => st.selectedKeys.has(a.key));

  const runPreview = async () => {
    const keys = getSelectedApps().map((a) => a.key);
    if (keys.length === 0) return;
    try {
      await startUninstallJob(keys, true);
    } catch (err) {
      showToast(formatApiError(err), 'danger');
    }
  };

  const confirmUninstall = () => {
    const selectedApps = getSelectedApps();
    if (selectedApps.length === 0) return;
    const keys = selectedApps.map((a) => a.key);
    openConfirmModal({
      title: t('uninstall.confirm_title', { count: selectedApps.length }),
      warning: t('uninstall.confirm_warning'),
      tone: 'danger',
      items: selectedApps.map((app) => ({
        label: `${app.name} (${app.size || t('common.unknown')})`,
        meta: app.uninstall_method || app.source || '',
        detail: `${app.path || ''} — ${app.uninstall_method || ''}`,
      })),
      confirmText: t('uninstall.btn_run', { count: selectedApps.length }),
      onConfirm: async () => {
        try {
          await startUninstallJob(keys, false);
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      },
    });
  };

  const previewBtn = el('button', {
    type: 'button',
    className: 'btn',
    on: { click: runPreview },
  }, el('span', { text: t('uninstall.btn_preview') }));

  const runBtnLabel = el('span');
  const runBtn = el('button', {
    type: 'button',
    className: 'btn btn-danger',
    on: { click: confirmUninstall },
  }, runBtnLabel);

  const syncToolbarButtons = () => {
    const count = getSelectedApps().length;
    previewBtn.disabled = count === 0 || isRunning;
    runBtn.disabled = count === 0 || isRunning || mutatingBusy;
    runBtnLabel.textContent = t('uninstall.btn_run', { count });
  };

  const appsCardHost = el('div');

  const renderAppsListIntoHost = () => {
    clear(appsCardHost);
    if (st.loading && st.apps.length === 0) {
      appsCardHost.appendChild(
        el('div', { className: 'card empty-state' },
          el('span', { className: 'spinner' }),
          el('div', { text: t('common.loading') })
        )
      );
      return;
    }

    if (st.error) {
      appsCardHost.appendChild(
        el('div', { className: 'notice notice-danger' }, el('span', { text: st.error }))
      );
    }

    const filtered = getFilteredAndSortedApps(st);
    appsCardHost.appendChild(
      el('div', { className: 'card' },
        el('div', { className: 'card-header' },
          el('span', { className: 'text-secondary', text: `${filtered.length} / ${st.apps.length}` }),
          st.selectedKeys.size > 0
            ? el('button', {
                type: 'button',
                className: 'btn btn-sm',
                text: t('common.deselect_all'),
                on: {
                  click: () => {
                    st.selectedKeys.clear();
                    syncToolbarButtons();
                    renderAppsListIntoHost();
                  },
                },
              })
            : null
        ),
        filtered.length === 0
          ? el('div', { className: 'empty-state', text: t('common.empty') })
          : el('div', { className: 'table-wrap' },
              el('table', { className: 'data-table' },
                el('thead', null,
                  el('tr', null,
                    el('th', { style: { width: '36px' } }),
                    el('th', { text: t('uninstall.col_app') }),
                    el('th', { text: t('uninstall.col_source') }),
                    el('th', { className: 'text-right', text: t('uninstall.col_size') }),
                    el('th', { text: t('uninstall.col_method') })
                  )
                ),
                el('tbody', null,
                  ...filtered.map((app) => {
                    const checked = st.selectedKeys.has(app.key);
                    return el('tr', null,
                      el('td', null,
                        el('input', {
                          type: 'checkbox',
                          checked,
                          disabled: isRunning,
                          ariaLabel: app.name,
                          on: {
                            change: (e) => {
                              if (e.target.checked) st.selectedKeys.add(app.key);
                              else st.selectedKeys.delete(app.key);
                              syncToolbarButtons();
                              renderAppsListIntoHost();
                            },
                          },
                        })
                      ),
                      el('td', null,
                        el('div', { style: { fontWeight: '600' }, text: app.name }),
                        el('div', {
                          className: 'text-muted',
                          style: { fontSize: '11.5px' },
                          text: [app.publisher, app.version ? `v${app.version}` : ''].filter(Boolean).join(' · '),
                        }),
                        app.path ? el('div', { className: 'mono text-muted truncate', title: app.path, text: app.path }) : null
                      ),
                      el('td', null,
                        el('span', {
                          className: `badge ${app.source === 'WindowsStore' ? 'badge-info' : ''}`,
                          text: app.source === 'WindowsStore' ? 'Store' : 'Desktop',
                        })
                      ),
                      el('td', { className: 'mono text-right', text: app.size || t('common.unknown') }),
                      el('td', null,
                        el('div', { className: 'mono text-secondary truncate', style: { maxWidth: '280px' }, title: app.uninstall_method || '', text: app.uninstall_method || '—' })
                      )
                    );
                  })
                )
              )
            )
      )
    );
  };

  // Toolbar Card (kept mounted across search typing so Vietnamese IME composition is never interrupted)
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'toolbar' },
        el('div', { className: 'toolbar-group', style: { flex: '1', minWidth: '240px' } },
          el('input', {
            type: 'search',
            className: 'input',
            style: { flex: '1', minWidth: '210px' },
            placeholder: t('uninstall.search_placeholder'),
            value: st.search,
            dataset: { focusKey: 'uninstall-search' },
            on: {
              input: (e) => {
                st.search = e.target.value;
                renderAppsListIntoHost();
              },
            },
          }),
          el('select', {
            className: 'select',
            value: st.filterSource,
            on: {
              change: (e) => {
                st.filterSource = e.target.value;
                renderAppsListIntoHost();
              },
            },
          },
            el('option', { value: 'all', text: t('uninstall.filter_all'), selected: st.filterSource === 'all' }),
            el('option', { value: 'Registry', text: t('uninstall.filter_registry'), selected: st.filterSource === 'Registry' }),
            el('option', { value: 'WindowsStore', text: t('uninstall.filter_store'), selected: st.filterSource === 'WindowsStore' })
          ),
          el('select', {
            className: 'select',
            value: st.sortBy,
            on: {
              change: (e) => {
                st.sortBy = e.target.value;
                renderAppsListIntoHost();
              },
            },
          },
            el('option', { value: 'size_desc', text: t('uninstall.sort_size_desc'), selected: st.sortBy === 'size_desc' }),
            el('option', { value: 'size_asc', text: t('uninstall.sort_size_asc'), selected: st.sortBy === 'size_asc' }),
            el('option', { value: 'name_asc', text: t('uninstall.sort_name_asc'), selected: st.sortBy === 'name_asc' }),
            el('option', { value: 'name_desc', text: t('uninstall.sort_name_desc'), selected: st.sortBy === 'name_desc' })
          )
        ),
        el('div', { className: 'toolbar-group' },
          el('button', {
            type: 'button',
            className: 'btn',
            disabled: st.loading || isRunning,
            on: {
              click: () => listUninstallApps(true).catch((err) => showToast(formatApiError(err), 'danger')),
            },
          }, icon('refresh', 14), el('span', { text: t('common.rescan') })),
          previewBtn,
          runBtn
        )
      )
    )
  );

  syncToolbarButtons();

  // Live SSE progress
  const logCard = buildJobProgressCard(job, st.logs, t, (id) => {
    cancelJob(id).catch((err) => showToast(formatApiError(err), 'danger'));
  });
  if (logCard) container.appendChild(logCard);

  // Result / Preview Summary
  if (st.lastResult) {
    container.appendChild(renderUninstallResultCard(st.lastResult, false, t, triggerAdminRelaunch));
  }
  if (st.previewResult) {
    container.appendChild(renderUninstallResultCard(st.previewResult, true, t, triggerAdminRelaunch));
  }

  renderAppsListIntoHost();
  container.appendChild(appsCardHost);
}

function renderUninstallResultCard(res, isDryRun, t, triggerAdminRelaunch) {
  const apps = Array.isArray(res.apps) ? res.apps : [];
  const hasAdminLeftover = apps.some((a) => a.leftover_admin_required);
  const isAdmin = Boolean(store.appInfo.is_admin);

  return el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', null,
        el('div', { className: 'toolbar-group' },
          el('h3', { className: 'card-title', text: t('uninstall.result_title') }),
          isDryRun ? el('span', { className: 'badge badge-info', text: t('common.dry_run_badge') }) : null,
          res.cancelled ? el('span', { className: 'badge badge-warning', text: t('common.cancelled_remaining') }) : null
        ),
        !isDryRun
          ? el('div', {
              className: 'card-subtitle',
              text: t('uninstall.result_summary', {
                ok: res.success_count ?? 0,
                partial: res.partial_count ?? 0,
                rem: res.remaining_count ?? 0,
                fail: res.fail_count ?? 0,
              }),
            })
          : null
      )
    ),
    hasAdminLeftover && !isAdmin
      ? el('div', { className: 'notice notice-warning', style: { marginBottom: '10px' } },
          el('div', { className: 'notice-main' },
            icon('alert', 16),
            el('span', { text: t('uninstall.partial_admin_banner') })
          ),
          el('button', {
            type: 'button',
            className: 'btn btn-warning-soft btn-sm',
            disabled: isAdminRelaunchDisabled(),
            on: { click: () => triggerAdminRelaunch('uninstall') },
          }, icon('lock', 13), el('span', { text: t('app.relaunch_admin') }))
        )
      : null,
    el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
      ...apps.map((a) => {
        const badgeClass =
          a.status === 'uninstalled' ? 'badge-success' :
          a.status === 'partial_leftover' ? 'badge-warning' :
          a.status === 'failed' || a.status === 'still_installed' ? 'badge-danger' :
          a.status === 'dry_run' ? 'badge-info' : '';
        return el('div', { className: 'path-row', style: { flexDirection: 'column', alignItems: 'stretch', gap: '4px' } },
          el('div', { className: 'toolbar' },
            el('strong', { text: a.name || a.key }),
            el('div', { className: 'toolbar-group' },
              a.leftover_admin_required ? el('span', { className: 'badge badge-warning', text: t('common.admin_badge') }) : null,
              el('span', { className: `badge ${badgeClass}`, text: t(`uninstall.status.${a.status}`) })
            )
          ),
          a.leftover_path ? el('div', { className: 'mono text-muted', text: a.leftover_path }) : null,
          a.detail ? el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: a.detail }) : null
        );
      })
    )
  );
}
