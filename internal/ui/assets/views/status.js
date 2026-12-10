import { el, formatBytes, formatRateMBs, buildGaugeSVG, buildSparklineSVG } from '../dom.js';
import { icon } from '../icons.js';
import { store, notify } from '../api.js';

export function renderStatusView(container, helpers) {
  const { t, navigate } = helpers;
  const st = store.status;
  const snap = st.snapshot;

  if (!snap) {
    container.appendChild(
      el('div', { className: 'card empty-state' },
        el('span', { className: 'spinner' }),
        el('div', { text: st.error || t('status.connecting') })
      )
    );
    return;
  }

  // High CPU alerts banner
  const alerts = Array.isArray(snap.process_alerts) ? snap.process_alerts : [];
  for (const al of alerts) {
    container.appendChild(
      el('div', { className: 'notice notice-danger' },
        el('div', { className: 'notice-main' },
          icon('alert', 16),
          el('span', {
            text: t('status.alert_high_cpu', {
              name: al.name || 'Process',
              pid: al.pid ?? '?',
              cpu: Number(al.cpu || 0).toFixed(1),
              threshold: Number(al.threshold || 0).toFixed(0),
            }),
          })
        )
      )
    );
  }

  if (st.error) {
    container.appendChild(
      el('div', { className: 'notice notice-warning' },
        el('div', { className: 'notice-main' },
          icon('alert', 16),
          el('span', { text: st.error })
        )
      )
    );
  }

  // Top Health & Host Summary + Quick Jumps
  const hw = snap.hardware || {};
  const hostLine = [snap.host, hw.model, hw.os_version || snap.platform].filter(Boolean).join(' · ');
  const healthCard = el('div', { className: 'card' },
    el('div', { className: 'gauge-wrap' },
      buildGaugeSVG(snap.health_score),
      el('div', { style: { flex: '1', minWidth: '0' } },
        el('div', { className: 'toolbar-group', style: { marginBottom: '4px' } },
          el('h2', { className: 'card-title', text: t('status.health') }),
          el('span', {
            className: `badge ${snap.health_score >= 85 ? 'badge-success' : snap.health_score >= 65 ? 'badge-accent' : snap.health_score >= 45 ? 'badge-warning' : 'badge-danger'}`,
            text: snap.health_score_msg || '—',
          })
        ),
        el('div', { className: 'text-secondary', text: hostLine || 'Windows' }),
        hw.cpu_model ? el('div', { className: 'text-muted', style: { fontSize: '12px', marginTop: '2px' }, text: hw.cpu_model }) : null,
        el('div', { className: 'toolbar-group', style: { marginTop: '8px' } },
          el('span', { className: 'badge', text: `${t('status.uptime')}: ${snap.uptime || '—'}` }),
          el('span', { className: 'badge', text: `${t('status.procs')}: ${snap.procs ?? '—'}` }),
          hw.total_ram ? el('span', { className: 'badge', text: `RAM: ${hw.total_ram}` }) : null
        )
      )
    )
  );

  const quickCard = el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('h3', { className: 'card-title', text: t('status.quick_actions') })
    ),
    el('div', { className: 'grid-2' },
      el('button', {
        type: 'button',
        className: 'btn btn-primary',
        on: { click: () => navigate('clean', 'dry-run') },
      }, icon('clean', 15), el('span', { text: t('status.quick_clean') })),
      el('button', {
        type: 'button',
        className: 'btn',
        on: { click: () => navigate('analyze') },
      }, icon('analyze', 15), el('span', { text: t('status.quick_analyze') })),
      el('button', {
        type: 'button',
        className: 'btn',
        on: { click: () => navigate('optimize') },
      }, icon('optimize', 15), el('span', { text: t('status.quick_optimize') })),
      el('button', {
        type: 'button',
        className: 'btn',
        on: { click: () => navigate('uninstall') },
      }, icon('uninstall', 15), el('span', { text: t('status.quick_uninstall') }))
    )
  );

  container.appendChild(el('div', { className: 'grid-2' }, healthCard, quickCard));

  // CPU & Memory cards with 60s Sparklines
  const cpu = snap.cpu || {};
  const perCore = Array.isArray(cpu.per_core) ? cpu.per_core : [];
  const cpuCard = el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', null,
        el('h3', { className: 'card-title', text: t('status.cpu') }),
        el('div', {
          className: 'card-subtitle',
          text: t('status.cores', { physical: cpu.core_count || '—', logical: cpu.logical_cpu || perCore.length || '—' }),
        })
      ),
      el('div', { className: 'stat-value', text: `${Number(cpu.usage || 0).toFixed(1)}%` })
    ),
    el('div', { className: 'sparkline-box' },
      buildSparklineSVG(st.cpuHistory, { max: 100, color: '#8B5CF6' })
    ),
    perCore.length > 0
      ? el('div', { className: 'core-grid' },
          ...perCore.slice(0, 32).map((val, idx) =>
            el('div', { className: 'core-pill', title: `Core ${idx}: ${Number(val).toFixed(0)}%`, text: `${Math.round(val)}%` })
          )
        )
      : null
  );

  const mem = snap.memory || {};
  const memPct = Number(mem.used_percent || 0);
  const memCard = el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', null,
        el('h3', { className: 'card-title', text: t('status.memory') }),
        el('div', { className: 'card-subtitle', text: `${formatBytes(mem.used)} / ${formatBytes(mem.total)}` })
      ),
      el('div', { className: 'stat-value', text: `${memPct.toFixed(1)}%` })
    ),
    el('div', { className: 'sparkline-box' },
      buildSparklineSVG(st.memHistory, { max: 100, color: '#3B82F6' })
    ),
    el('div', { className: 'toolbar-group', style: { marginTop: '10px' } },
      el('span', { className: 'badge', text: t('status.mem_avail', { size: formatBytes(mem.available) }) }),
      mem.cached > 0 ? el('span', { className: 'badge', text: t('status.mem_cached', { size: formatBytes(mem.cached) }) }) : null,
      mem.swap_total > 0 ? el('span', { className: 'badge', text: t('status.swap', { used: formatBytes(mem.swap_used), total: formatBytes(mem.swap_total) }) }) : null
    )
  );

  container.appendChild(el('div', { className: 'grid-2' }, cpuCard, memCard));

  // Disks + Disk I/O, Network + Proxy, Battery
  const disks = Array.isArray(snap.disks) ? snap.disks : [];
  const io = snap.disk_io || {};
  const diskCard = el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', null,
        el('h3', { className: 'card-title', text: t('status.disks') }),
        el('div', {
          className: 'card-subtitle',
          text: t('status.disk_io', { read: formatRateMBs(io.read_rate), write: formatRateMBs(io.write_rate) }),
        })
      )
    ),
    el('div', { style: { display: 'flex', flexDirection: 'column', gap: '10px' } },
      ...disks.map((d) => {
        const pct = Math.max(0, Math.min(100, Number(d.used_percent || 0)));
        const barTone = pct >= 93 ? 'danger' : pct >= 80 ? 'warn' : '';
        return el('div', null,
          el('div', { className: 'toolbar', style: { marginBottom: '4px' } },
            el('div', { className: 'toolbar-group' },
              el('strong', { className: 'mono', text: d.mount || d.device || 'Drive' }),
              d.fstype ? el('span', { className: 'badge', text: d.fstype }) : null,
              d.external ? el('span', { className: 'badge badge-info', text: t('status.external') }) : null
            ),
            el('span', { className: 'text-secondary', text: `${formatBytes(d.used)} / ${formatBytes(d.total)} (${pct.toFixed(0)}%)` })
          ),
          el('div', { className: 'bar-track' },
            el('div', { className: `bar-fill ${barTone}`, style: { width: `${pct.toFixed(1)}%` } })
          )
        );
      })
    ),
    el('div', { className: 'sparkline-box' },
      buildSparklineSVG(st.diskIOHistory, { color: '#F59E0B' })
    )
  );

  const nets = Array.isArray(snap.network) ? snap.network : [];
  const proxy = snap.proxy || {};
  const batteries = Array.isArray(snap.batteries) ? snap.batteries : [];

  const netCard = el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('h3', { className: 'card-title', text: t('status.network') }),
      el('span', {
        className: `badge ${proxy.enabled ? 'badge-info' : ''}`,
        text: proxy.enabled ? t('status.proxy_on', { type: proxy.type || 'HTTP', host: proxy.host || '' }) : t('status.proxy_off'),
      })
    ),
    nets.length === 0
      ? el('div', { className: 'text-muted', text: t('common.empty') })
      : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '8px' } },
          ...nets.map((n) =>
            el('div', { className: 'path-row' },
              el('div', { style: { minWidth: '0' } },
                el('div', { style: { fontWeight: '600' }, text: n.name || 'Adapter' }),
                n.ip ? el('div', { className: 'mono text-muted', text: n.ip }) : null
              ),
              el('div', { className: 'mono', text: `↓ ${formatRateMBs(n.rx_rate_mbs)}  ↑ ${formatRateMBs(n.tx_rate_mbs)}` })
            )
          )
        ),
    el('div', { className: 'sparkline-box' },
      buildSparklineSVG(st.rxHistory, {
        color: '#10B981',
        secondary: st.txHistory,
        secondaryColor: '#8B5CF6',
      })
    ),
    el('div', { className: 'card-header', style: { marginTop: '14px', marginBottom: '6px' } },
      el('h4', { className: 'card-title', text: t('status.battery') })
    ),
    batteries.length === 0
      ? el('div', { className: 'badge', text: t('status.battery_ac') })
      : el('div', { style: { display: 'flex', flexDirection: 'column', gap: '6px' } },
          ...batteries.map((b) =>
            el('div', { className: 'path-row' },
              el('div', null,
                el('strong', { text: `${Math.round(b.percent || 0)}%` }),
                ' · ',
                el('span', { text: [b.status, b.time_left, b.health].filter(Boolean).join(' · ') })
              ),
              el('span', {
                className: 'text-secondary',
                text: t('status.battery_cycles', { cycles: b.cycle_count ?? 0, cap: b.capacity ?? 100 }),
              })
            )
          )
        )
  );

  container.appendChild(el('div', { className: 'grid-2' }, diskCard, netCard));

  // Top Processes Sortable Table
  const procs = Array.isArray(snap.top_processes) ? snap.top_processes.slice() : [];
  const sortKey = st.procSort.key || 'cpu';
  const sortDir = st.procSort.dir === 'asc' ? 1 : -1;
  procs.sort((a, b) => {
    if (sortKey === 'name') {
      return String(a.name || '').localeCompare(String(b.name || '')) * sortDir;
    }
    return ((Number(a[sortKey] || 0) - Number(b[sortKey] || 0)) * sortDir);
  });

  const toggleSort = (key) => {
    if (st.procSort.key === key) {
      st.procSort.dir = st.procSort.dir === 'desc' ? 'asc' : 'desc';
    } else {
      st.procSort = { key, dir: key === 'name' ? 'asc' : 'desc' };
    }
    notify();
  };

  const sortArrow = (key) => {
    if (st.procSort.key !== key) return '';
    return st.procSort.dir === 'asc' ? ' ▲' : ' ▼';
  };

  container.appendChild(
    el('div', { className: 'card' },
      el('div', { className: 'card-header' },
        el('h3', { className: 'card-title', text: t('status.top_procs') }),
        snap.process_stale ? el('span', { className: 'badge badge-warning', text: t('status.procs_stale') }) : null
      ),
      procs.length === 0
        ? el('div', { className: 'text-muted', text: t('common.empty') })
        : el('div', { className: 'table-wrap' },
            el('table', { className: 'data-table' },
              el('thead', null,
                el('tr', null,
                  el('th', { className: 'sortable', text: `${t('status.col_name')}${sortArrow('name')}`, on: { click: () => toggleSort('name') } }),
                  el('th', { className: 'sortable text-right', text: `${t('status.col_pid')}${sortArrow('pid')}`, on: { click: () => toggleSort('pid') } }),
                  el('th', { className: 'sortable text-right', text: `${t('status.col_cpu')}${sortArrow('cpu')}`, on: { click: () => toggleSort('cpu') } }),
                  el('th', { className: 'sortable text-right', text: `${t('status.col_mem')}${sortArrow('memory')}`, on: { click: () => toggleSort('memory') } }),
                  el('th', { className: 'sortable text-right', text: `${t('status.col_mem_bytes')}${sortArrow('memory_bytes')}`, on: { click: () => toggleSort('memory_bytes') } })
                )
              ),
              el('tbody', null,
                ...procs.map((p) =>
                  el('tr', null,
                    el('td', null,
                      el('div', { style: { fontWeight: '600' }, text: p.name || '—' }),
                      p.command ? el('div', { className: 'mono text-muted truncate', title: p.command, text: p.command }) : null
                    ),
                    el('td', { className: 'mono text-right', text: String(p.pid ?? '—') }),
                    el('td', { className: 'mono text-right', text: `${Number(p.cpu || 0).toFixed(1)}%` }),
                    el('td', { className: 'mono text-right', text: `${Number(p.memory || 0).toFixed(1)}%` }),
                    el('td', { className: 'mono text-right', text: formatBytes(p.memory_bytes) })
                  )
                )
              )
            )
          )
    )
  );
}
