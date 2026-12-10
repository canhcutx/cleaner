import { el, formatBytes, isPathInWhitelist, buildJobProgressCard } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  notify,
  loadPurgePaths,
  savePurgePaths,
  pickFolder,
  startPurgeScan,
  startPurgeRemove,
  cancelJob,
  formatApiError,
} from '../api.js';

let manualRootInput = '';

export function renderPurgeView(container, helpers) {
  const { t, showToast, openConfirmModal } = helpers;
  const st = store.purge;
  const isScanning = st.scanJob?.state === 'running';
  const isRemoving = st.removeJob?.state === 'running';
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');

  if (!st.loadedPaths) {
    queueMicrotask(() => {
      loadPurgePaths().catch((err) => showToast(formatApiError(err), 'danger'));
    });
  }

  const addRootPath = async (rawPath) => {
    const trimmed = String(rawPath || '').trim();
    if (!trimmed) return;
    const exists = st.configuredPaths.some((p) => p.toLowerCase() === trimmed.toLowerCase());
    if (exists) return;
    try {
      await savePurgePaths([...st.configuredPaths, trimmed]);
      manualRootInput = '';
    } catch (err) {
      showToast(formatApiError(err), 'danger');
    }
  };

  const removeRootPath = async (target) => {
    const next = st.configuredPaths.filter((p) => p !== target);
    try {
      await savePurgePaths(next);
    } catch (err) {
      showToast(formatApiError(err), 'danger');
    }
  };

  // Scan Roots Card (purge_paths.txt)
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('h3', { className: 'card-title', text: t('purge.roots_title') }),
        el('button', {
          type: 'button',
          className: 'btn btn-primary',
          disabled: isScanning || isRemoving,
          on: {
            click: () => startPurgeScan().catch((err) => showToast(formatApiError(err), 'danger')),
          },
        }, icon('refresh', 14), el('span', { text: t('purge.btn_scan') }))
      ),
      st.configuredPaths.length === 0
        ? el('div', { className: 'text-secondary', style: { marginBottom: '10px', fontSize: '12.5px' }, text: t('purge.roots_empty_hint') })
        : el('div', { className: 'chip-list', style: { marginBottom: '10px' } },
            ...st.configuredPaths.map((p) =>
              el('span', { className: 'chip' },
                el('span', { className: 'mono', text: p }),
                el('button', {
                  type: 'button',
                  className: 'btn btn-ghost btn-xs',
                  text: '×',
                  ariaLabel: t('common.remove'),
                  on: { click: () => removeRootPath(p) },
                })
              )
            )
          ),
      el('div', { className: 'toolbar-group' },
        el('input', {
          type: 'text',
          className: 'input mono',
          style: { flex: '1', minWidth: '220px' },
          placeholder: t('purge.path_placeholder'),
          value: manualRootInput,
          dataset: { focusKey: 'purge-root-input' },
          on: {
            input: (e) => { manualRootInput = e.target.value; },
            keydown: (e) => {
              if (e.key === 'Enter' && manualRootInput.trim()) addRootPath(manualRootInput);
            },
          },
        }),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          text: t('common.add'),
          on: { click: () => addRootPath(manualRootInput) },
        }),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          on: {
            click: async () => {
              try {
                const res = await pickFolder(t('purge.roots_title'));
                if (!res?.cancelled && res?.path) await addRootPath(res.path);
              } catch (err) {
                showToast(formatApiError(err), 'danger');
              }
            },
          },
        }, icon('folder', 13), el('span', { text: t('common.pick_folder') }))
      )
    )
  );

  // Live SSE scan or remove logs (keep scan card visible if running or failed)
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
      el('div', { className: `notice ${r.failed_count > 0 ? 'notice-warning' : 'notice-success'}` },
        el('div', { className: 'notice-main' },
          icon('purge', 16),
          el('span', {
            text: t('purge.remove_summary', {
              removed: r.removed_count ?? 0,
              human: r.total_human || '0 B',
              held: r.held_count ?? 0,
              failed: r.failed_count ?? 0,
            }),
          })
        )
      )
    );
  }

  const scan = st.scanResult;
  if (!scan) {
    if (!st.scanJob || (st.scanJob.state !== 'running' && st.scanJob.state !== 'failed' && !st.scanJob.error)) {
      container.appendChild(
        el('div', { className: 'card empty-state' },
          icon('purge', 28),
          el('div', { text: t('purge.empty_hint') })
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
          el('span', { text: t('purge.held_notice', { count: scan.held_count }) })
        )
      )
    );
  }

  const artifacts = Array.isArray(scan.artifacts) ? scan.artifacts : [];
  const selectedArtifacts = artifacts.filter((a) => st.selectedPaths.has(a.path));
  const selectedBytes = selectedArtifacts.reduce((sum, a) => sum + Number(a.size_bytes || 0), 0);

  const confirmRemove = () => {
    if (selectedArtifacts.length === 0) return;
    const sizeText = formatBytes(selectedBytes);
    openConfirmModal({
      title: t('purge.confirm_title', { count: selectedArtifacts.length }),
      warning: t('purge.confirm_warning', { size: sizeText }),
      tone: 'danger',
      items: selectedArtifacts.map((a) => ({
        label: a.path,
        meta: a.size_human || formatBytes(a.size_bytes),
      })),
      confirmText: t('purge.btn_remove', { count: selectedArtifacts.length, size: sizeText }),
      onConfirm: async () => {
        try {
          await startPurgeRemove(selectedArtifacts.map((a) => a.path));
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      },
    });
  };

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('div', { className: 'toolbar-group' },
          el('span', { className: 'badge', text: `${artifacts.length} · ${formatBytes(scan.total_size_bytes)}` }),
          st.selectedPaths.size > 0
            ? el('button', {
                type: 'button',
                className: 'btn btn-sm',
                text: t('common.deselect_all'),
                on: { click: () => { st.selectedPaths.clear(); notify(); } },
              })
            : null
        ),
        el('button', {
          type: 'button',
          className: 'btn btn-danger',
          disabled: selectedArtifacts.length === 0 || isRemoving || mutatingBusy,
          on: { click: confirmRemove },
        }, el('span', { text: t('purge.btn_remove', { count: selectedArtifacts.length, size: formatBytes(selectedBytes) }) }))
      ),
      artifacts.length === 0
        ? el('div', { className: 'empty-state', text: t('purge.none_found') })
        : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
            ...artifacts.map((art) => {
              const wlProtected = isPathInWhitelist(art.path, store.whitelist.entries);
              const held = Boolean(art.held_by);
              const disabled = wlProtected || held || isRemoving;
              if (disabled && st.selectedPaths.has(art.path)) {
                st.selectedPaths.delete(art.path);
              }
              return el('div', { className: `checkbox-row${disabled ? ' disabled' : ''}` },
                el('label', { className: 'checkbox-label' },
                  el('input', {
                    type: 'checkbox',
                    checked: !disabled && st.selectedPaths.has(art.path),
                    disabled,
                    on: {
                      change: (e) => {
                        if (e.target.checked) st.selectedPaths.add(art.path);
                        else st.selectedPaths.delete(art.path);
                        notify();
                      },
                    },
                  }),
                  el('div', { style: { minWidth: '0', flex: '1' } },
                    el('div', { className: 'toolbar-group', style: { gap: '6px' } },
                      el('strong', { text: `${art.project || ''} / ${art.name}` }),
                      art.language ? el('span', { className: 'badge badge-accent', text: art.language }) : null,
                      art.type ? el('span', { className: 'badge', text: art.type }) : null,
                      el('span', { className: 'badge', text: t('purge.age_days', { days: art.age_days ?? 0 }) }),
                      held ? el('span', { className: 'badge badge-warning', text: `${t('purge.held_badge')}: ${art.held_by}` }) : null,
                      wlProtected ? el('span', { className: 'badge badge-success', text: t('common.whitelisted') }) : null
                    ),
                    el('div', { className: 'mono text-muted truncate', title: art.path, text: art.path })
                  )
                ),
                el('strong', { className: 'mono', text: art.size_human || formatBytes(art.size_bytes) })
              );
            })
          )
    )
  );
}
