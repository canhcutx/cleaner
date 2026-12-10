import { el, buildJobProgressCard } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  notify,
  startOptimizeJob,
  cancelJob,
  formatApiError,
  isAdminRelaunchDisabled,
} from '../api.js';

const OPTIMIZE_TASKS = [
  { id: 'health', admin: false },
  { id: 'disk_health', admin: false },
  { id: 'dns', admin: false },
  { id: 'startup', admin: false },
  { id: 'windows_update', admin: false },
  { id: 'disk_optimize', admin: true },
  { id: 'network', admin: true },
  { id: 'dism', admin: true },
  { id: 'sfc', admin: true },
];

function selectedOptimizeTasks(isAdmin) {
  return OPTIMIZE_TASKS
    .filter((task) => (!task.admin || isAdmin) && Boolean(store.optimize.tasks[task.id]))
    .map((task) => task.id);
}

export function renderOptimizeView(container, helpers) {
  const { t, showToast, openConfirmModal, triggerAdminRelaunch } = helpers;
  const st = store.optimize;
  const isAdmin = Boolean(store.appInfo.is_admin);
  const job = st.job;
  const isRunning = job?.state === 'running';
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');
  const chosen = selectedOptimizeTasks(isAdmin);

  const runDryRun = async () => {
    if (chosen.length === 0) return;
    try {
      await startOptimizeJob(chosen, true);
    } catch (err) {
      showToast(formatApiError(err), 'danger');
    }
  };

  const confirmRun = () => {
    if (chosen.length === 0) return;
    openConfirmModal({
      title: t('optimize.confirm_title', { count: chosen.length }),
      warning: t('optimize.confirm_warning'),
      tone: 'primary',
      items: chosen.map((id) => t(`optimize.task.${id}`)),
      confirmText: t('optimize.btn_run'),
      onConfirm: async () => {
        try {
          await startOptimizeJob(chosen, false);
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      },
    });
  };

  const orderedResults = st.lastResultKind === 'preview'
    ? [
        { res: st.previewResult, key: 'preview' },
        { res: st.lastRunResult, key: 'run' },
      ].filter((item) => Boolean(item.res))
    : [
        { res: st.lastRunResult, key: 'run' },
        { res: st.previewResult, key: 'preview' },
      ].filter((item) => Boolean(item.res));

  const healthBannerResult = orderedResults.find((item) => Boolean(item.res?.health))?.res || null;

  // Health summary banner if available from latest Optimize run or preview
  if (healthBannerResult?.health) {
    const h = healthBannerResult.health;
    container.appendChild(
      el('div', { className: 'notice notice-info' },
        el('div', { className: 'notice-main' },
          icon('optimize', 16),
          el('span', {
            text: t('optimize.health_banner', {
              cpu: h.cpu_name || 'CPU',
              cores: h.cpu_cores ?? '—',
              memUsed: h.memory_used_gb ?? 0,
              memTotal: h.memory_total_gb ?? 0,
              memPct: h.memory_used_percent ?? 0,
              diskUsed: h.disk_used_gb ?? 0,
              diskTotal: h.disk_total_gb ?? 0,
              diskPct: h.disk_used_percent ?? 0,
              uptime: h.uptime_days ?? 0,
            }),
          })
        )
      )
    );
  }

  // Task checklist
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('h3', { className: 'card-title', text: t('optimize.tasks_title') }),
        el('div', { className: 'toolbar-group' },
          el('button', {
            type: 'button',
            className: 'btn',
            disabled: chosen.length === 0 || isRunning,
            on: { click: runDryRun },
          }, icon('refresh', 14), el('span', { text: t('optimize.btn_preview') })),
          el('button', {
            type: 'button',
            className: 'btn btn-primary',
            disabled: chosen.length === 0 || isRunning || mutatingBusy,
            on: { click: confirmRun },
          }, icon('optimize', 14), el('span', { text: t('optimize.btn_run') }))
        )
      ),
      el('div', { className: 'grid-2' },
        ...OPTIMIZE_TASKS.map((task) => {
          const locked = task.admin && !isAdmin;
          const checked = !locked && Boolean(st.tasks[task.id]);
          return el('div', { className: `checkbox-row${locked ? ' disabled' : ''}` },
            el('label', { className: 'checkbox-label' },
              el('input', {
                type: 'checkbox',
                checked,
                disabled: locked || isRunning,
                on: {
                  change: (e) => {
                    st.tasks[task.id] = e.target.checked;
                    notify();
                  },
                },
              }),
              el('div', null,
                el('div', { className: 'toolbar-group', style: { gap: '6px' } },
                  el('span', { style: { fontWeight: '600' }, text: t(`optimize.task.${task.id}`) }),
                  locked ? el('span', { className: 'badge badge-warning', text: t('common.admin_badge') }) : null
                ),
                el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: t(`optimize.task.${task.id}_desc`) })
              )
            ),
            locked
              ? el('button', {
                  type: 'button',
                  className: 'btn btn-warning-soft btn-xs',
                  disabled: isAdminRelaunchDisabled(),
                  on: { click: () => triggerAdminRelaunch('optimize') },
                }, icon('lock', 12), el('span', { text: t('app.relaunch_admin') }))
              : null
          );
        })
      )
    )
  );

  // Live SSE progress
  const logCard = buildJobProgressCard(job, st.logs, t, (id) => {
    cancelJob(id).catch((err) => showToast(formatApiError(err), 'danger'));
  });
  if (logCard) container.appendChild(logCard);

  // Render both run and preview results (most recent first) so neither hides the other.
  for (const entry of orderedResults) {
    container.appendChild(renderOptimizeResultCard(entry.res, entry.key, st, t));
  }
}

function renderOptimizeResultCard(res, kindKey, st, t) {
  const tasks = Array.isArray(res.tasks) ? res.tasks : [];
  const startups = Array.isArray(res.startup_programs) ? res.startup_programs : [];
  const showStartup = Boolean(st.showStartup?.[kindKey]);

  return el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', null,
        el('div', { className: 'toolbar-group' },
          el('h3', { className: 'card-title', text: t('title.optimize') }),
          res.dry_run ? el('span', { className: 'badge badge-info', text: t('common.dry_run_badge') }) : null,
          res.cancelled ? el('span', { className: 'badge badge-warning', text: t('common.cancelled_remaining') }) : null
        ),
        el('div', {
          className: 'card-subtitle',
          text: t('optimize.summary_stats', {
            applied: res.optimizations_applied ?? 0,
            found: res.issues_found ?? 0,
            fixed: res.issues_fixed ?? 0,
          }),
        })
      ),
      startups.length > 0
        ? el('button', {
            type: 'button',
            className: 'btn btn-sm',
            text: t('optimize.startup_toggle', { count: startups.length }),
            on: {
              click: () => {
                if (!st.showStartup || typeof st.showStartup !== 'object') {
                  st.showStartup = { preview: false, run: false };
                }
                st.showStartup[kindKey] = !showStartup;
                notify();
              },
            },
          })
        : null
    ),
    el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
      ...tasks.map((tk) => {
        const cls =
          tk.status === 'completed' ? 'badge-success' :
          tk.status === 'dry_run' ? 'badge-info' :
          tk.status === 'warning' || tk.status === 'admin_required' ? 'badge-warning' :
          tk.status === 'failed' ? 'badge-danger' : '';
        const statusText = tk.status === 'cancelled_remaining'
          ? t('common.cancelled_remaining')
          : t(`optimize.status.${tk.status}`);
        return el('div', { className: 'path-row' },
          el('div', { style: { minWidth: '0', flex: '1' } },
            el('div', { style: { fontWeight: '600' }, text: t(`optimize.task.${tk.id}`) }),
            tk.detail ? el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: tk.detail }) : null
          ),
          el('span', { className: `badge ${cls}`, text: statusText })
        );
      })
    ),
    showStartup && startups.length > 0
      ? el('div', { className: 'table-wrap', style: { marginTop: '14px' } },
          el('table', { className: 'data-table' },
            el('thead', null,
              el('tr', null,
                el('th', { text: t('optimize.startup_name') }),
                el('th', { text: t('optimize.startup_loc') }),
                el('th', { text: t('optimize.startup_state') }),
                el('th', { text: t('optimize.startup_cmd') })
              )
            ),
            el('tbody', null,
              ...startups.map((sp) =>
                el('tr', null,
                  el('td', { style: { fontWeight: '600' }, text: sp.name || '—' }),
                  el('td', null, el('span', { className: 'badge', text: sp.location || '—' })),
                  el('td', null,
                    el('span', {
                      className: `badge ${sp.enabled ? 'badge-success' : ''}`,
                      text: sp.enabled ? t('optimize.startup_enabled') : t('optimize.startup_disabled'),
                    })
                  ),
                  el('td', null, el('div', { className: 'mono text-secondary truncate', title: sp.command || '', text: sp.command || '—' }))
                )
              )
            )
          )
        )
      : null
  );
}
