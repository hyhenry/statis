// Raw YAML editor (dashboard header button, or /#yaml from the settings page).
//
// The YAML library is only needed here, so it is loaded the first time the
// editor opens instead of on every dashboard visit.

const JS_YAML_URL = 'https://cdnjs.cloudflare.com/ajax/libs/js-yaml/4.1.0/js-yaml.min.js';
const YAML_INDENT = '    ';

let yamlLibrary = null; // promise for window.jsyaml

function loadYamlLibrary() {
    if (!yamlLibrary) {
        yamlLibrary = new Promise((resolve, reject) => {
            const script = document.createElement('script');
            script.src = JS_YAML_URL;
            script.onload = () => resolve(window.jsyaml);
            script.onerror = () => {
                yamlLibrary = null; // allow a retry
                reject(new Error('Could not load the YAML library'));
            };
            document.head.appendChild(script);
        });
    }
    return yamlLibrary;
}

document.addEventListener('DOMContentLoaded', () => {
    const editor = document.getElementById('yamlEditor');
    if (!editor) return;

    editor.addEventListener('keydown', handleYamlTabKey);
    editor.addEventListener('input', updateLineNumbers);
    editor.addEventListener('scroll', () => {
        document.getElementById('yamlLineNumbers').scrollTop = editor.scrollTop;
    });
    document.addEventListener('keydown', (e) => {
        if (e.key === 'Escape' && document.getElementById('yamlModal').classList.contains('active')) {
            closeYamlModal();
        }
    });

    // The settings page links here as /#yaml to open the editor directly.
    if (location.hash === '#yaml') {
        history.replaceState(null, '', location.pathname);
        openYamlModal();
    }
});

// Tab indents the cursor's line; Shift+Tab removes up to one indent level.
function handleYamlTabKey(e) {
    if (e.key !== 'Tab') return;
    e.preventDefault();
    const editor = e.target;
    const { selectionStart: start, selectionEnd: end, value } = editor;

    if (e.shiftKey) {
        const lineStart = value.lastIndexOf('\n', start - 1) + 1;
        const leading = value.slice(lineStart).match(/^ */)[0].length;
        const remove = Math.min(YAML_INDENT.length, leading);
        if (remove === 0) return;
        editor.value = value.slice(0, lineStart) + value.slice(lineStart + remove);
        editor.selectionStart = editor.selectionEnd = Math.max(lineStart, start - remove);
    } else {
        editor.value = value.slice(0, start) + YAML_INDENT + value.slice(end);
        editor.selectionStart = editor.selectionEnd = start + YAML_INDENT.length;
    }
    updateLineNumbers();
}

function updateLineNumbers() {
    const editor = document.getElementById('yamlEditor');
    const gutter = document.getElementById('yamlLineNumbers');
    const lines = editor.value.split('\n').length;
    gutter.textContent = Array.from({ length: lines }, (_, i) => i + 1).join('\n');
    gutter.scrollTop = editor.scrollTop;
}

async function openYamlModal() {
    const modal = document.getElementById('yamlModal');
    const editor = document.getElementById('yamlEditor');
    setYamlStatus('');
    modal.classList.add('active');
    editor.value = 'Loading...';
    setYamlEditable(false);

    try {
        const [jsyaml, config] = await Promise.all([
            loadYamlLibrary(),
            fetch('/api/config').then((r) => r.json()),
        ]);
        editor.value = configToYaml(jsyaml, config);
        updateLineNumbers();
        setYamlEditable(true);
        editor.focus();
    } catch (err) {
        editor.value = '';
        setYamlStatus(`Error: ${err.message}`, true);
    }
}

// Saving replaces the whole config, so it stays off until the current one
// is in the editor.
function setYamlEditable(editable) {
    document.getElementById('yamlEditor').readOnly = !editable;
    document.getElementById('yaml-save-btn').disabled = !editable;
}

function closeYamlModal() {
    document.getElementById('yamlModal').classList.remove('active');
    setYamlStatus('');
}

async function saveFromYaml() {
    try {
        const jsyaml = await loadYamlLibrary();
        const parsed = jsyaml.load(document.getElementById('yamlEditor').value);
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
            throw new Error('not saved, this is not a config (expected "title:", "services:" and so on)');
        }
        const config = yamlToConfig(parsed);
        const response = await fetch('/api/config', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(config),
        });
        if (!response.ok) throw new Error((await response.text()) || 'Save failed');

        const result = await response.json();
        if (result.warning) {
            // No automatic reload: it would hide the message.
            setYamlStatus(`Saved, but ${result.warning}. Refresh to see your other changes.`, true);
            return;
        }
        setYamlStatus('Saved! Reloading...');
        setTimeout(() => location.reload(), 1000);
    } catch (err) {
        setYamlStatus(`Error: ${err.message}`, true);
    }
}

function setYamlStatus(text, isError = false) {
    const status = document.getElementById('yaml-save-status');
    status.textContent = text;
    status.style.color = isError ? '#e74c3c' : '#2ecc71';
}

/**
 * Dump config as YAML in the same style as config.yaml: four-space indents,
 * with a list item's first key on the dash line ("- name: x").
 */
function configToYaml(jsyaml, config) {
    const lines = jsyaml.dump(config, { indent: 4, lineWidth: -1, quotingType: "'" }).split('\n');
    const result = [];
    const shifts = []; // indents of lists whose items were pulled onto the dash line

    for (let i = 0; i < lines.length; i++) {
        const line = lines[i];
        if (!line.trim()) {
            result.push(line);
            continue;
        }
        const indent = line.match(/^ */)[0].length;
        while (shifts.length && indent < shifts[shifts.length - 1]) shifts.pop();
        const shift = shifts.length * 2;

        const next = lines[i + 1];
        if (/^\s*-\s*$/.test(line) && next && next.trim()) {
            // A bare "-" followed by the item's first key: join them.
            result.push(' '.repeat(indent - shift) + '- ' + next.trim());
            shifts.push(next.match(/^ */)[0].length);
            i++;
        } else {
            result.push(' '.repeat(Math.max(0, indent - shift)) + line.trim());
        }
    }
    return result.join('\n');
}

// Widget settings are strings on the server, so `refresh: 300` or
// `collapsed: true` written without quotes are converted here.
function stringValues(config) {
    if (!config || typeof config !== 'object') return {};
    return Object.fromEntries(Object.entries(config).map(([key, value]) => [key, String(value ?? '')]));
}

// Turn parsed YAML into the exact shape PUT /api/config expects.
function yamlToConfig(parsed) {
    const theme = parsed.theme || {};
    const layout = parsed.layout || {};
    return {
        title: parsed.title || '',
        subtitle: parsed.subtitle || '',
        theme: {
            primary_color: theme.primary_color || '',
            secondary_color: theme.secondary_color || theme.primary_color || '',
            background_color: theme.background_color || '',
            card_color: theme.card_color || '',
            text_color: theme.text_color || '',
            font_family: theme.font_family || '',
            favicon: theme.favicon || '',
            favicon_name: theme.favicon_name || '',
        },
        layout: {
            widget_columns: layout.widget_columns || 4,
            service_columns: layout.service_columns || 8,
            cards_per_row: layout.cards_per_row || 3,
        },
        services: (Array.isArray(parsed.services) ? parsed.services : []).map((section) => ({
            name: section.name || '',
            items: (Array.isArray(section.items) ? section.items : []).map((item) => ({
                name: item.name || '',
                url: item.url || '',
                icon: item.icon || '',
                icon_name: item.icon_name || '',
                icon_text: item.icon_text || '',
                description: item.description || '',
                target: item.target || '',
            })),
        })),
        widgets: (Array.isArray(parsed.widgets) ? parsed.widgets : []).map((widget) => ({
            type: widget.type || '',
            title: widget.title || '',
            config: stringValues(widget.config),
        })),
    };
}
