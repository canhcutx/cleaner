// Safe DOM & SVG construction utilities using createElement and textContent only.

export function clear(node) {
  while (node && node.firstChild) {
    node.removeChild(node.firstChild);
  }
  return node;
}

export function el(tag, attrs = null, ...children) {
  const node = document.createElement(tag);
  applyAttrs(node, attrs);
  appendChildren(node, children);
  return node;
}

export function svgEl(tag, attrs = null, ...children) {
  const node = document.createElementNS('http://www.w3.org/2000/svg', tag);
  if (attrs) {
    for (const [k, v] of Object.entries(attrs)) {
      if (v === null || v === undefined || v === false) continue;
      if (k === 'className') {
        node.setAttribute('class', String(v));
      } else {
        node.setAttribute(k, String(v));
      }
    }
  }
  appendChildren(node, children);
  return node;
}

function applyAttrs(node, attrs) {
  if (!attrs) return;
  for (const [key, val] of Object.entries(attrs)) {
    if (val === null || val === undefined) continue;
    if (key === 'className') {
      node.className = val;
    } else if (key === 'text') {
      node.textContent = String(val);
    } else if (key === 'dataset' && typeof val === 'object') {
      for (const [dk, dv] of Object.entries(val)) {
        if (dv !== undefined && dv !== null) node.dataset[dk] = String(dv);
      }
    } else if (key === 'style' && typeof val === 'object') {
      for (const [sk, sv] of Object.entries(val)) {
        if (sv !== undefined && sv !== null) node.style[sk] = String(sv);
      }
    } else if (key === 'on' && typeof val === 'object') {
      for (const [ev, fn] of Object.entries(val)) {
        if (typeof fn === 'function') node.addEventListener(ev, fn);
      }
    } else if (key === 'checked' || key === 'disabled' || key === 'selected' || key === 'readOnly' || key === 'required') {
      node[key] = Boolean(val);
    } else if (key === 'value') {
      node.value = String(val);
    } else if (key === 'htmlFor') {
      node.htmlFor = String(val);
    } else if (key === 'ariaLabel') {
      node.setAttribute('aria-label', String(val));
    } else {
      node.setAttribute(key, String(val));
    }
  }
}

function appendChildren(parent, children) {
  for (const child of children) {
    if (child === null || child === undefined || child === false) continue;
    if (Array.isArray(child)) {
      appendChildren(parent, child);
    } else if (child instanceof Node) {
      parent.appendChild(child);
    } else {
      parent.appendChild(document.createTextNode(String(child)));
    }
  }
}

export function formatBytes(bytes) {
  if (bytes === null || bytes === undefined || Number.isNaN(Number(bytes))) {
    return '—';
  }
  const num = Number(bytes);
  if (num <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  let idx = 0;
  let val = num;
  while (val >= 1024 && idx < units.length - 1) {
    val /= 1024;
    idx += 1;
  }
  return idx === 0 ? `${Math.round(val)} B` : `${val.toFixed(1)} ${units[idx]}`;
}

export function formatRateMBs(mbs) {
  const v = Number(mbs || 0);
  if (!Number.isFinite(v) || v <= 0) return '0.00 MB/s';
  if (v < 0.01) return `${(v * 1024).toFixed(1)} KB/s`;
  return `${v.toFixed(2)} MB/s`;
}

export function formatTimestamp(raw, lang = 'vi') {
  if (!raw) return '—';
  const d = new Date(raw);
  if (Number.isNaN(d.getTime())) return String(raw);
  try {
    return d.toLocaleString(lang === 'vi' ? 'vi-VN' : 'en-US', {
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
      hour12: false,
    });
  } catch {
    return d.toISOString();
  }
}

export function buildGaugeSVG(score) {
  const clamped = Math.max(0, Math.min(100, Number(score || 0)));
  const r = 46;
  const circ = 2 * Math.PI * r;
  const offset = circ * (1 - clamped / 100);
  let color = '#EF4444';
  if (clamped >= 85) color = '#10B981';
  else if (clamped >= 65) color = '#8B5CF6';
  else if (clamped >= 45) color = '#F59E0B';

  return svgEl('svg', { viewBox: '0 0 120 120', width: 108, height: 108, role: 'img', 'aria-label': `Health ${clamped}` },
    svgEl('circle', {
      cx: 60, cy: 60, r,
      fill: 'none',
      stroke: 'currentColor',
      'stroke-opacity': '0.12',
      'stroke-width': 10,
    }),
    svgEl('circle', {
      cx: 60, cy: 60, r,
      fill: 'none',
      stroke: color,
      'stroke-width': 10,
      'stroke-linecap': 'round',
      'stroke-dasharray': circ.toFixed(2),
      'stroke-dashoffset': offset.toFixed(2),
      transform: 'rotate(-90 60 60)',
    }),
    svgEl('text', {
      x: 60, y: 58,
      'text-anchor': 'middle',
      'dominant-baseline': 'central',
      fill: 'currentColor',
      'font-size': '26',
      'font-weight': '700',
    }, String(Math.round(clamped))),
    svgEl('text', {
      x: 60, y: 80,
      'text-anchor': 'middle',
      fill: '#9CA3AF',
      'font-size': '10.5',
    }, '/ 100')
  );
}

let sparkUid = 0;

export function buildSparklineSVG(series, opts = {}) {
  const values = Array.isArray(series) && series.length > 0 ? series.slice(-60) : [0, 0];
  const width = 240;
  const height = 56;
  const pad = 4;
  const maxVal = opts.max !== undefined ? Math.max(opts.max, 0.05) : Math.max(0.05, ...values);
  const color = opts.color || '#8B5CF6';
  const secondary = Array.isArray(opts.secondary) && opts.secondary.length > 0 ? opts.secondary.slice(-60) : null;
  const effectiveMax = secondary ? Math.max(maxVal, ...secondary) : maxVal;

  const toPoints = (arr) => {
    const count = Math.max(arr.length, 2);
    const padded = arr.length === 1 ? [arr[0], arr[0]] : arr;
    return padded.map((v, idx) => {
      const x = pad + (idx / (count - 1)) * (width - pad * 2);
      const ratio = Math.max(0, Math.min(1, Number(v || 0) / effectiveMax));
      const y = height - pad - ratio * (height - pad * 2);
      return [Number(x.toFixed(1)), Number(y.toFixed(1))];
    });
  };

  sparkUid += 1;
  const gradId = `sp-grad-${sparkUid}`;
  const pts = toPoints(values);
  const polyStr = pts.map(([x, y]) => `${x},${y}`).join(' ');
  const areaStr = `${pts[0][0]},${height - pad} ${polyStr} ${pts[pts.length - 1][0]},${height - pad}`;
  const last = pts[pts.length - 1];

  const children = [
    svgEl('defs', null,
      svgEl('linearGradient', { id: gradId, x1: '0', y1: '0', x2: '0', y2: '1' },
        svgEl('stop', { offset: '0%', 'stop-color': color, 'stop-opacity': '0.35' }),
        svgEl('stop', { offset: '100%', 'stop-color': color, 'stop-opacity': '0.02' })
      )
    ),
    svgEl('line', { x1: pad, y1: height * 0.5, x2: width - pad, y2: height * 0.5, stroke: 'currentColor', 'stroke-opacity': '0.08', 'stroke-dasharray': '3 3' }),
    svgEl('polygon', { points: areaStr, fill: `url(#${gradId})` }),
    svgEl('polyline', { points: polyStr, fill: 'none', stroke: color, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }),
    svgEl('circle', { cx: last[0], cy: last[1], r: 3, fill: color }),
  ];

  if (secondary) {
    const secPts = toPoints(secondary);
    const secStr = secPts.map(([x, y]) => `${x},${y}`).join(' ');
    const secColor = opts.secondaryColor || '#10B981';
    children.push(
      svgEl('polyline', { points: secStr, fill: 'none', stroke: secColor, 'stroke-width': 1.6, 'stroke-dasharray': '3 2', 'stroke-linejoin': 'round' })
    );
  }

  return svgEl('svg', { className: 'sparkline-svg', viewBox: `0 0 ${width} ${height}`, preserveAspectRatio: 'none' }, ...children);
}

// Client-side reflection of Mole whitelist rules for immediate UI feedback.
export function isPathInWhitelist(targetPath, entries) {
  if (!targetPath || !Array.isArray(entries) || entries.length === 0) return false;
  const normTarget = normalizeWinPath(targetPath);
  if (!normTarget) return false;

  for (const raw of entries) {
    const trimmed = String(raw || '').trim();
    if (!trimmed || trimmed.startsWith('#')) continue;
    const rule = normalizeWinPath(trimmed);
    if (!rule) continue;

    if (rule.includes('*') || rule.includes('?')) {
      const rx = wildcardToRegex(rule);
      if (rx.test(normTarget)) return true;
      let cur = normTarget;
      while (true) {
        const next = parentWinPath(cur);
        if (!next || next === cur) break;
        if (rx.test(next)) return true;
        cur = next;
      }
      const prefixIdx = Math.min(
        rule.includes('*') ? rule.indexOf('*') : Infinity,
        rule.includes('?') ? rule.indexOf('?') : Infinity
      );
      const prefix = rule.slice(0, prefixIdx);
      const lastSep = prefix.lastIndexOf('\\');
      if (lastSep > 0) {
        const litDir = normalizeWinPath(prefix.slice(0, lastSep));
        if (litDir && isEqualOrAncestor(normTarget, litDir)) return true;
      }
    } else {
      if (normTarget === rule) return true;
      if (isEqualOrAncestor(rule, normTarget)) return true;
      if (isEqualOrAncestor(normTarget, rule)) return true;
    }
  }
  return false;
}

function normalizeWinPath(p) {
  let s = String(p || '').trim().replace(/\//g, '\\').toLowerCase();
  if (!s) return '';
  if (s.length === 2 && s[1] === ':') s += '\\';
  while (s.length > 3 && s.endsWith('\\')) s = s.slice(0, -1);
  return s;
}

function parentWinPath(p) {
  const idx = p.lastIndexOf('\\');
  if (idx <= 0) return '';
  if (idx === 2 && p[1] === ':') return p.slice(0, 3);
  return p.slice(0, idx);
}

function isEqualOrAncestor(ancestor, child) {
  if (ancestor === child) return true;
  if (ancestor.endsWith('\\')) return child.startsWith(ancestor);
  return child.startsWith(`${ancestor}\\`);
}

function wildcardToRegex(pattern) {
  let out = '^';
  for (const ch of pattern) {
    if (ch === '*') out += '.*';
    else if (ch === '?') out += '.';
    else out += ch.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  }
  out += '$';
  return new RegExp(out, 'i');
}

export function jobStateBadgeClass(state) {
  switch (state) {
    case 'completed': return 'badge-success';
    case 'running': return 'badge-accent';
    case 'failed': return 'badge-danger';
    case 'cancelled':
    case 'cancelled_remaining': return 'badge-warning';
    default: return '';
  }
}

export function buildJobProgressCard(job, logs, t, onCancel) {
  if (!job && (!logs || logs.length === 0)) return null;
  const state = job?.state || 'completed';
  const isRunning = state === 'running';
  const badgeText = job?.cancel_requested && isRunning
    ? t('job.banner.cancelling')
    : t(`common.${state}`);

  return el('div', { className: 'card' },
    el('div', { className: 'card-header' },
      el('div', { className: 'toolbar-group' },
        isRunning ? el('span', { className: 'spinner' }) : null,
        el('h3', { className: 'card-title', text: t('common.logs') }),
        el('span', { className: `badge ${jobStateBadgeClass(state)}`, text: badgeText })
      ),
      isRunning && typeof onCancel === 'function'
        ? el('button', {
            type: 'button',
            className: 'btn btn-danger btn-sm',
            disabled: Boolean(job?.cancel_requested),
            text: job?.cancel_requested ? t('job.banner.cancelling') : t('common.cancel'),
            on: { click: () => onCancel(job.id) },
          })
        : null
    ),
    job?.error
      ? el('div', { className: 'notice notice-danger', style: { marginBottom: '10px' } },
          el('span', { text: job.error })
        )
      : null,
    el('div', {
      className: 'log-box',
      dataset: {
        logKey: job?.id || 'log',
        logCount: String((logs || []).length),
      },
    },
      ...(logs || []).map((ev) => {
        const ts = ev.timestamp ? formatTimestamp(ev.timestamp, 'en').split(', ').pop() : '';
        return el('div', { className: 'log-line' },
          ts ? el('span', { className: 'log-time', text: `[${ts}]` }) : null,
          el('span', { className: 'badge', text: ev.type || 'info' }),
          el('span', { text: ev.message || '' })
        );
      })
    )
  );
}

