// Widgets editor: one compact row per widget, a side panel with proper fields
// for each widget type, drag-and-drop and up/down reordering, undoable deletes.
//
// Works directly on currentConfig.widgets, tracking widgets by object reference.
// Widget config is a flat map of strings (map[string]string in Go), so every
// value written here is a string. Keys a type doesn't define are kept, and can
// be edited under "Extra config keys".
// Depends on: editor-ui.js, settings.js (currentConfig, markDirty, showToast).

// Field types: text, url, number, secret, choice (segmented), toggle (checkbox).
// A toggle with default 'true' is on when the key is missing.
const WIDGET_TYPES = {
    'header': {
        label: 'Header',
        icon: 'heading',
        about: 'A heading that groups the widgets below it. The title is the heading text.',
        fields: []
    },
    'clock': {
        label: 'Clock',
        icon: 'clock',
        fields: [
            { key: 'format', label: 'Format', type: 'choice', options: [['24h', '24-hour'], ['12h', '12-hour']], default: '24h' },
            { key: 'timezone', label: 'Time zone', type: 'text', placeholder: 'local', default: 'local', hint: '"local", or an IANA name such as America/New_York' }
        ]
    },
    'system-stats': {
        label: 'System Stats',
        icon: 'cpu',
        about: 'CPU, memory and disk usage of the machine running Statis (Linux only).',
        fields: [
            { key: 'refresh', label: 'Refresh every (seconds)', type: 'number', placeholder: '5', min: 1 }
        ]
    },
    'uptime-kuma': {
        label: 'Uptime Kuma',
        icon: 'activity',
        fields: [
            { key: 'url', label: 'Uptime Kuma URL', type: 'url', placeholder: 'http://uptime-kuma:3001', required: true },
            { key: 'slug', label: 'Status page slug', type: 'text', placeholder: 'status', required: true, hint: 'The slug of a public status page' },
            { key: 'collapsed', label: 'Start collapsed', type: 'toggle', default: 'false' }
        ]
    },
    'rss': {
        label: 'RSS Feed',
        icon: 'rss',
        fields: [
            { key: 'url', label: 'Feed URL', type: 'url', placeholder: 'https://example.com/feed.xml', required: true, hint: 'RSS 2.0 or Atom' },
            { key: 'items_per_page', label: 'Items per page', type: 'number', placeholder: '3', min: 1, default: '3' },
            { key: 'refresh', label: 'Refresh every (seconds)', type: 'number', placeholder: '300', min: 30, default: '300' }
        ]
    },
    'iframe': {
        label: 'iFrame',
        icon: 'frame',
        fields: [
            { key: 'url', label: 'Page URL', type: 'url', placeholder: 'https://example.com', required: true },
            { key: 'height', label: 'Height', type: 'text', placeholder: '200px', hint: 'Any CSS height, e.g. 400px' }
        ]
    },
    'truenas-scale': {
        label: 'TrueNAS SCALE',
        icon: 'database',
        fields: [
            { key: 'url', label: 'TrueNAS URL', type: 'url', placeholder: 'https://truenas.local', required: true },
            { key: 'api_key', label: 'API key', type: 'secret', placeholder: '1-xxxxxxxx', required: true, hint: 'From TrueNAS: Settings › API Keys. Stored in config.yaml as plain text.' },
            { key: 'show_system', label: 'System info', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_pools', label: 'Pools', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_disks', label: 'Disks', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_backups', label: 'Backups', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'collapsed', label: 'Start collapsed', type: 'toggle', default: 'false' }
        ]
    },
    'unraid': {
        label: 'Unraid',
        icon: 'server',
        about: 'Needs the Unraid API: built into Unraid 7.2 and later, or the Unraid Connect plugin on older versions.',
        fields: [
            { key: 'url', label: 'Unraid URL', type: 'url', placeholder: 'http://tower.local', required: true },
            { key: 'api_key', label: 'API key', type: 'secret', placeholder: 'API key', required: true, hint: 'From Unraid: Settings › Management Access › API Keys. Read access to the sections you show is enough. Stored in config.yaml as plain text.' },
            { key: 'show_system', label: 'System info', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_array', label: 'Array', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_disks', label: 'Disks', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_docker', label: 'Docker', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'show_vms', label: 'VMs', type: 'toggle', default: 'true', group: 'Show' },
            { key: 'collapsed', label: 'Start collapsed', type: 'toggle', default: 'false' }
        ]
    }
};

const widgetsUI = {
    selected: null,   // the widget object open in the side panel
    drag: null        // the widget object being dragged
};

function widgetType(widget) {
    return WIDGET_TYPES[widget.type] || { label: widget.type || 'Unknown', icon: 'widget', fields: [] };
}

// Defaults written into a new widget's config, so the YAML shows the options.
function widgetDefaults(type) {
    const config = {};
    (WIDGET_TYPES[type]?.fields || []).forEach((f) => {
        if (f.default !== undefined) config[f.key] = f.default;
    });
    return config;
}

// A one-line summary shown in the row.
function widgetSummary(widget) {
    const c = widget.config || {};
    switch (widget.type) {
        case 'header': return 'Starts a group';
        case 'clock': return `${c.format || '24h'} · ${c.timezone || 'local'}`;
        case 'system-stats': return `Every ${c.refresh || 5}s`;
        case 'uptime-kuma': return c.url ? `${c.url} · ${c.slug || 'no slug'}` : 'Not set up';
        default: return c.url || 'Not set up';
    }
}

function widgetDisplayName(widget) {
    return widget.title || widgetType(widget).label;
}

// ---------- List ----------

function renderWidgetsEditor() {
    const list = document.getElementById('widgets-list');
    if (!list || !currentConfig) return;
    const widgets = currentConfig.widgets;

    list.replaceChildren();
    if (widgets.length === 0) {
        list.append(h('div', { className: 'svc-empty' }, 'No widgets yet. Add one with the button above.'));
    }
    widgets.forEach((widget, index) => list.append(renderWidgetRow(widget, index)));

    const n = widgets.length;
    document.getElementById('widgets-summary').textContent = `${n} ${n === 1 ? 'widget' : 'widgets'}`;
}

function renderWidgetRow(widget, index) {
    const type = widgetType(widget);
    const name = widgetDisplayName(widget);
    const row = h('div', {
        className: 'svc-row widget-row' +
            (widget.type === 'header' ? ' is-header' : '') +
            (widget === widgetsUI.selected ? ' is-selected' : '')
    });

    row.append(
        h('span', {
            className: 'drag-handle',
            title: 'Drag to reorder',
            onMousedown: () => { row.draggable = true; },
            onMouseup: () => { row.draggable = false; }
        }, svgIcon('grip')),
        h('span', { className: 'svc-tile widget-tile', 'aria-hidden': 'true' }, svgIcon(type.icon)),
        h('button', {
            type: 'button',
            className: 'svc-name' + (widget.title ? '' : ' untitled'),
            onClick: () => selectWidget(widget)
        }, name),
        h('span', { className: 'svc-url' }, type.label),
        h('span', { className: 'svc-desc' }, widgetSummary(widget)),
        h('div', { className: 'svc-actions' },
            iconButton('up', 'Move ' + name + ' up', () => moveWidgetTo(widget, index - 1), { disabled: index === 0 }),
            iconButton('down', 'Move ' + name + ' down', () => moveWidgetTo(widget, index + 1), { disabled: index === currentConfig.widgets.length - 1 }),
            iconButton('edit', 'Edit ' + name, () => selectWidget(widget), { className: 'hide-sm' }),
            iconButton('copy', 'Duplicate ' + name, () => duplicateWidget(widget), { className: 'hide-sm' }),
            iconButton('trash', 'Delete ' + name, () => removeWidget(widget), { className: 'danger' })
        )
    );

    row.addEventListener('dragstart', (e) => {
        widgetsUI.drag = widget;
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', name);
        row.classList.add('dragging');
    });
    row.addEventListener('dragend', () => {
        row.draggable = false;
        row.classList.remove('dragging');
        widgetsUI.drag = null;
        clearDropMarkers();
    });
    row.addEventListener('dragover', (e) => {
        if (!widgetsUI.drag) return;
        e.preventDefault();
        clearDropMarkers();
        if (widgetsUI.drag !== widget) row.classList.add('drop-' + dropPosition(row, e));
    });
    row.addEventListener('drop', (e) => {
        const dragged = widgetsUI.drag;
        if (!dragged) return;
        e.preventDefault();
        if (dragged !== widget) {
            const widgets = currentConfig.widgets;
            let target = widgets.indexOf(widget) + (dropPosition(row, e) === 'after' ? 1 : 0);
            if (widgets.indexOf(dragged) < target) target--;
            moveWidgetTo(dragged, target);
        }
        clearDropMarkers();
    });

    return row;
}

// ---------- Mutations ----------

function moveWidgetTo(widget, target) {
    const widgets = currentConfig.widgets;
    const from = widgets.indexOf(widget);
    if (from < 0 || target < 0 || target >= widgets.length || target === from) return;
    widgets.splice(from, 1);
    widgets.splice(target, 0, widget);
    markDirty();
    renderWidgetsEditor();
}

function addWidget(type) {
    const widget = { type, title: '', config: widgetDefaults(type) };
    currentConfig.widgets.push(widget);
    markDirty();
    selectWidget(widget);
    document.getElementById('widget-edit-title')?.focus();
}

function duplicateWidget(widget) {
    const widgets = currentConfig.widgets;
    const copy = {
        type: widget.type,
        title: widget.title ? widget.title + ' copy' : '',
        config: { ...(widget.config || {}) }
    };
    widgets.splice(widgets.indexOf(widget) + 1, 0, copy);
    markDirty();
    selectWidget(copy);
}

function removeWidget(widget) {
    const widgets = currentConfig.widgets;
    const index = widgets.indexOf(widget);
    if (index < 0) return;
    widgets.splice(index, 1);
    if (widgetsUI.selected === widget) widgetsUI.selected = null;
    markDirty();
    renderWidgetsEditor();
    renderWidgetPanel();
    showToast(`Deleted widget "${widgetDisplayName(widget)}"`, {
        undo: () => {
            widgets.splice(Math.min(index, widgets.length), 0, widget);
            renderWidgetsEditor();
        }
    });
}

// Switching type keeps values for keys the new type also uses, fills in the
// new type's defaults and drops the rest.
function changeWidgetType(widget, newType) {
    const keep = new Set((WIDGET_TYPES[newType]?.fields || []).map((f) => f.key));
    const config = widgetDefaults(newType);
    Object.entries(widget.config || {}).forEach(([k, v]) => { if (keep.has(k)) config[k] = v; });
    widget.type = newType;
    widget.config = config;
    markDirty();
    renderWidgetsEditor();
    renderWidgetPanel();
}

// ---------- Side panel ----------

function selectWidget(widget) {
    widgetsUI.selected = widget;
    renderWidgetsEditor();
    renderWidgetPanel();
    if (window.matchMedia('(max-width: 1000px)').matches) {
        document.getElementById('widget-panel').scrollIntoView({ block: 'start' });
    }
}

function closeWidgetPanel() {
    widgetsUI.selected = null;
    renderWidgetsEditor();
    renderWidgetPanel();
}

function widgetToYaml(widget) {
    const type = widgetType(widget);
    const secrets = new Set(type.fields.filter((f) => f.type === 'secret').map((f) => f.key));
    const lines = ['- type: ' + yamlScalar(widget.type), '  title: ' + yamlScalar(widget.title)];
    const entries = Object.entries(widget.config || {}).sort(([a], [b]) => a.localeCompare(b));
    if (entries.length === 0) {
        lines.push('  config: {}');
    } else {
        lines.push('  config:');
        entries.forEach(([k, v]) => {
            lines.push('    ' + k + ': ' + (secrets.has(k) && v ? '(hidden)' : yamlScalar(v)));
        });
    }
    return lines.join('\n');
}

function extraConfigText(widget) {
    const known = new Set(widgetType(widget).fields.map((f) => f.key));
    return Object.entries(widget.config || {})
        .filter(([k]) => !known.has(k))
        .map(([k, v]) => `${k}: ${v}`)
        .join('\n');
}

function renderWidgetField(widget, f, onChange) {
    const config = widget.config;
    const value = config[f.key];
    const set = (v) => {
        if (v === '' || v === null || v === undefined) delete config[f.key];
        else config[f.key] = String(v);
        onChange();
    };

    if (f.type === 'toggle') {
        const checked = (value ?? f.default) === 'true';
        return h('label', { className: 'check' },
            h('input', { type: 'checkbox', checked, onChange: (e) => set(e.target.checked ? 'true' : 'false') }),
            h('span', {}, f.label));
    }
    if (f.type === 'choice') {
        const box = h('div', {});
        const draw = () => box.replaceChildren(
            h('span', { className: 'field-label' }, f.label),
            segmented(f.label, f.options, config[f.key] ?? f.default, (v) => { set(v); draw(); }));
        draw();
        return box;
    }
    if (f.type === 'secret') {
        const input = h('input', {
            type: 'password', value: value || '', placeholder: f.placeholder, autocomplete: 'off', spellcheck: 'false',
            onInput: (e) => set(e.target.value.trim())
        });
        const reveal = h('button', {
            type: 'button', className: 'btn-ghost',
            onClick: () => {
                const show = input.type === 'password';
                input.type = show ? 'text' : 'password';
                reveal.textContent = show ? 'Hide' : 'Show';
            }
        }, 'Show');
        return h('label', { className: 'field' },
            h('span', { className: 'field-label' }, f.label + (f.required ? '' : ' (optional)')),
            h('span', { className: 'input-with-button' }, input, reveal),
            f.hint ? h('span', { className: 'field-hint' }, f.hint) : null);
    }

    const input = h('input', {
        type: f.type === 'number' ? 'number' : f.type,
        value: value || '',
        placeholder: f.placeholder,
        min: f.min,
        inputmode: f.type === 'number' ? 'numeric' : null,
        onInput: (e) => set(e.target.value.trim())
    });
    return field(f.label + (f.required || f.default !== undefined ? '' : ' (optional)'), input, f.hint);
}

function renderWidgetPanel() {
    const panel = document.getElementById('widget-panel');
    if (!panel) return;
    const widget = widgetsUI.selected;
    if (!widget || !currentConfig.widgets.includes(widget)) {
        widgetsUI.selected = null;
        panel.hidden = true;
        panel.replaceChildren();
        return;
    }
    panel.hidden = false;
    widget.config = widget.config || {};
    const type = widgetType(widget);

    const yamlPre = h('pre', {});
    const refresh = () => {
        markDirty();
        renderWidgetsEditor();
        yamlPre.textContent = widgetToYaml(widget);
    };

    const typeSelect = h('select', {
        id: 'widget-edit-type',
        onChange: (e) => changeWidgetType(widget, e.target.value)
    }, Object.entries(WIDGET_TYPES).map(([value, t]) => h('option', { value }, t.label)));
    if (!WIDGET_TYPES[widget.type]) typeSelect.append(h('option', { value: widget.type }, widget.type));
    typeSelect.value = widget.type;

    const plain = type.fields.filter((f) => f.type !== 'toggle' || !f.group);
    const groups = {};
    type.fields.filter((f) => f.type === 'toggle' && f.group).forEach((f) => {
        (groups[f.group] = groups[f.group] || []).push(f);
    });

    const extras = h('textarea', {
        rows: 3,
        placeholder: 'key: value, one per line',
        spellcheck: 'false',
        onInput: (e) => {
            const known = new Set(type.fields.map((f) => f.key));
            Object.keys(widget.config).forEach((k) => { if (!known.has(k)) delete widget.config[k]; });
            e.target.value.split('\n').forEach((line) => {
                const i = line.indexOf(':');
                if (i < 1) return;
                const key = line.slice(0, i).trim();
                if (key && !known.has(key)) widget.config[key] = line.slice(i + 1).trim();
            });
            refresh();
        }
    });
    extras.value = extraConfigText(widget);

    // h() flattens arrays and skips nulls; replaceChildren does not.
    const parts = [
        h('div', { className: 'edit-panel-head' },
            h('h4', {}, 'Edit widget'),
            iconButton('close', 'Close editor', closeWidgetPanel)),
        field('Type', typeSelect),
        type.about ? h('p', { className: 'field-hint panel-about' }, type.about) : null,
        field(widget.type === 'header' ? 'Heading text' : 'Title', h('input', {
            id: 'widget-edit-title', type: 'text', value: widget.title,
            placeholder: widget.type === 'header' ? 'e.g. Monitoring' : type.label,
            onInput: (e) => { widget.title = e.target.value; refresh(); }
        }), widget.type === 'header' ? null : 'Shown above the widget. Leave empty for no title.'),
        plain.map((f) => renderWidgetField(widget, f, refresh)),
        Object.entries(groups).map(([name, fields]) => h('fieldset', { className: 'check-group' },
            h('legend', { className: 'field-label' }, name),
            fields.map((f) => renderWidgetField(widget, f, refresh)))),
        h('details', { className: 'yaml-peek', open: extras.value ? true : null },
            h('summary', {}, 'Extra config keys'),
            h('div', { className: 'yaml-peek-body' },
                extras,
                h('span', { className: 'field-hint' }, 'Any other keys this widget should get, as key: value lines.'))),
        h('details', { className: 'yaml-peek' },
            h('summary', {}, 'YAML for this widget'),
            yamlPre),
        h('div', { className: 'edit-panel-foot' },
            h('button', { type: 'button', className: 'btn-ghost danger', onClick: () => removeWidget(widget) }, 'Delete'),
            h('span', { className: 'toolbar-spacer' }),
            h('button', { type: 'button', className: 'button', onClick: closeWidgetPanel }, 'Done'))
    ];
    panel.replaceChildren(...parts.flat(2).filter(Boolean));
    yamlPre.textContent = widgetToYaml(widget);
}

// ---------- Add menu ----------

function initAddWidgetMenu() {
    const button = document.getElementById('add-widget-button');
    const menu = document.getElementById('add-widget-menu');
    menu.replaceChildren(...Object.entries(WIDGET_TYPES).map(([value, t]) =>
        h('button', {
            type: 'button', className: 'menu-item', role: 'menuitem',
            onClick: () => { closeMenu(); addWidget(value); }
        }, svgIcon(t.icon), t.label)));

    const openMenu = () => {
        menu.hidden = false;
        button.setAttribute('aria-expanded', 'true');
        menu.querySelector('button')?.focus();
    };
    const closeMenu = () => {
        menu.hidden = true;
        button.setAttribute('aria-expanded', 'false');
    };
    button.addEventListener('click', () => (menu.hidden ? openMenu() : closeMenu()));
    document.addEventListener('click', (e) => {
        if (!menu.hidden && !menu.contains(e.target) && e.target !== button && !button.contains(e.target)) closeMenu();
    });
    menu.addEventListener('keydown', (e) => {
        const items = Array.from(menu.querySelectorAll('button'));
        const i = items.indexOf(document.activeElement);
        if (e.key === 'Escape') { e.stopPropagation(); closeMenu(); button.focus(); }
        if (e.key === 'ArrowDown') { e.preventDefault(); items[(i + 1) % items.length].focus(); }
        if (e.key === 'ArrowUp') { e.preventDefault(); items[(i - 1 + items.length) % items.length].focus(); }
    });
}

// Returns widgets with required fields left empty.
function validateWidgets() {
    const problems = [];
    currentConfig.widgets.forEach((widget) => {
        const missing = widgetType(widget).fields.filter((f) => f.required && !(widget.config?.[f.key] || '').trim());
        if (missing.length) {
            problems.push({ widget, message: `${widgetDisplayName(widget)} needs ${missing.map((f) => f.label.toLowerCase()).join(' and ')}` });
        }
    });
    return problems;
}

function initWidgetsEditor() {
    initAddWidgetMenu();
    renderWidgetsEditor();
}
