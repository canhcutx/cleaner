import { el, isPathInWhitelist, buildJobProgressCard } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  notify,
  startCleanJob,
  cancelJob,
  addWhitelistEntry,
  buildCleanSignature,
  formatApiError,
  isAdminRelaunchDisabled,
} from '../api.js';

const STANDARD_CATEGORIES = ['user', 'browsers', 'apps_cache', 'dev', 'apps'];
const OPTIONAL_CATEGORIES = new Set(['game_media', 'gpu_shaders', 'system']);

function cleanCategoryTitle(t, cat) {
  return t(OPTIONAL_CATEGORIES.has(cat) ? `clean.opt.${cat}` : `clean.cat.${cat}`);
}

function currentCleanOptions(dryRun) {
  const cats = STANDARD_CATEGORIES.filter((c) => Boolean(store.clean.categories[c]));
  if (store.clean.gameMedia) cats.push('game_media');
  if (store.clean.gpuShaders) cats.push('gpu_shaders');
  if (store.appInfo.is_admin && store.clean.system) cats.push('system');
  return {
    dry_run: Boolean(dryRun),
    categories: cats,
    system: Boolean(store.appInfo.is_admin && store.clean.system),
    game_media: Boolean(store.clean.gameMedia),
    gpu_shaders: Boolean(store.clean.gpuShaders),
  };
}

let autoDryRunHandledForToken = 0;

export function renderCleanView(container, helpers, autoAction) {
  const { t, showToast, openConfirmModal, triggerAdminRelaunch } = helpers;
  const isAdmin = Boolean(store.appInfo.is_admin);
  const job = store.clean.job;
  const isRunning = job?.state === 'running';
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');

  if (autoAction === 'dry-run' || autoAction === 'dry_run' || autoAction === 'preview') {
    const marker = Date.now();
    if (!isRunning && marker - autoDryRunHandledForToken > 400) {
      autoDryRunHandledForToken = marker;
      queueMicrotask(async () => {
        try {
          const opts = currentCleanOptions(true);
          if (opts.categories.length === 0) {
            store.clean.categories.user = true;
            opts.categories = ['user'];
          }
          await startCleanJob(opts);
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      });
    }
  }

  const runDryRun = async () => {
    const opts = currentCleanOptions(true);
    if (opts.categories.length === 0) {
      showToast(t('clean.select_one_error'), 'warning');
      return;
    }
    try {
      await startCleanJob(opts);
    } catch (err) {
      showToast(formatApiError(err), 'danger');
    }
  };

  const confirmAndRunClean = () => {
    const opts = currentCleanOptions(false);
    if (opts.categories.length === 0) {
      showToast(t('clean.select_one_error'), 'warning');
      return;
    }
    const sig = buildCleanSignature(opts);
    const preview = store.clean.previewResult;
    const estimateText = preview && store.clean.previewSignature === sig
      ? t('clean.confirm_estimate', { human: preview.total_human || '0 B', items: preview.total_items ?? 0 })
      : t('clean.confirm_no_preview');

    openConfirmModal({
      title: t('clean.confirm_title'),
      body: estimateText,
      warning: t('clean.confirm_warning'),
      tone: 'danger',
      items: opts.categories.map((cat) => cleanCategoryTitle(t, cat)),
      confirmText: t('clean.btn_run'),
      onConfirm: async () => {
        try {
          await startCleanJob(opts);
        } catch (err) {
          showToast(formatApiError(err), 'danger');
        }
      },
    });
  };

  // Category Selection Card
  const categoriesCard = el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('h3', { className: 'card-title', text: t('clean.categories_title') }),
      el('div', { className: 'toolbar-group' },
        el('button', {
          type: 'button',
          className: 'btn',
          disabled: isRunning,
          on: { click: runDryRun },
        }, icon('refresh', 14), el('span', { text: t('clean.btn_preview') })),
        el('button', {
          type: 'button',
          className: 'btn btn-danger',
          disabled: isRunning || mutatingBusy,
          on: { click: confirmAndRunClean },
        }, icon('clean', 14), el('span', { text: t('clean.btn_run') }))
      )
    ),
    el('div', { className: 'grid-2' },
      el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
        ...STANDARD_CATEGORIES.map((cat) =>
          el('div', { className: 'checkbox-row' },
            el('label', { className: 'checkbox-label' },
              el('input', {
                type: 'checkbox',
                checked: Boolean(store.clean.categories[cat]),
                disabled: isRunning,
                on: {
                  change: (e) => {
                    store.clean.categories[cat] = e.target.checked;
                    notify();
                  },
                },
              }),
              el('div', null,
                el('div', { style: { fontWeight: '600' }, text: t(`clean.cat.${cat}`) }),
                el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: t(`clean.cat.${cat}_desc`) })
              )
            )
          )
        )
      ),
      el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
        el('div', { className: 'text-secondary', style: { fontWeight: '600', fontSize: '12.5px', marginBottom: '2px' }, text: t('clean.opt_title') }),
        el('div', { className: 'checkbox-row' },
          el('label', { className: 'checkbox-label' },
            el('input', {
              type: 'checkbox',
              checked: Boolean(store.clean.gameMedia),
              disabled: isRunning,
              on: { change: (e) => { store.clean.gameMedia = e.target.checked; notify(); } },
            }),
            el('div', null,
              el('div', { style: { fontWeight: '600' }, text: t('clean.opt.game_media') }),
              el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: t('clean.opt.game_media_desc') })
            )
          )
        ),
        el('div', { className: 'checkbox-row' },
          el('label', { className: 'checkbox-label' },
            el('input', {
              type: 'checkbox',
              checked: Boolean(store.clean.gpuShaders),
              disabled: isRunning,
              on: { change: (e) => { store.clean.gpuShaders = e.target.checked; notify(); } },
            }),
            el('div', null,
              el('div', { style: { fontWeight: '600' }, text: t('clean.opt.gpu_shaders') }),
              el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: t('clean.opt.gpu_shaders_desc') })
            )
          )
        ),
        el('div', { className: `checkbox-row${!isAdmin ? ' disabled' : ''}` },
          el('label', { className: 'checkbox-label' },
            el('input', {
              type: 'checkbox',
              checked: Boolean(isAdmin && store.clean.system),
              disabled: !isAdmin || isRunning,
              on: { change: (e) => { store.clean.system = e.target.checked; notify(); } },
            }),
            el('div', null,
              el('div', { className: 'toolbar-group', style: { gap: '6px' } },
                el('span', { style: { fontWeight: '600' }, text: t('clean.opt.system') }),
                !isAdmin ? el('span', { className: 'badge badge-warning', text: t('common.admin_badge') }) : null
              ),
              el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: t('clean.opt.system_desc') })
            )
          ),
          !isAdmin
            ? el('button', {
                type: 'button',
                className: 'btn btn-warning-soft btn-sm',
                disabled: isAdminRelaunchDisabled(),
                on: { click: () => triggerAdminRelaunch('clean') },
              }, icon('lock', 13), el('span', { text: t('app.relaunch_admin') }))
            : null
        )
      )
    )
  );
  container.appendChild(categoriesCard);

  // Live SSE Logs
  const logCard = buildJobProgressCard(job, store.clean.logs, t, (id) => {
    cancelJob(id).catch((err) => showToast(formatApiError(err), 'danger'));
  });
  if (logCard) container.appendChild(logCard);

  // Last Completed Run Summary
  if (store.clean.lastRunResult) {
    container.appendChild(renderCleanResultCard(store.clean.lastRunResult, false, t, showToast));
  }

  // Dry-Run Preview Card (persists across tabs)
  if (store.clean.previewResult) {
    container.appendChild(renderCleanResultCard(store.clean.previewResult, true, t, showToast));
  }
}

function renderCleanResultCard(res, isPreview, t, showToast) {
  const cats = Array.isArray(res.categories) ? res.categories : [];
  return el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', null,
        el('div', { className: 'toolbar-group' },
          el('h3', { className: 'card-title', text: isPreview ? t('clean.preview_title') : t('clean.run_title') }),
          isPreview ? el('span', { className: 'badge badge-info', text: t('common.dry_run_badge') }) : null,
          res.cancelled ? el('span', { className: 'badge badge-warning', text: t('common.cancelled_remaining') }) : null
        ),
        el('div', {
          className: 'card-subtitle',
          text: t('clean.summary_stats', {
            human: res.total_human || '0 B',
            items: res.total_items ?? 0,
            free: res.free_space || '—',
          }),
        })
      )
    ),
    res.clean_list_file
      ? el('div', { className: 'mono text-muted', style: { marginBottom: '10px', fontSize: '12px' }, text: t('clean.list_file', { path: res.clean_list_file }) })
      : null,
    el('div', { style: { display: 'flex', flexDirection: 'column', gap: '10px' } },
      ...cats.map((cat) => {
        const paths = Array.isArray(cat.paths) ? cat.paths : [];
        const expanded = Boolean(store.clean.expandedCategories[cat.id]);
        return el('div', { className: 'checkbox-row', style: { flexDirection: 'column', alignItems: 'stretch' } },
          el('div', { className: 'toolbar' },
            el('div', { className: 'toolbar-group' },
              el('strong', { text: cat.name || cat.id }),
              el('span', { className: 'badge', text: t('clean.items_count', { items: cat.items ?? 0, human: cat.size_human || '0 B' }) }),
              cat.status === 'failed' ? el('span', { className: 'badge badge-danger', text: t('common.failed') }) : null,
              cat.status === 'admin_required' ? el('span', { className: 'badge badge-warning', text: t('common.admin_badge') }) : null
            ),
            isPreview && paths.length > 0
              ? el('button', {
                  type: 'button',
                  className: 'btn btn-sm',
                  text: expanded ? t('clean.collapse_paths') : t('clean.expand_paths', { count: paths.length }),
                  on: {
                    click: () => {
                      store.clean.expandedCategories[cat.id] = !expanded;
                      notify();
                    },
                  },
                })
              : null
          ),
          cat.error ? el('div', { className: 'text-secondary', style: { fontSize: '12px', color: 'var(--danger)' }, text: cat.error }) : null,
          isPreview && expanded && paths.length > 0
            ? el('div', { className: 'details-list' },
                cat.paths_truncated
                  ? el('div', { className: 'notice notice-warning', text: t('clean.paths_truncated') })
                  : null,
                ...paths.map((item) => {
                  const protectedNow = isPathInWhitelist(item.path, store.whitelist.entries);
                  return el('div', { className: 'path-row' },
                    el('div', { style: { minWidth: '0', flex: '1' } },
                      item.description ? el('div', { className: 'text-muted', style: { fontSize: '11px' }, text: item.description }) : null,
                      el('div', { className: 'mono truncate', title: item.path, text: item.path })
                    ),
                    el('button', {
                      type: 'button',
                      className: `btn btn-xs ${protectedNow ? 'badge-success' : ''}`,
                      disabled: protectedNow,
                      text: protectedNow ? t('common.whitelisted') : t('common.whitelist_btn'),
                      on: {
                        click: async () => {
                          try {
                            await addWhitelistEntry(item.path);
                            showToast(t('clean.whitelist_added', { path: item.path }), 'success');
                          } catch (err) {
                            showToast(formatApiError(err), 'danger');
                          }
                        },
                      },
                    })
                  );
                })
              )
            : null
        );
      })
    )
  );
}
