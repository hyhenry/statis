// Dashboard widgets.
//
// Each .widget element on the dashboard carries its type in data-type and
// its settings, as JSON, in data-config. WIDGETS maps every type to the
// function that sets it up; that function fills the widget's .widget-content
// and, for live widgets, keeps it fresh with pollJSON.

const WIDGETS = {
    'header': initHeaderWidget,
    'clock': initClockWidget,
    'iframe': initIframeWidget,
    'system-stats': initSystemStatsWidget,
    'uptime-kuma': initUptimeKumaWidget,
    'rss': initRSSWidget,
    'truenas-scale': initTrueNASWidget,
    'unraid': initUnraidWidget,
};

document.addEventListener('DOMContentLoaded', () => {
    document.querySelectorAll('.widget').forEach(initWidget);
});

function initWidget(widgetEl) {
    const type = widgetEl.dataset.type;
    const init = WIDGETS[type];
    if (!init) {
        console.warn('Unknown widget type:', type);
        return;
    }
    init(widgetEl, readWidgetConfig(widgetEl), widgetEl.querySelector('.widget-content'));
}

function readWidgetConfig(widgetEl) {
    try {
        const config = JSON.parse(widgetEl.dataset.config || '{}');
        return config && typeof config === 'object' && !Array.isArray(config) ? config : {};
    } catch (err) {
        console.error(`Failed to parse config for ${widgetEl.dataset.type} widget:`, err);
        return {};
    }
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

function renderWidgetError(message, detail = '') {
    const detailHtml = detail ? `<br><small class="widget-error-url">${escapeHtml(detail)}</small>` : '';
    return `<p class="widget-error">${escapeHtml(message)}${detailHtml}</p>`;
}

function renderWidgetInfo(message) {
    return `<p class="widget-error-muted">${escapeHtml(message)}</p>`;
}

function isTrue(value) {
    return value === true || value === 'true';
}

function clampPercent(value) {
    return Math.max(0, Math.min(100, value || 0));
}

function renderBar(percent, fillClass = 'stat-fill-ram') {
    return `<div class="stat-bar"><div class="stat-fill ${fillClass}" style="width: ${clampPercent(percent).toFixed(1)}%"></div></div>`;
}

// Status severity for header dots: down beats pending beats up.
function worseStatus(a, b) {
    const rank = { up: 0, pending: 1, down: 2 };
    return rank[b] > rank[a] ? b : a;
}

/**
 * Fetch url now and then every intervalMs, passing the parsed JSON to
 * onData or the failure to onError (err.status holds the HTTP status, if
 * any). Polling pauses while the tab is hidden and catches up as soon as it
 * is shown again. Returns a function that stops polling.
 */
function pollJSON(url, intervalMs, { onData, onError }) {
    let timer = null;
    let lastRun = 0;
    let stopped = false;

    async function run() {
        lastRun = Date.now();
        try {
            const response = await fetch(url);
            if (!response.ok) {
                const err = new Error(`HTTP ${response.status}`);
                err.status = response.status;
                throw err;
            }
            onData(await response.json());
        } catch (err) {
            onError(err);
        }
    }

    function scheduleNext() {
        clearTimeout(timer);
        if (stopped || document.hidden) return;
        const wait = Math.max(0, lastRun + intervalMs - Date.now());
        timer = setTimeout(() => run().then(scheduleNext), wait);
    }

    document.addEventListener('visibilitychange', scheduleNext);
    run().then(scheduleNext);

    return function stop() {
        stopped = true;
        clearTimeout(timer);
        document.removeEventListener('visibilitychange', scheduleNext);
    };
}

// Moves the widget's title into a .widget-header row and returns that row.
function ensureWidgetHeader(widgetEl) {
    const titleEl = widgetEl.querySelector('.widget-title');
    if (!titleEl) return null;
    if (titleEl.parentElement.classList.contains('widget-header')) return titleEl.parentElement;

    const header = document.createElement('div');
    header.className = 'widget-header';
    titleEl.before(header);
    header.appendChild(titleEl);
    return header;
}

// Adds an overall-status slot and a collapse button to the widget header.
// The status shows while the widget is collapsed (see setOverallStatus).
function makeCollapsible(widgetEl, config) {
    const header = ensureWidgetHeader(widgetEl);
    if (!header || header.querySelector('.widget-toggle')) return;

    const status = document.createElement('div');
    status.className = 'overall-status';

    const toggle = document.createElement('button');
    toggle.className = 'widget-toggle';
    toggle.textContent = '▼';
    toggle.setAttribute('aria-label', 'Toggle widget');
    toggle.addEventListener('click', () => {
        const collapsed = widgetEl.classList.toggle('collapsed');
        toggle.classList.toggle('collapsed', collapsed);
        toggle.setAttribute('aria-expanded', String(!collapsed));
    });

    const collapsed = isTrue(config.collapsed);
    widgetEl.classList.toggle('collapsed', collapsed);
    toggle.classList.toggle('collapsed', collapsed);
    toggle.setAttribute('aria-expanded', String(!collapsed));

    header.append(status, toggle);
}

function setOverallStatus(widgetEl, status, text = '') {
    const slot = widgetEl.querySelector('.overall-status');
    if (!slot) return;
    slot.innerHTML = `<div class="overall-status-indicator status-${status}"></div>`
        + (text ? `<div class="overall-status-text">${escapeHtml(text)}</div>` : '');
}

// ---------------------------------------------------------------------------
// Header, clock, iframe
// ---------------------------------------------------------------------------

function initHeaderWidget(widgetEl, config) {
    const title = widgetEl.querySelector('.widget-title')?.textContent.trim() || config.title || 'Section';
    widgetEl.innerHTML = `<h4 class="section-title">${escapeHtml(title)}</h4>`;
}

function initClockWidget(widgetEl, config, contentEl) {
    const timeZone = config.timezone && config.timezone !== 'local' ? config.timezone : undefined;
    let timeFormat, dateFormat;
    try {
        timeFormat = new Intl.DateTimeFormat('en-US', {
            hour: '2-digit', minute: '2-digit', second: '2-digit',
            hour12: config.format === '12h', timeZone,
        });
        dateFormat = new Intl.DateTimeFormat('en-US', {
            weekday: 'long', year: 'numeric', month: 'long', day: 'numeric', timeZone,
        });
    } catch (err) {
        contentEl.innerHTML = renderWidgetError('Unknown timezone', config.timezone);
        return;
    }

    contentEl.innerHTML = '<div class="clock-display"><div class="clock-time"></div><div class="clock-date"></div></div>';
    const timeEl = contentEl.querySelector('.clock-time');
    const dateEl = contentEl.querySelector('.clock-date');

    function tick() {
        const now = new Date();
        timeEl.textContent = timeFormat.format(now);
        dateEl.textContent = dateFormat.format(now);
        setTimeout(tick, 1000 - now.getMilliseconds()); // land on the next second
    }
    tick();
}

function initIframeWidget(widgetEl, config, contentEl) {
    if (!config.url) {
        contentEl.innerHTML = renderWidgetError('Widget not configured. Set url in config.');
        return;
    }
    // A number means pixels; anything that isn't a plain CSS length is ignored.
    const height = /^\d+(\.\d+)?$/.test(config.height || '') ? `${config.height}px`
        : /^\d+(\.\d+)?(px|rem|em|vh|%)$/.test(config.height || '') ? config.height
        : '200px';

    const frame = document.createElement('iframe');
    frame.src = config.url;
    frame.loading = 'lazy';
    frame.style.cssText = `width: 100%; height: ${height}; border: none; border-radius: 4px;`;
    contentEl.replaceChildren(frame);
}

// ---------------------------------------------------------------------------
// System stats (the machine Statis runs on)
// ---------------------------------------------------------------------------

function initSystemStatsWidget(widgetEl, config, contentEl) {
    const seconds = parseInt(config.refresh || config.interval, 10);
    const intervalMs = seconds > 0 ? seconds * 1000 : 5000;

    const stop = pollJSON('/api/widget/system-stats', intervalMs, {
        onData: (data) => { contentEl.innerHTML = renderSystemStats(data); },
        onError: (err) => {
            if (err.status === 501) {
                contentEl.innerHTML = renderWidgetInfo('System stats are available on Linux only.');
                stop();
            } else {
                contentEl.innerHTML = renderWidgetError('Unable to load system stats');
            }
        },
    });
}

function renderSystemStats(data) {
    const cpu = clampPercent(data?.cpu?.usage_percent);
    const memory = data?.memory || {};
    const memPercent = clampPercent(memory.used_percent);
    return `
        <div class="system-stats">
            <div class="stat-row">
                <div class="stat-label">CPU</div>
                <div class="stat-value">${cpu.toFixed(1)}%</div>
            </div>
            ${renderBar(cpu, 'stat-fill-cpu')}
            <div class="stat-row">
                <div class="stat-label">RAM</div>
                <div class="stat-value">${formatBytes(memory.used_bytes)} / ${formatBytes(memory.total_bytes)}</div>
            </div>
            ${renderBar(memPercent)}
            <div class="stat-sub">${memPercent.toFixed(1)}% used</div>
        </div>`;
}

// ---------------------------------------------------------------------------
// Uptime Kuma
// ---------------------------------------------------------------------------

function initUptimeKumaWidget(widgetEl, config, contentEl) {
    if (!config.url || !config.slug) {
        contentEl.innerHTML = renderWidgetError('Widget not configured. Set url and slug in config.');
        return;
    }
    makeCollapsible(widgetEl, config);

    const params = new URLSearchParams({ url: config.url, slug: config.slug });
    pollJSON(`/api/widget/uptime-kuma?${params}`, 60000, {
        onData: (data) => renderUptimeKuma(widgetEl, contentEl, data),
        onError: () => {
            contentEl.innerHTML = renderWidgetError('Unable to connect to Uptime Kuma', config.url);
            setOverallStatus(widgetEl, 'down');
        },
    });
}

// Uptime Kuma heartbeat status: 1 up, 0 down, anything else pending.
function kumaStatus(value) {
    if (value === 1 || value === true) return 'up';
    if (value === 0 || value === false) return 'down';
    return 'pending';
}

function renderUptimeKuma(widgetEl, contentEl, data) {
    if (!data?.publicGroupList) {
        contentEl.innerHTML = renderWidgetInfo('No status data available');
        return;
    }

    const counts = { up: 0, down: 0, pending: 0 };
    const rows = [];
    for (const group of data.publicGroupList) {
        for (const monitor of group.monitorList || []) {
            const heartbeats = data.heartbeatList?.[monitor.id] || [];
            const status = kumaStatus(heartbeats[heartbeats.length - 1]?.status);
            const uptime = data.uptimeList?.[`${monitor.id}_24`];
            counts[status]++;
            rows.push(`
                <li class="status-item">
                    <span class="status-indicator status-${status}"></span>
                    <span class="status-name">${escapeHtml(monitor.name)}</span>
                    <span class="status-uptime">${uptime !== undefined ? `${(uptime * 100).toFixed(1)}%` : '-'}</span>
                </li>`);
        }
    }

    const overall = counts.down ? 'down' : counts.pending ? 'pending' : 'up';
    const summary = [`${counts.up} up`];
    if (counts.down) summary.push(`${counts.down} down`);
    if (counts.pending) summary.push(`${counts.pending} pending`);
    setOverallStatus(widgetEl, overall, summary.join(', '));

    contentEl.innerHTML = `<ul class="status-list">${rows.join('')}</ul>`;
}

// ---------------------------------------------------------------------------
// RSS
// ---------------------------------------------------------------------------

function initRSSWidget(widgetEl, config, contentEl) {
    ensureWidgetHeader(widgetEl);
    if (!config.url) {
        contentEl.innerHTML = renderWidgetError('Widget not configured. Set url in config.');
        return;
    }

    const perPage = parseInt(config.items_per_page, 10) || 3;
    const refreshSeconds = parseInt(config.refresh, 10) || 300;
    let items = [];
    let page = 0;

    function render() {
        if (items.length === 0) {
            contentEl.innerHTML = '<p class="rss-empty">No articles found</p>';
            return;
        }
        const pages = Math.ceil(items.length / perPage);
        const pageItems = items.slice(page * perPage, (page + 1) * perPage);
        const pager = pages > 1 ? `
            <div class="rss-pagination">
                <button class="rss-nav-btn" data-step="-1" ${page === 0 ? 'disabled' : ''} aria-label="Previous page">&#9664;</button>
                <span class="rss-page-info">${page + 1} / ${pages}</span>
                <button class="rss-nav-btn" data-step="1" ${page >= pages - 1 ? 'disabled' : ''} aria-label="Next page">&#9654;</button>
            </div>` : '';
        contentEl.innerHTML = `<div class="rss-items">${pageItems.map(renderRSSItem).join('')}</div>${pager}`;
    }

    // Set up once; the content is re-rendered on every page change and refresh.
    contentEl.addEventListener('click', (e) => {
        const step = Number(e.target.closest('.rss-nav-btn')?.dataset.step);
        if (!step) return;
        page = Math.min(Math.max(page + step, 0), Math.ceil(items.length / perPage) - 1);
        render();
    });
    contentEl.addEventListener('error', (e) => {
        if (e.target.tagName === 'IMG') e.target.closest('.rss-thumb')?.remove();
    }, true); // image errors don't bubble, so listen while capturing

    pollJSON(`/api/widget/rss?${new URLSearchParams({ url: config.url })}`, refreshSeconds * 1000, {
        onData: (data) => {
            items = data.items || [];
            page = 0;
            render();
        },
        onError: () => {
            contentEl.innerHTML = renderWidgetError('Unable to load RSS feed', config.url);
        },
    });
}

function renderRSSItem(item) {
    const date = formatShortDate(item.pub_date);
    // Feeds come from other sites: only follow web links.
    const link = /^https?:\/\//i.test(item.link || '') ? item.link : '#';
    const thumb = item.image
        ? `<div class="rss-thumb"><img src="${escapeHtml(item.image)}" alt="" loading="lazy"></div>`
        : '';
    return `
        <div class="rss-item">
            ${thumb}
            <div class="rss-body">
                <a href="${escapeHtml(link)}" target="_blank" rel="noopener noreferrer" class="rss-title">${escapeHtml(item.title)}</a>
                <p class="rss-description">${escapeHtml(truncateText(item.description, 120))}</p>
                ${date ? `<span class="rss-date">${date}</span>` : ''}
            </div>
        </div>`;
}

function formatShortDate(value) {
    const date = value ? new Date(value) : null;
    if (!date || isNaN(date.getTime())) return '';
    return date.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
}

function truncateText(text, maxLength) {
    if (!text) return '';
    return text.length <= maxLength ? text : text.substring(0, maxLength).trim() + '...';
}

// ---------------------------------------------------------------------------
// NAS widgets (TrueNAS SCALE, Unraid): shared pieces
//
// Both fetch a set of optional sections from their proxy, render each as a
// .nas-section, and fold every section's health into the header dot.
// ---------------------------------------------------------------------------

/**
 * Sets up a NAS widget: header, polling and rendering. sections is a list
 * of [name, render] pairs in display order; render(data) returns
 * { html, status } for the section's data, and a section whose request
 * failed ("<name>_error" in the response) shows the error instead.
 */
function initNASWidget(widgetEl, config, contentEl, { endpoint, label, sections, failedStatus = {} }) {
    if (!config.url || !config.api_key) {
        contentEl.innerHTML = renderWidgetError('Widget not configured. Set url and api_key in config.');
        return;
    }
    makeCollapsible(widgetEl, config);
    attachDiskToggles(widgetEl, contentEl);

    const params = new URLSearchParams({ url: config.url, api_key: config.api_key });
    for (const [name] of sections) {
        const value = config[`show_${name}`];
        if (value !== undefined) params.set(`show_${name}`, String(value));
    }

    pollJSON(`${endpoint}?${params}`, 60000, {
        onData: (data) => {
            let overall = 'up';
            const parts = [];
            for (const [name, render] of sections) {
                if (data[name]) {
                    const { html, status } = render(data[name], widgetEl);
                    parts.push(html);
                    overall = worseStatus(overall, status);
                } else if (data[`${name}_error`]) {
                    parts.push(renderNASSectionError(name, data[`${name}_error`]));
                    overall = worseStatus(overall, failedStatus[name] || 'up');
                }
            }
            setOverallStatus(widgetEl, overall, data.system?.hostname || '');
            contentEl.innerHTML = parts.length ? parts.join('') : renderWidgetInfo('No sections enabled.');
        },
        onError: () => {
            contentEl.innerHTML = renderWidgetError(`Unable to connect to ${label}`, config.url);
            setOverallStatus(widgetEl, 'down');
        },
    });
}

function renderNASSection(title, body) {
    return `
        <div class="nas-section">
            <h5 class="nas-section-title">${escapeHtml(title)}</h5>
            ${body}
        </div>`;
}

function renderNASSectionError(name, message) {
    const title = { vms: 'VMs' }[name] || name.charAt(0).toUpperCase() + name.slice(1);
    return renderNASSection(title, renderWidgetError(`Failed to load ${title.toLowerCase()}`, message));
}

// A name/value list (hostname, version, ...). Rows with a null value are skipped.
function renderKeyValues(rows) {
    const items = rows
        .filter(([, value]) => value !== null && value !== undefined)
        .map(([key, valueHtml]) => `<dt>${escapeHtml(key)}</dt><dd>${valueHtml}</dd>`);
    return `<dl class="nas-kv">${items.join('')}</dl>`;
}

function temperatureClass(celsius) {
    if (celsius >= 55) return 'nas-temp-danger';
    if (celsius >= 45) return 'nas-temp-warn';
    return '';
}

/**
 * A disk row that expands to show detailHtml when clicked. id must be unique
 * within the widget; it keeps the row open across refreshes.
 */
function renderDiskItem(widgetEl, { id, name, nameBadge = '', middle = '', size, temp, tempClass = '', detailHtml }) {
    const expanded = widgetEl._expandedDisks?.has(id) ? ' expanded' : '';
    return `
        <div class="nas-disk-item${expanded}" data-disk="${escapeHtml(id)}">
            <div class="nas-disk-summary">
                <span class="nas-disk-toggle">&#9654;</span>
                <span class="nas-disk-name">${nameBadge}${escapeHtml(name)}</span>
                <span class="nas-disk-model">${middle}</span>
                <span class="nas-disk-size">${escapeHtml(size)}</span>
                <span class="nas-disk-temp ${tempClass}">${escapeHtml(temp)}</span>
            </div>
            <div class="nas-disk-detail">${detailHtml}</div>
        </div>`;
}

// Expanding/collapsing disk rows. Listens once on the content element; the
// open rows are remembered on the widget so they survive re-rendering.
function attachDiskToggles(widgetEl, contentEl) {
    widgetEl._expandedDisks = new Set();
    contentEl.addEventListener('click', (e) => {
        const item = e.target.closest('.nas-disk-summary')?.parentElement;
        if (!item) return;
        const open = item.classList.toggle('expanded');
        if (open) widgetEl._expandedDisks.add(item.dataset.disk);
        else widgetEl._expandedDisks.delete(item.dataset.disk);
    });
}

function formatRelativeTime(date) {
    const days = Math.floor((Date.now() - date.getTime()) / 86400000);
    if (days < 1) return 'today';
    if (days === 1) return 'yesterday';
    if (days < 30) return `${days} days ago`;
    const months = Math.floor(days / 30);
    if (months < 12) return `${months} month${months > 1 ? 's' : ''} ago`;
    return date.toLocaleDateString();
}

// ---------------------------------------------------------------------------
// TrueNAS SCALE
// ---------------------------------------------------------------------------

function initTrueNASWidget(widgetEl, config, contentEl) {
    initNASWidget(widgetEl, config, contentEl, {
        endpoint: '/api/widget/truenas-scale',
        label: 'TrueNAS',
        sections: [
            ['system', (sys) => ({ html: renderTrueNASSystem(sys), status: 'up' })],
            ['pools', renderTrueNASPools],
            ['disks', (disks, el) => ({ html: renderTrueNASDisks(disks, el), status: 'up' })],
            ['backups', renderTrueNASBackups],
        ],
        failedStatus: { pools: 'down' },
    });
}

function renderTrueNASSystem(sys) {
    return renderNASSection('System', renderKeyValues([
        ['Hostname', escapeHtml(sys.hostname || '-')],
        ['Version', escapeHtml(sys.version || '-')],
        ['Uptime', escapeHtml(formatUptime(sys.uptime_seconds))],
        ['CPU', escapeHtml(sys.cpu_model || '-') + (sys.cpu_cores ? ` (${sys.cpu_cores} cores)` : '')],
        ['Memory', escapeHtml(formatBytes(sys.memory_bytes))],
    ]));
}

function renderTrueNASPools(pools) {
    let status = 'up';
    const rows = pools.map((p) => {
        const vdevErrors = (p.read_errors || 0) + (p.write_errors || 0) + (p.checksum_errors || 0);
        const hasErrors = vdevErrors > 0 || (p.scan_errors || 0) > 0;
        const healthy = p.healthy && (!p.status || /online/i.test(p.status)) && !hasErrors;
        if (!healthy) status = 'down';

        const warnings = [];
        if (p.status_detail) warnings.push(escapeHtml(p.status_detail));
        if (vdevErrors > 0) warnings.push(`ZFS errors: ${p.read_errors} read, ${p.write_errors} write, ${p.checksum_errors} checksum`);
        if (p.scan_errors > 0) warnings.push(`Last ${escapeHtml((p.scan_function || 'scan').toLowerCase())}: ${p.scan_errors} errors`);

        return renderCapacityRow({
            healthy,
            name: p.name,
            state: p.status || (healthy ? 'ONLINE' : 'UNKNOWN'),
            used: p.allocated_bytes,
            total: p.size_bytes,
            percent: p.used_percent,
            notes: warnings.map((w) => `<div class="nas-pool-warn">${w}</div>`).join('') + renderScanInfo(p),
        });
    });
    return { html: renderNASSection('Pools', pools.length ? rows.join('') : renderWidgetInfo('No pools found.')), status };
}

// A storage row: status dot, name and state, a usage bar, then notes.
function renderCapacityRow({ healthy, name, state, used, total, percent, notes = '' }) {
    const usage = total
        ? `${renderBar(percent)}<div class="nas-pool-meta">${escapeHtml(formatBytes(used))} / ${escapeHtml(formatBytes(total))} (${clampPercent(percent).toFixed(1)}%)</div>`
        : '';
    return `
        <div class="nas-pool-row">
            <div class="nas-pool-head">
                <span class="status-indicator ${healthy ? 'status-up' : 'status-down'}"></span>
                <span class="nas-pool-name">${escapeHtml(name)}</span>
                <span class="nas-pool-status">${escapeHtml(state)}</span>
            </div>
            ${usage}
            ${notes}
        </div>`;
}

function renderScanInfo(p) {
    const fn = escapeHtml((p.scan_function || 'scan').toLowerCase());
    if ((p.scan_state || '').toLowerCase() === 'scanning') {
        return `<div class="nas-pool-scan">${fn} in progress — ${(p.scan_percent || 0).toFixed(1)}%</div>`;
    }
    if (p.scan_end_time) {
        return `<div class="nas-pool-scan">Last ${fn}: ${escapeHtml(formatRelativeTime(new Date(p.scan_end_time * 1000)))}</div>`;
    }
    return '';
}

function renderTrueNASDisks(disks, widgetEl) {
    const items = disks.map((d) => {
        const type = d.rotation_rate
            ? `${escapeHtml(d.type || 'HDD')} · ${d.rotation_rate.toLocaleString()} RPM`
            : escapeHtml(d.type || '-');
        let detail = renderKeyValues([
            ['Serial', d.serial ? escapeHtml(d.serial) : null],
            ['Bus', d.bus ? escapeHtml(d.bus) : null],
            ['Type', type],
        ]);

        if (d.temp_min != null || d.temp_avg != null || d.temp_max != null) {
            const fmt = (v) => (v != null ? `${Math.round(v)}°C` : '—');
            detail += `
                <div class="nas-detail-label">7-day temperature</div>
                <div class="nas-temp-history">
                    <div class="nas-temp-stat"><span class="nas-temp-stat-label">min</span><span>${fmt(d.temp_min)}</span></div>
                    <div class="nas-temp-stat"><span class="nas-temp-stat-label">avg</span><span>${fmt(d.temp_avg)}</span></div>
                    <div class="nas-temp-stat"><span class="nas-temp-stat-label">max</span><span class="${temperatureClass(d.temp_max)}">${fmt(d.temp_max)}</span></div>
                </div>`;
        }
        for (const alert of d.temp_alerts || []) {
            detail += `<div class="nas-disk-alert-item level-${escapeHtml((alert.level || '').toLowerCase())}">⚠ ${escapeHtml(alert.text)}</div>`;
        }

        return renderDiskItem(widgetEl, {
            id: d.name,
            name: d.name,
            middle: escapeHtml(d.model || ''),
            size: formatBytes(d.size_bytes),
            temp: d.temperature ? `${d.temperature}°C` : '-',
            tempClass: temperatureClass(d.temperature),
            detailHtml: detail,
        });
    });
    return renderNASSection(`Disks (${disks.length})`,
        `<div class="nas-disk-list">${disks.length ? items.join('') : renderWidgetInfo('No disks found.')}</div>`);
}

function renderTrueNASBackups(backups) {
    let status = 'up';
    const rows = backups.map((b) => {
        const state = (b.state || 'NEVER').toUpperCase();
        const stateLabel = state === 'NEVER' ? 'never run' : state.toLowerCase();
        let dot = 'status-pending';
        if (state === 'SUCCESS') dot = 'status-up';
        if (state === 'FAILED') {
            dot = 'status-down';
            status = 'down';
        }

        let sub = stateLabel;
        if (state === 'RUNNING') sub = `running — ${(b.progress_percent || 0).toFixed(0)}%`;
        else if (b.last_run_unix) sub = `${stateLabel} · ${escapeHtml(formatRelativeTime(new Date(b.last_run_unix * 1000)))}`;
        if (b.direction) sub += ` · ${escapeHtml(b.direction.toLowerCase())}`;

        const error = state === 'FAILED' && b.error
            ? `<div class="nas-backup-error" title="${escapeHtml(b.error)}">${escapeHtml(truncateText(b.error, 120))}</div>`
            : '';
        const disabled = b.enabled ? '' : ' <span class="nas-backup-disabled">(disabled)</span>';

        return `
            <div class="nas-backup-row">
                <span class="status-indicator ${dot}"></span>
                <div class="nas-backup-main">
                    <div class="nas-backup-title">
                        <span class="nas-badge">${b.kind === 'cloudsync' ? 'Cloud' : 'Rsync'}</span>
                        <span class="nas-backup-name">${escapeHtml(b.description || '(unnamed)')}${disabled}</span>
                    </div>
                    <div class="nas-backup-sub">${sub}</div>
                    ${error}
                </div>
            </div>`;
    });
    return {
        html: renderNASSection(`Backups (${backups.length})`, backups.length ? rows.join('') : renderWidgetInfo('No backup tasks configured.')),
        status,
    };
}

// ---------------------------------------------------------------------------
// Unraid
// ---------------------------------------------------------------------------

function initUnraidWidget(widgetEl, config, contentEl) {
    initNASWidget(widgetEl, config, contentEl, {
        endpoint: '/api/widget/unraid',
        label: 'Unraid',
        sections: [
            ['system', renderUnraidSystem],
            ['array', renderUnraidArray],
            ['disks', renderUnraidDisks],
            ['docker', (docker) => renderRunningList('Docker', docker.containers, docker.running, 'containers')],
            ['vms', (vms) => renderRunningList('VMs', vms.domains, vms.running, 'VMs')],
        ],
        failedStatus: { array: 'down' },
    });
}

function renderUnraidSystem(sys) {
    let status = 'up';
    let notice = '';
    const unread = sys.notifications;
    if (unread && (unread.alert || unread.warning)) {
        const plural = (n, word) => `${n} ${word}${n > 1 ? 's' : ''}`;
        const parts = [];
        if (unread.alert) parts.push(plural(unread.alert, 'alert'));
        if (unread.warning) parts.push(plural(unread.warning, 'warning'));
        // Unread warnings are worth a look; unread alerts are a problem.
        notice = `<div class="${unread.alert ? 'nas-pool-warn' : 'nas-notice'}">${escapeHtml(parts.join(', '))} unread in Unraid notifications</div>`;
        status = 'pending';
    }

    let cpu = escapeHtml(sys.cpu_model || '-');
    if (sys.cpu_model && sys.cpu_cores) {
        cpu += ` (${sys.cpu_cores} cores${sys.cpu_threads ? ` / ${sys.cpu_threads} threads` : ''})`;
    }
    let memory = sys.memory_total_bytes ? escapeHtml(formatBytes(sys.memory_total_bytes)) : '-';
    if (sys.memory_total_bytes && sys.memory_used_percent != null) {
        memory += ` · ${sys.memory_used_percent.toFixed(0)}% used`;
    }

    const html = renderNASSection('System', renderKeyValues([
        ['Hostname', escapeHtml(sys.hostname || '-')],
        ['Version', escapeHtml(sys.version ? `Unraid ${sys.version}` : '-')],
        ['Uptime', escapeHtml(formatUptime(sys.uptime_seconds))],
        ['CPU', cpu],
        ['Memory', memory],
    ]) + notice);
    return { html, status };
}

function renderUnraidArray(array) {
    let status = array.started ? 'up' : 'down';
    let parityLine = '';
    const parity = array.parity;

    if (parity) {
        const state = (parity.status || '').toUpperCase();
        if (parity.running || state === 'RUNNING' || state === 'PAUSED') {
            const what = parity.correcting ? 'Parity sync' : 'Parity check';
            const doing = parity.paused || state === 'PAUSED' ? 'paused' : 'running';
            const errors = parity.errors ? ` · ${parity.errors} errors` : '';
            parityLine = `<div class="nas-pool-scan">${what} ${doing} — ${parity.progress || 0}%${errors}</div>`;
            status = worseStatus(status, 'pending');
        } else if (!state || state === 'NEVER_RUN') {
            parityLine = '<div class="nas-pool-scan">Parity check never run</div>';
        } else {
            const when = parity.date_unix ? formatRelativeTime(new Date(parity.date_unix * 1000)) : 'unknown date';
            const what = state === 'COMPLETED' ? 'Last parity check' : `Parity check ${state.toLowerCase()}`;
            const failed = state === 'FAILED' || parity.errors > 0;
            if (failed) status = 'down';
            parityLine = `<div class="${failed ? 'nas-pool-warn' : 'nas-pool-scan'}">${what}: ${escapeHtml(when)} · ${parity.errors || 0} errors</div>`;
        }
    }

    const html = renderNASSection('Array', renderCapacityRow({
        healthy: array.started,
        name: 'Array',
        state: (array.state || 'UNKNOWN').replace(/_/g, ' '),
        used: array.used_bytes,
        total: array.total_bytes,
        percent: array.used_percent,
        notes: parityLine,
    }));
    return { html, status };
}

function renderUnraidDisks(disks, widgetEl) {
    let status = 'up';
    const roleLabel = { parity: 'Parity', data: 'Data', cache: 'Cache' };

    const items = disks.map((d) => {
        const problem = !d.ok || d.errors > 0;
        if (problem) status = 'down';

        let temp = '-';
        if (d.temp != null) temp = `${d.temp}°C`;
        else if (d.spinning === false) temp = 'spun down';

        const statusText = (d.status || '-').replace(/^DISK_/, '').replace(/_/g, ' ');
        let detail = renderKeyValues([
            ['Device', d.device ? escapeHtml(d.device) : null],
            ['Status', d.ok ? escapeHtml(statusText) : `<span class="nas-temp-danger">${escapeHtml(statusText)}</span>`],
            ['Type', (d.rotational ? 'HDD' : 'SSD') + (d.fs_type ? ` · ${escapeHtml(d.fs_type)}` : '')],
            ['Errors', d.errors > 0 ? `<span class="nas-temp-danger">${d.errors}</span>` : null],
        ]);
        if (d.used_percent != null) {
            detail += `
                <div class="nas-detail-label">Filesystem</div>
                ${renderBar(d.used_percent)}
                <div class="nas-pool-meta">${escapeHtml(formatBytes(d.fs_used_bytes))} / ${escapeHtml(formatBytes(d.fs_size_bytes))} (${clampPercent(d.used_percent).toFixed(1)}%)</div>`;
        }

        return renderDiskItem(widgetEl, {
            id: `${d.role}:${d.name}`,
            name: d.name,
            nameBadge: problem ? '<span class="status-indicator status-down nas-inline-dot"></span>' : '',
            middle: `<span class="nas-badge">${escapeHtml(roleLabel[d.role] || d.role)}</span>`,
            size: formatBytes(d.size_bytes),
            temp,
            tempClass: temperatureClass(d.temp),
            detailHtml: detail,
        });
    });

    const html = renderNASSection(`Disks (${disks.length})`,
        `<div class="nas-disk-list">${disks.length ? items.join('') : renderWidgetInfo('No disks found.')}</div>`);
    return { html, status };
}

// Docker containers and VMs: a dot, the name, and the state.
function renderRunningList(title, items = [], running, noun) {
    let status = 'up';
    const rows = items.map((item) => {
        const state = (item.state || '').toUpperCase();
        let dot = 'status-off';
        if (state === 'RUNNING') {
            dot = 'status-up';
        } else if (state === 'PAUSED' || state === 'IDLE' || state === 'PMSUSPENDED') {
            dot = 'status-pending';
        } else if (state === 'CRASHED') {
            dot = 'status-down';
            status = 'down';
        } else if (item.auto_start) {
            // Meant to start automatically but isn't running: worth a look.
            dot = 'status-down';
            status = worseStatus(status, 'pending');
        }
        return `
            <div class="nas-backup-row nas-list-row">
                <span class="status-indicator ${dot}"></span>
                <span class="nas-backup-name">${escapeHtml(item.name || '(unnamed)')}</span>
                <span class="nas-list-state">${escapeHtml(item.status || state.toLowerCase().replace(/_/g, ' '))}</span>
            </div>`;
    });

    const heading = items.length ? `${title} (${running}/${items.length} running)` : title;
    return {
        html: renderNASSection(heading, items.length ? rows.join('') : renderWidgetInfo(`No ${noun} found.`)),
        status,
    };
}
