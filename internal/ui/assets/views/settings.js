import { el, formatBytes, formatTimestamp } from '../dom.js';
import { icon } from '../icons.js';
import {
  store,
  saveSettings,
  loadSchedulerStatus,
  setSchedulerPaused,
  checkUpdates,
  applyUpdate,
  loadTelemetrySummary,
  clearTelemetryData,
  loadIssueURL,
  loadSecurityStatus,
  formatApiError,
  isAdminRelaunchDisabled,
} from '../api.js';

let lastSettingsFetchAt = 0;
let settingsFetching = false;
let webhookDraft = null;

function makeToggleRow(title, hint, checked, disabled, onChange) {
  return el('div', { className: `checkbox-row${disabled ? ' disabled' : ''}` },
    el('div', { style: { minWidth: '0', flex: '1' } },
      el('div', { style: { fontWeight: '600' }, text: title }),
      hint ? el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: hint }) : null
    ),
    el('label', { className: 'switch' },
      el('input', {
        type: 'checkbox',
        checked: Boolean(checked),
        disabled: Boolean(disabled),
        on: { change: (e) => onChange(e.target.checked, e.target) },
      }),
      el('span', { className: 'switch-track' })
    )
  );
}

export function renderSettingsView(container, helpers) {
  const { t, showToast, openConfirmModal, triggerAdminRelaunch } = helpers;
  const s = store.settings;
  const info = store.appInfo;
  const extra = store.settingsExtra;
  const isAdmin = Boolean(info.is_admin);
  const mutatingBusy = Boolean(store.activeMutatingJob && store.activeMutatingJob.state === 'running');

  if (webhookDraft === null) {
    webhookDraft = s.webhook_url || '';
  }

  if (!settingsFetching && Date.now() - lastSettingsFetchAt > 4000) {
    lastSettingsFetchAt = Date.now();
    settingsFetching = true;
    queueMicrotask(async () => {
      try {
        await Promise.all([
          loadSchedulerStatus().catch(() => null),
          loadTelemetrySummary().catch(() => null),
          loadSecurityStatus().catch(() => null),
          loadIssueURL().catch(() => null),
        ]);
      } finally {
        settingsFetching = false;
      }
    });
  }

  const updateSetting = async (patch, revertCheckbox = null, prevValue = null) => {
    try {
      await saveSettings(patch);
      await loadSchedulerStatus().catch(() => null);
      showToast(t('settings.saved'), 'success', 2500);
    } catch (err) {
      if (revertCheckbox && prevValue !== null) {
        revertCheckbox.checked = Boolean(prevValue);
      }
      showToast(formatApiError(err), 'danger', 5500);
    }
  };

  // 1. General & Window Behavior
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('h3', { className: 'card-title', text: t('settings.general_title') })
      ),
      el('div', { className: 'grid-2', style: { marginBottom: '10px' } },
        el('div', { className: 'checkbox-row' },
          el('span', { style: { fontWeight: '600' }, text: t('settings.language') }),
          el('select', {
            className: 'select',
            value: s.language,
            on: { change: (e) => updateSetting({ language: e.target.value }) },
          },
            el('option', { value: 'vi', text: 'Tiếng Việt (vi)', selected: s.language === 'vi' }),
            el('option', { value: 'en', text: 'English (en)', selected: s.language === 'en' })
          )
        ),
        el('div', { className: 'checkbox-row' },
          el('span', { style: { fontWeight: '600' }, text: t('settings.theme') }),
          el('select', {
            className: 'select',
            value: s.theme,
            on: { change: (e) => updateSetting({ theme: e.target.value }) },
          },
            el('option', { value: 'dark', text: t('app.theme.dark'), selected: s.theme !== 'light' }),
            el('option', { value: 'light', text: t('app.theme.light'), selected: s.theme === 'light' })
          )
        )
      ),
      el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
        makeToggleRow(
          t('settings.minimize_tray'),
          t('settings.minimize_tray_hint'),
          s.minimize_to_tray,
          false,
          (val, cb) => updateSetting({ minimize_to_tray: val }, cb, s.minimize_to_tray)
        ),
        makeToggleRow(
          t('settings.start_windows'),
          t('settings.start_windows_hint'),
          s.start_with_windows,
          false,
          (val, cb) => updateSetting({ start_with_windows: val }, cb, s.start_with_windows)
        ),
        makeToggleRow(
          t('settings.auto_elevate'),
          t('settings.auto_elevate_hint'),
          s.auto_elevate_on_manual_launch,
          false,
          (val, cb) => updateSetting({ auto_elevate_on_manual_launch: val }, cb, s.auto_elevate_on_manual_launch)
        ),
        el('div', { className: 'checkbox-row' },
          el('div', null,
            el('div', { style: { fontWeight: '600' }, text: t('settings.privileges_title') }),
            el('div', { className: 'text-secondary', style: { fontSize: '12px' }, text: isAdmin ? t('app.mode.admin') : t('app.mode.user') })
          ),
          !isAdmin
            ? el('button', {
                type: 'button',
                className: 'btn btn-warning-soft btn-sm',
                disabled: isAdminRelaunchDisabled(),
                on: { click: () => triggerAdminRelaunch('settings') },
              }, icon('lock', 13), el('span', { text: t('app.relaunch_admin') }))
            : el('span', { className: 'badge badge-warning', text: t('app.mode.admin') })
        )
      )
    )
  );

  // 2. Safe Background Schedule
  const sched = extra.schedulerStatus || { enabled: false, paused: false, next_run: '', last_run: s.last_scheduled_run };
  const lang = s.language === 'en' ? 'en' : 'vi';
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('div', null,
          el('h3', { className: 'card-title', text: t('settings.schedule_title') }),
          el('div', { className: 'card-subtitle', text: t('settings.schedule_desc') })
        ),
        !isAdmin && s.schedule_enabled
          ? el('button', {
              type: 'button',
              className: 'btn btn-sm',
              on: {
                click: async () => {
                  try {
                    await setSchedulerPaused(!sched.paused);
                  } catch (err) {
                    showToast(formatApiError(err), 'danger');
                  }
                },
              },
            }, el('span', { text: sched.paused ? t('settings.schedule_resume_btn') : t('settings.schedule_pause_btn') }))
          : null
      ),
      isAdmin
        ? el('div', { className: 'notice notice-warning', style: { marginBottom: '10px' } },
            el('div', { className: 'notice-main' }, icon('alert', 16), el('span', { text: t('settings.schedule_admin_disabled') }))
          )
        : null,
      makeToggleRow(
        t('settings.schedule_enable'),
        null,
        s.schedule_enabled,
        false,
        (val, cb) => updateSetting({ schedule_enabled: val }, cb, s.schedule_enabled)
      ),
      el('div', { className: 'grid-3', style: { marginTop: '10px' } },
        el('div', { className: 'checkbox-row' },
          el('span', { text: t('settings.schedule_freq') }),
          el('select', {
            className: 'select',
            disabled: !s.schedule_enabled,
            value: s.schedule_frequency,
            on: { change: (e) => updateSetting({ schedule_frequency: e.target.value }) },
          },
            el('option', { value: 'daily', text: t('settings.schedule_daily'), selected: s.schedule_frequency === 'daily' }),
            el('option', { value: 'weekly', text: t('settings.schedule_weekly'), selected: s.schedule_frequency !== 'daily' })
          )
        ),
        el('div', { className: 'checkbox-row' },
          el('span', { text: t('settings.schedule_weekday') }),
          el('select', {
            className: 'select',
            disabled: !s.schedule_enabled || s.schedule_frequency === 'daily',
            value: String(s.schedule_weekday ?? 0),
            on: { change: (e) => updateSetting({ schedule_weekday: Number(e.target.value) }) },
          },
            ...[0, 1, 2, 3, 4, 5, 6].map((d) =>
              el('option', { value: String(d), text: t(`weekday.${d}`), selected: Number(s.schedule_weekday ?? 0) === d })
            )
          )
        ),
        el('div', { className: 'checkbox-row' },
          el('span', { text: t('settings.schedule_time') }),
          el('input', {
            type: 'time',
            className: 'input mono',
            disabled: !s.schedule_enabled,
            value: s.schedule_time || '10:00',
            on: {
              change: (e) => {
                if (e.target.value) updateSetting({ schedule_time: e.target.value });
              },
            },
          })
        )
      ),
      el('div', { className: 'toolbar-group', style: { marginTop: '10px' } },
        s.schedule_enabled && !isAdmin
          ? el('span', {
              className: `badge ${sched.paused ? 'badge-warning' : 'badge-success'}`,
              text: sched.paused ? t('settings.schedule_paused') : t('settings.schedule_active'),
            })
          : null,
        el('span', {
          className: 'badge',
          text: t('settings.schedule_next', { val: sched.next_run ? formatTimestamp(sched.next_run, lang) : t('common.never') }),
        }),
        el('span', {
          className: 'badge',
          text: t('settings.schedule_last', { val: (sched.last_run || s.last_scheduled_run) ? formatTimestamp(sched.last_run || s.last_scheduled_run, lang) : t('common.never') }),
        })
      )
    )
  );

  // 3. GitHub Releases Auto-Updater
  const up = extra.updaterResult;
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('div', null,
          el('div', { className: 'toolbar-group' },
            el('h3', { className: 'card-title', text: t('settings.updater_title') }),
            el('span', {
              className: `badge ${info.is_installed_mode ? 'badge-accent' : ''}`,
              text: info.is_installed_mode ? t('settings.updater_mode_installed') : t('settings.updater_mode_portable'),
            })
          )
        ),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          disabled: extra.updaterChecking || extra.updaterApplying,
          on: {
            click: () => checkUpdates().catch((err) => showToast(formatApiError(err), 'danger')),
          },
        }, icon('refresh', 13), el('span', { text: extra.updaterChecking ? t('settings.updater_checking') : t('settings.updater_check_btn') }))
      ),
      makeToggleRow(
        t('settings.updater_auto_check'),
        null,
        s.auto_check_updates,
        false,
        (val, cb) => updateSetting({ auto_check_updates: val }, cb, s.auto_check_updates)
      ),
      extra.updaterError
        ? el('div', { className: 'notice notice-danger', style: { marginTop: '10px' } }, el('span', { text: extra.updaterError }))
        : null,
      renderUpdaterResult(up, info, extra, mutatingBusy, t, openConfirmModal, showToast)
    )
  );

  // 4. Telemetry & Diagnostics
  const tel = extra.telemetrySummary || { total_events: 0, total_bytes_freed: 0, error_count: 0, feature_counts: {} };
  const issueInfo = extra.issueUrl;
  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('h3', { className: 'card-title', text: t('settings.telemetry_title') }),
        el('div', { className: 'toolbar-group' },
          issueInfo?.configured && issueInfo?.url
            ? el('a', {
                className: 'btn btn-sm',
                href: issueInfo.url,
                target: '_blank',
                rel: 'noopener noreferrer',
              }, icon('external', 13), el('span', { text: t('settings.telemetry_issue_btn') }))
            : el('button', {
                type: 'button',
                className: 'btn btn-sm',
                on: { click: () => showToast(t('settings.telemetry_issue_unconfigured'), 'info') },
              }, icon('external', 13), el('span', { text: t('settings.telemetry_issue_btn') })),
          el('button', {
            type: 'button',
            className: 'btn btn-danger btn-sm',
            text: t('settings.telemetry_clear'),
            on: {
              click: () => {
                openConfirmModal({
                  title: t('settings.telemetry_clear'),
                  body: t('settings.telemetry_clear_confirm'),
                  tone: 'danger',
                  confirmText: t('settings.telemetry_clear'),
                  onConfirm: async () => {
                    try {
                      await clearTelemetryData();
                      await loadIssueURL().catch(() => null);
                      showToast(t('settings.telemetry_cleared'), 'info');
                    } catch (err) {
                      showToast(formatApiError(err), 'danger');
                    }
                  },
                });
              },
            },
          })
        )
      ),
      el('div', { className: 'notice notice-info', style: { marginBottom: '12px' } },
        el('div', { className: 'notice-main' }, icon('shield', 16), el('span', { text: t('settings.telemetry_privacy') }))
      ),
      el('div', { className: 'grid-3', style: { marginBottom: '12px' } },
        el('div', { className: 'checkbox-row', style: { flexDirection: 'column', gap: '2px' } },
          el('div', { className: 'stat-label', text: t('settings.telemetry_events') }),
          el('div', { className: 'stat-value', text: String(tel.total_events ?? 0) })
        ),
        el('div', { className: 'checkbox-row', style: { flexDirection: 'column', gap: '2px' } },
          el('div', { className: 'stat-label', text: t('settings.telemetry_freed') }),
          el('div', { className: 'stat-value', text: formatBytes(tel.total_bytes_freed) })
        ),
        el('div', { className: 'checkbox-row', style: { flexDirection: 'column', gap: '2px' } },
          el('div', { className: 'stat-label', text: t('settings.telemetry_errors') }),
          el('div', { className: 'stat-value', text: String(tel.error_count ?? 0) })
        )
      ),
      el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
        makeToggleRow(
          t('settings.telemetry_local_toggle'),
          null,
          s.local_telemetry_enabled,
          false,
          (val, cb) => updateSetting({ local_telemetry_enabled: val }, cb, s.local_telemetry_enabled)
        ),
        makeToggleRow(
          t('settings.telemetry_webhook_toggle'),
          null,
          s.webhook_enabled,
          false,
          (val, cb) => {
            const urlVal = webhookDraft.trim();
            if (val && !/^https:\/\/.+/i.test(urlVal)) {
              cb.checked = false;
              showToast(t('settings.telemetry_webhook_invalid'), 'warning');
              return;
            }
            updateSetting({ webhook_enabled: val, webhook_url: urlVal }, cb, s.webhook_enabled);
          }
        ),
        el('div', { className: 'toolbar-group' },
          el('input', {
            type: 'url',
            className: 'input mono',
            style: { flex: '1', minWidth: '240px' },
            placeholder: t('settings.telemetry_webhook_url'),
            value: webhookDraft,
            dataset: { focusKey: 'webhook-url-input' },
            on: { input: (e) => { webhookDraft = e.target.value; } },
          }),
          el('button', {
            type: 'button',
            className: 'btn btn-sm',
            text: t('settings.telemetry_webhook_save'),
            on: {
              click: () => {
                const urlVal = webhookDraft.trim();
                if (s.webhook_enabled && !/^https:\/\/.+/i.test(urlVal)) {
                  showToast(t('settings.telemetry_webhook_invalid'), 'warning');
                  return;
                }
                updateSetting({ webhook_url: urlVal });
              },
            },
          })
        )
      )
    )
  );

  // 5. SHA-256 Security Integrity Status
  const sec = extra.securityStatus || info.integrity || {};
  let secBadgeClass = 'badge-success';
  let secLabel = t('app.integrity.ok');
  if (sec.dev_bypass) {
    secBadgeClass = 'badge-info';
    secLabel = t('app.integrity.dev');
  } else if (!sec.ok) {
    secBadgeClass = 'badge-danger';
    secLabel = t('app.integrity.fail');
  }

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('div', { className: 'toolbar-group' },
          icon('shield', 16),
          el('h3', { className: 'card-title', text: t('settings.security_title') }),
          el('span', { className: `badge ${secBadgeClass}`, text: secLabel })
        ),
        el('button', {
          type: 'button',
          className: 'btn btn-sm',
          on: { click: () => loadSecurityStatus().catch((err) => showToast(formatApiError(err), 'danger')) },
        }, icon('refresh', 13), el('span', { text: t('common.refresh') }))
      ),
      el('div', { className: 'text-secondary', text: t('settings.security_checked', { count: sec.checked_count ?? 0 }) }),
      Array.isArray(sec.missing) && sec.missing.length > 0
        ? el('div', { className: 'notice notice-danger', style: { marginTop: '8px' } },
            el('span', { className: 'mono', text: t('settings.security_missing', { files: sec.missing.join(', ') }) })
          )
        : null,
      Array.isArray(sec.mismatched) && sec.mismatched.length > 0
        ? el('div', { className: 'notice notice-danger', style: { marginTop: '8px' } },
            el('span', { className: 'mono', text: t('settings.security_mismatched', { files: sec.mismatched.join(', ') }) })
          )
        : null
    )
  );
}

function renderUpdaterResult(up, info, extra, mutatingBusy, t, openConfirmModal, showToast) {
  if (!up) return null;
  if (!up.configured) {
    return el('div', { className: 'notice', style: { marginTop: '10px' } },
      el('span', { text: t('settings.updater_unconfigured') })
    );
  }
  if (!up.update_available) {
    return el('div', { className: 'notice notice-success', style: { marginTop: '10px' } },
      el('span', { text: t('settings.updater_up_to_date', { version: up.current_version || info.version }) })
    );
  }

  const isInstalled = Boolean(up.installed_mode ?? info.is_installed_mode);
  const isAdmin = Boolean(info.is_admin);

  return el('div', { className: 'notice notice-info', style: { marginTop: '10px', flexDirection: 'column', alignItems: 'stretch' } },
    el('div', { className: 'toolbar' },
      el('strong', { text: t('settings.updater_available', { latest: up.latest_version, current: up.current_version }) }),
      isInstalled
        ? (isAdmin
            ? el('span', { className: 'badge badge-warning', text: t('settings.updater_admin_blocked') })
            : el('button', {
                type: 'button',
                className: 'btn btn-primary btn-sm',
                disabled: extra.updaterApplying || mutatingBusy,
                text: extra.updaterApplying ? t('settings.updater_applying') : t('settings.updater_apply_btn'),
                on: {
                  click: () => {
                    openConfirmModal({
                      title: t('settings.updater_apply_confirm_title', { latest: up.latest_version }),
                      body: t('settings.updater_apply_confirm_body'),
                      tone: 'primary',
                      confirmText: t('settings.updater_apply_btn'),
                      onConfirm: async () => {
                        try {
                          await applyUpdate();
                        } catch (err) {
                          showToast(formatApiError(err), 'danger');
                        }
                      },
                    });
                  },
                },
              }))
        : (up.release_url
            ? el('a', {
                className: 'btn btn-primary btn-sm',
                href: up.release_url,
                target: '_blank',
                rel: 'noopener noreferrer',
              }, icon('external', 13), el('span', { text: t('settings.updater_portable_link') }))
            : null)
    ),
    up.release_notes ? el('pre', { className: 'pre-notes', text: up.release_notes }) : null
  );
}
