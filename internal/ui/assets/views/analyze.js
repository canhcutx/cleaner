import { el, formatBytes, isPathInWhitelist, buildJobProgressCard } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  notify,
  loadAnalyze,
  recycleAnalyzeItems,
  revealInExplorer,
  addWhitelistEntry,
  pickFolder,
  cancelJob,
  formatApiError,
} from '../api.js';

let quickJumpInput = '';

// Mirrors core rules from upstream cmd/analyze/protect_windows.go for instant UI lock badges.
function isSystemProtectedAnalyzePath(rawPath) {
  if (!rawPath) return true;
  const norm = String(rawPath).trim().replace(/\//g, '\\').replace(/[. ]+$/, '').toLowerCase();
  if (!norm) return true;
  if (/^[a-z]:\\?$/.test(norm)) return true;

  const rest = norm.replace(/^[a-z]:/, '').replace(/^\\\\[^\\]+\\[^\\]+/, '');
  const trimmedRel = rest.replace(/\\+$/, '');
  if (!trimmedRel || trimmedRel === '\\') return true;

  const protectedRoots = [
    '\\windows',
    '\\program files',
    '\\program files (x86)',
    '\\programdata',
    '\\users\\default',
    '\\users\\public',
    '\\recovery',
    '\\system volume information',
    '\\$recycle.bin',
    '\\config.msi',
    '\\perflogs',
    '\\boot',
    '\\documents and settings',
    '\\$winreagent',
  ];
  for (const p of protectedRoots) {
    if (trimmedRel === p || trimmedRel.startsWith(`${p}\\`)) return true;
  }

  // Root-level system files or C:\<single-segment>
  const segs = trimmedRel.split('\\').filter(Boolean);
  if (segs.length === 1) {
    if (['pagefile.sys', 'hiberfil.sys', 'swapfile.sys'].includes(segs[0])) return true;
    if (norm.startsWith('c:\\')) return true;
  }

  // \Users or \Users\<profile>
  if (segs[0] === 'users' && segs.length <= 2) return true;

  // Profile heads: \Users\<name>\(Desktop|Documents|Downloads|Pictures|Videos|Music|AppData|OneDrive...)
  if (segs[0] === 'users' && segs.length === 3) {
    const head = segs[2];
    if (['desktop', 'documents', 'downloads', 'pictures', 'videos', 'music', 'appdata', 'onedrive'].includes(head) || head.startsWith('onedrive - ')) {
      return true;
    }
  }
  if (segs[0] === 'users' && segs.length === 4 && segs[2] === 'appdata') {
    if (['local', 'roaming', 'locallow'].includes(segs[3])) return true;
  }
  if (segs[0] === 'users' && segs.length >= 5 && segs[2] === 'appdata' && segs[3] === 'local') {
    if (['docker', 'mole', 'tw93.mole'].includes(segs[4])) return true;
  }
  return false;
}

function parentDirOf(targetPath) {
  if (!targetPath) return '';
  const cleaned = targetPath.replace(/\//g, '\\').replace(/\\+$/, '');
  if (/^[a-zA-Z]:$/.test(cleaned)) return '';
  const idx = cleaned.lastIndexOf('\\');
  if (idx < 0) return '';
  if (idx === 2 && cleaned[1] === ':') return cleaned.slice(0, 3);
  return cleaned.slice(0, idx);
}

export function renderAnalyzeView(container, helpers) {
  const { t, showToast, openConfirmModal } = helpers;
  const st = store.analyze;
  const report = st.report;
  const isRecycling = st.recycleJob?.state === 'running';
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');

  if (!report && !st.loading && !st.error) {
    queueMicrotask(() => {
      loadAnalyze('').catch((err) => showToast(formatApiError(err), 'danger'));
    });
  }

  const doJump = (path) => {
    loadAnalyze(path.trim()).catch((err) => showToast(formatApiError(err), 'danger'));
  };

  // Top Navigation & Path Toolbar
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'toolbar', style: { marginBottom: '10px' } },
        el('div', { className: 'breadcrumbs' },
          el('button', {
            type: 'button',
            className: `crumb-btn${!st.currentPath ? ' current' : ''}`,
            text: t('analyze.overview'),
            disabled: st.loading,
            on: { click: () => doJump('') },
          }),
          ...st.breadcrumbs.flatMap((c, idx) => [
            el('span', { className: 'text-muted', text: '›' }),
            el('button', {
              type: 'button',
              className: `crumb-btn${idx === st.breadcrumbs.length - 1 ? ' current' : ''}`,
              text: c.label,
              disabled: st.loading,
              on: { click: () => doJump(c.path) },
            }),
          ])
        ),
        el('div', { className: 'toolbar-group' },
          st.currentPath
            ? el('button', {
                type: 'button',
                className: 'btn btn-sm',
                disabled: st.loading,
                text: t('analyze.up'),
                on: { click: () => doJump(parentDirOf(st.currentPath)) },
              })
            : null,
          el('button', {
            type: 'button',
            className: 'btn btn-sm',
            disabled: st.loading,
            on: { click: () => doJump(st.currentPath) },
          }, icon('refresh', 13), el('span', { text: t('common.refresh') }))
        )
      ),
      el('div', { className: 'toolbar-group' },
        el('input', {
          type: 'text',
          className: 'input mono',
          style: { flex: '1', minWidth: '220px' },
          placeholder: t('analyze.jump_placeholder'),
          value: quickJumpInput,
          dataset: { focusKey: 'analyze-jump' },
          on: {
            input: (e) => { quickJumpInput = e.target.value; },
            keydown: (e) => {
              if (e.key === 'Enter' && quickJumpInput.trim()) {
                doJump(quickJumpInput);
              }
            },
          },
        }),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          disabled: st.loading,
          text: t('analyze.jump_btn'),
          on: {
            click: () => {
              if (quickJumpInput.trim()) doJump(quickJumpInput);
            },
          },
        }),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          disabled: st.loading,
          on: {
            click: async () => {
              try {
                const res = await pickFolder(t('title.analyze'));
                if (!res?.cancelled && res?.path) {
                  quickJumpInput = res.path;
                  doJump(res.path);
                }
              } catch (err) {
                showToast(formatApiError(err), 'danger');
              }
            },
          },
        }, icon('folder', 13), el('span', { text: t('common.pick_folder') }))
      )
    )
  );

  const logCard = buildJobProgressCard(st.recycleJob, st.recycleLogs, t, (id) => {
    cancelJob(id).catch((err) => showToast(formatApiError(err), 'danger'));
  });
  if (logCard) container.appendChild(logCard);

  if (Array.isArray(st.lastRecycleResult)) {
    const okCount = st.lastRecycleResult.filter((r) => r.status === 'recycled').length;
    const errRows = st.lastRecycleResult.filter((r) => r.status !== 'recycled');
    container.appendChild(
      el('div', { className: `notice ${errRows.length > 0 ? 'notice-warning' : 'notice-success'}` },
        el('div', { className: 'notice-main' },
          icon('shield', 16),
          el('div', null,
            el('div', { text: t('analyze.recycle_done', { count: okCount }) }),
            ...errRows.map((er) =>
              el('div', { className: 'mono', style: { fontSize: '12px' }, text: `${er.path}: ${er.error || er.status}` })
            )
          )
        )
      )
    );
  }

  if (st.loading) {
    container.appendChild(
      el('div', { className: 'card empty-state' },
        el('span', { className: 'spinner' }),
        el('div', { text: t('common.loading') })
      )
    );
    return;
  }

  if (st.error) {
    container.appendChild(
      el('div', { className: 'notice notice-danger' }, el('span', { text: st.error }))
    );
  }

  if (!report) return;

  if (report.scan_status === 'partial') {
    container.appendChild(
      el('div', { className: 'notice notice-warning' },
        el('div', { className: 'notice-main' },
          icon('alert', 16),
          el('span', { text: t('analyze.partial_notice') })
        )
      )
    );
  }

  const entries = Array.isArray(report.entries) ? report.entries : [];
  const largeFiles = Array.isArray(report.large_files) ? report.large_files : [];
  const isOverview = Boolean(report.overview);

  // Selection map lookup for Recycle modal
  const selectableMap = new Map();
  for (const row of entries) selectableMap.set(row.path, row);
  for (const lf of largeFiles) selectableMap.set(lf.path, lf);

  const selectedItems = [];
  let selectedTotalSize = 0;
  for (const p of st.selectedPaths) {
    const row = selectableMap.get(p);
    if (row) {
      selectedItems.push(row);
      selectedTotalSize += Math.max(0, Number(row.size || 0));
    }
  }

  const confirmRecycle = () => {
    if (selectedItems.length === 0) return;
    openConfirmModal({
      title: t('analyze.confirm_title', { count: selectedItems.length }),
      warning: t('analyze.confirm_warning'),
      tone: 'primary',
      items: selectedItems.map((it) => ({
        label: it.path,
        meta: formatBytes(it.size),
      })),
      confirmText: t('analyze.btn_recycle', { count: selectedItems.length, size: formatBytes(selectedTotalSize) }),
      onConfirm: async () => {
        try {
          await recycleAnalyzeItems(
            selectedItems.map((it) => ({ path: it.path, size: formatBytes(it.size) }))
          );
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      },
    });
  };

  // Summary & Subtabs / Recycle Action Header
  const subTabsNode = !isOverview
    ? el('div', { className: 'subtabs' },
        el('button', {
          type: 'button',
          className: `subtab${st.activeSubTab === 'entries' ? ' active' : ''}`,
          text: t('analyze.tab_entries', { count: entries.length }),
          on: { click: () => { st.activeSubTab = 'entries'; notify(); } },
        }),
        el('button', {
          type: 'button',
          className: `subtab${st.activeSubTab === 'large' ? ' active' : ''}`,
          text: t('analyze.tab_large', { count: largeFiles.length }),
          on: { click: () => { st.activeSubTab = 'large'; notify(); } },
        })
      )
    : null;

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'toolbar' },
        el('div', { className: 'toolbar-group' },
          subTabsNode,
          el('span', { className: 'badge', text: t('analyze.total_size', { size: formatBytes(report.total_size) }) }),
          !isOverview && report.total_files
            ? el('span', { className: 'badge', text: t('analyze.total_files', { count: report.total_files }) })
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
            disabled: selectedItems.length === 0 || isRecycling || mutatingBusy,
            on: { click: confirmRecycle },
          }, el('span', { text: t('analyze.btn_recycle', { count: selectedItems.length, size: formatBytes(selectedTotalSize) }) }))
        )
      )
    )
  );

  const renderEntryRow = (entry, maxBytes, allowDrill) => {
    const wlProtected = Boolean(entry.whitelisted || isPathInWhitelist(entry.path, store.whitelist.entries));
    const sysProtected = isSystemProtectedAnalyzePath(entry.path);
    const locked = wlProtected || sysProtected;
    if (locked && st.selectedPaths.has(entry.path)) {
      st.selectedPaths.delete(entry.path);
    }

    const sizeNum = Math.max(0, Number(entry.size || 0));
    const pct = maxBytes > 0 ? Math.min(100, Math.max(sizeNum > 0 ? 2 : 0, (sizeNum / maxBytes) * 100)) : 0;

    let protectBadge = null;
    if (wlProtected) {
      protectBadge = el('span', {
        className: 'badge badge-success',
        title: entry.whitelist_reason || '',
        text: t('analyze.protected_whitelist'),
      });
    } else if (sysProtected) {
      protectBadge = el('span', {
        className: 'badge badge-warning',
        text: t('analyze.protected_system'),
      });
    }

    return el('div', { className: 'checkbox-row', style: { flexDirection: 'column', alignItems: 'stretch', gap: '8px' } },
      el('div', { className: 'toolbar' },
        el('div', { className: 'toolbar-group', style: { flex: '1', minWidth: '0' } },
          el('input', {
            type: 'checkbox',
            checked: !locked && st.selectedPaths.has(entry.path),
            disabled: locked || isRecycling,
            ariaLabel: entry.name || entry.path,
            on: {
              change: (e) => {
                if (e.target.checked) st.selectedPaths.add(entry.path);
                else st.selectedPaths.delete(entry.path);
                notify();
              },
            },
          }),
          entry.is_dir ? icon('folder', 16) : icon('file', 16),
          allowDrill && entry.is_dir
            ? el('button', {
                type: 'button',
                className: 'btn btn-ghost btn-sm',
                style: { fontWeight: '650', padding: '2px 6px' },
                text: entry.name || entry.path,
                on: { click: () => doJump(entry.path) },
              })
            : el('span', { style: { fontWeight: '600' }, text: entry.name || entry.path }),
          entry.insight ? el('span', { className: 'badge badge-accent', text: t('analyze.insight_badge') }) : null,
          entry.cleanable ? el('span', { className: 'badge badge-info', text: t('analyze.cleanable_badge') }) : null,
          protectBadge
        ),
        el('div', { className: 'toolbar-group' },
          el('strong', { className: 'mono', text: entry.size < 0 ? '—' : formatBytes(sizeNum) }),
          el('button', {
            type: 'button',
            className: 'btn btn-xs',
            text: t('common.open_explorer'),
            on: {
              click: async () => {
                try {
                  await revealInExplorer(entry.path);
                } catch (err) {
                  showToast(formatApiError(err), 'danger');
                }
              },
            },
          }),
          el('button', {
            type: 'button',
            className: 'btn btn-xs',
            disabled: wlProtected,
            text: wlProtected ? t('common.whitelisted') : t('common.whitelist_btn'),
            on: {
              click: async () => {
                try {
                  await addWhitelistEntry(entry.path);
                  entry.whitelisted = true;
                  st.selectedPaths.delete(entry.path);
                  showToast(t('clean.whitelist_added', { path: entry.path }), 'success');
                } catch (err) {
                  showToast(formatApiError(err), 'danger');
                }
              },
            },
          })
        )
      ),
      el('div', { className: 'mono text-muted truncate', style: { fontSize: '11.5px', paddingLeft: '26px' }, title: entry.path, text: entry.path }),
      el('div', { className: 'bar-track' },
        el('div', { className: 'bar-fill', style: { width: `${pct.toFixed(1)}%` } })
      )
    );
  };

  if (isOverview) {
    const locations = entries.filter((e) => !e.insight);
    const insights = entries.filter((e) => e.insight);
    const maxLoc = Math.max(1, ...locations.map((e) => Math.max(0, Number(e.size || 0))));
    const maxIns = Math.max(1, ...insights.map((e) => Math.max(0, Number(e.size || 0))));

    if (insights.length > 0) {
      container.appendChild(
        el('div', { className: 'card' },
          el('div', { className: 'card-header' },
            el('h3', { className: 'card-title', text: t('analyze.insights_title') })
          ),
          el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
            ...insights.map((e) => renderEntryRow(e, maxIns, true))
          )
        )
      );
    }

    container.appendChild(
      el('div', { className: 'card' },
        el('div', { className: 'card-header' },
          el('h3', { className: 'card-title', text: t('analyze.locations_title') })
        ),
        locations.length === 0
          ? el('div', { className: 'empty-state', text: t('common.empty') })
          : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
              ...locations.map((e) => renderEntryRow(e, maxLoc, true))
            )
      )
    );
  } else if (st.activeSubTab === 'large') {
    const maxLF = Math.max(1, ...largeFiles.map((f) => Math.max(0, Number(f.size || 0))));
    container.appendChild(
      el('div', { className: 'card' },
        largeFiles.length === 0
          ? el('div', { className: 'empty-state', text: t('common.empty') })
          : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
              ...largeFiles.map((f) => renderEntryRow({ ...f, is_dir: false }, maxLF, false))
            )
      )
    );
  } else {
    const maxEnt = Math.max(1, Number(report.total_size || 0), ...entries.map((e) => Math.max(0, Number(e.size || 0))));
    container.appendChild(
      el('div', { className: 'card' },
        entries.length === 0
          ? el('div', { className: 'empty-state', text: t('common.empty') })
          : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
              ...entries.map((e) => renderEntryRow(e, maxEnt, true))
            )
      )
    );
  }
}
