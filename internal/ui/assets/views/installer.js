import { el, formatBytes, buildJobProgressCard } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  notify,
  startInstallerScan,
  startInstallerRemove,
  cancelJob,
  formatApiError,
} from '../api.js';

export function renderInstallerView(container, helpers) {
  const { t, showToast, openConfirmModal } = helpers;
  const st = store.installer;
  const isScanning = st.scanJob?.state === 'running';
  const isRemoving = st.removeJob?.state === 'running';
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');

  const scan = st.scanResult;
  const items = Array.isArray(scan?.items) ? scan.items : [];
  const selectedItems = items.filter((it) => st.selectedPaths.has(it.path));
  const selectedBytes = selectedItems.reduce((sum, it) => sum + Number(it.size_bytes || 0), 0);

  const confirmRecycle = () => {
    if (selectedItems.length === 0) return;
    const sizeText = formatBytes(selectedBytes);
    openConfirmModal({
      title: t('installer.confirm_title', { count: selectedItems.length }),
      warning: t('installer.confirm_warning', { size: sizeText }),
      tone: 'primary',
      items: selectedItems.map((it) => ({
        label: it.name || it.path,
        meta: `${it.size_human || formatBytes(it.size_bytes)} · ${t('installer.age_badge', { days: it.age_days ?? 14 })}`,
        detail: it.path,
      })),
      confirmText: t('installer.btn_recycle', { count: selectedItems.length, size: sizeText }),
      onConfirm: async () => {
        try {
          await startInstallerRemove(selectedItems.map((it) => it.path));
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      },
    });
  };

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'toolbar' },
        el('div', { className: 'toolbar-group' },
          el('button', {
            type: 'button',
            className: 'btn btn-primary',
            disabled: isScanning || isRemoving,
            on: {
              click: () => startInstallerScan().catch((err) => showToast(formatApiError(err), 'danger')),
            },
          }, icon('refresh', 14), el('span', { text: t('installer.btn_scan') })),
          scan?.downloads_dir
            ? el('span', { className: 'mono text-secondary', style: { fontSize: '12px' }, text: t('installer.downloads_dir', { path: scan.downloads_dir }) })
            : null
        ),
        el('div', { className: 'toolbar-group' },
          st.selectedPaths.size > 0
            ? el('button', {
                type: 'button',
                className: 'btn btn-sm',
                text: t('common.deselect_all'),
                on: { click: () => { st.selectedPaths.clear(); notify(); } },
              })
            : null,
          el('button', {
            type: 'button',
            className: 'btn btn-primary',
            disabled: selectedItems.length === 0 || isRemoving || mutatingBusy,
            on: { click: confirmRecycle },
          }, el('span', { text: t('installer.btn_recycle', { count: selectedItems.length, size: formatBytes(selectedBytes) }) }))
        )
      )
    )
  );

  const scanLog = buildJobProgressCard(st.scanJob, st.scanLogs, t, (id) => {
    cancelJob(id).catch((err) => showToast(formatApiError(err), 'danger'));
  });
  if (scanLog && st.scanJob && (isScanning || st.scanJob.state === 'failed' || st.scanJob.error)) {
    container.appendChild(scanLog);
  }

  const remLog = buildJobProgressCard(st.removeJob, st.removeLogs, t, (id) => {
    cancelJob(id).catch((err) => showToast(formatApiError(err), 'danger'));
  });
  if (remLog) container.appendChild(remLog);

  if (st.removeResult) {
    const r = st.removeResult;
    container.appendChild(
      el('div', { className: 'notice notice-success' },
        el('div', { className: 'notice-main' },
          icon('installer', 16),
          el('span', {
            text: t('installer.remove_summary', {
              recycled: r.recycled_count ?? 0,
              human: r.total_human || '0 B',
              held: r.held_count ?? 0,
              kept: r.kept_count ?? 0,
            }),
          })
        )
      )
    );
  }

  if (!scan) {
    if (!st.scanJob || (st.scanJob.state !== 'running' && st.scanJob.state !== 'failed' && !st.scanJob.error)) {
      container.appendChild(
        el('div', { className: 'card empty-state' },
          icon('installer', 28),
          el('div', { text: t('installer.initial_hint') })
        )
      );
    }
    return;
  }

  if ((scan.held_count || 0) > 0) {
    container.appendChild(
      el('div', { className: 'notice notice-warning' },
        el('div', { className: 'notice-main' },
          icon('alert', 16),
          el('span', { text: t('installer.held_notice', { count: scan.held_count }) })
        )
      )
    );
  }

  if (items.length === 0) {
    container.appendChild(
      el('div', { className: 'card empty-state' },
        icon('shield', 28),
        el('strong', { text: t('installer.empty_rule_title') }),
        el('div', { style: { maxWidth: '520px' }, text: t('installer.empty_rule_desc') })
      )
    );
    return;
  }

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'table-wrap' },
        el('table', { className: 'data-table' },
          el('thead', null,
            el('tr', null,
              el('th', { style: { width: '36px' } }),
              el('th', { text: t('installer.col_name') }),
              el('th', { text: t('installer.col_age') }),
              el('th', { className: 'text-right', text: t('installer.col_size') }),
              el('th', { text: t('installer.col_path') })
            )
          ),
          el('tbody', null,
            ...items.map((it) =>
              el('tr', null,
                el('td', null,
                  el('input', {
                    type: 'checkbox',
                    checked: st.selectedPaths.has(it.path),
                    disabled: isRemoving,
                    ariaLabel: it.name || it.path,
                    on: {
                      change: (e) => {
                        if (e.target.checked) st.selectedPaths.add(it.path);
                        else st.selectedPaths.delete(it.path);
                        notify();
                      },
                    },
                  })
                ),
                el('td', { style: { fontWeight: '600' }, text: it.name }),
                el('td', null, el('span', { className: 'badge badge-warning', text: t('installer.age_badge', { days: it.age_days ?? 14 }) })),
                el('td', { className: 'mono text-right', text: it.size_human || formatBytes(it.size_bytes) }),
                el('td', null, el('div', { className: 'mono text-muted truncate', title: it.path, text: it.path }))
              )
            )
          )
        )
      )
    )
  );
}
