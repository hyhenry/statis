// Settings page: tabs, unsaved-change tracking, theme/layout forms and saving.
// The services and widgets editors live in services-editor.js and widgets-editor.js.

let currentConfig = null;
let isDirty = false;
let toastTimer = null;

document.addEventListener('DOMContentLoaded', async function() {
    initTabs();
    initDirtyTracking();
    initToast();
    await loadConfig();
    if (!currentConfig) return;
    initServicesEditor();
    initWidgetsEditor();
    initializeFontPicker();
    initializeLayoutSlider();
    initThemeColors();
});

async function loadConfig() {
    try {
        const response = await fetch('/api/config');
        if (!response.ok) throw new Error(await response.text());
        currentConfig = await response.json();
        currentConfig.services = currentConfig.services || [];
        currentConfig.widgets = currentConfig.widgets || [];
        currentConfig.services.forEach((s) => { s.items = s.items || []; });
    } catch (error) {
        console.error('Failed to load config:', error);
        showToast('Could not load the configuration. Reload the page to try again.', { error: true });
    }
}

// ---------- Tabs ----------

function initTabs() {
    const tabs = Array.from(document.querySelectorAll('.settings-tab'));
    const names = tabs.map((t) => t.dataset.tab);

    tabs.forEach((tab, i) => {
        tab.addEventListener('click', () => showTab(tab.dataset.tab, true));
        tab.addEventListener('keydown', (e) => {
            if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return;
            const next = tabs[(i + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length];
            showTab(next.dataset.tab, true);
            next.focus();
        });
    });

    window.addEventListener('hashchange', () => showTab(location.hash.slice(1), false));
    showTab(location.hash.slice(1), false);

    function showTab(name, updateHash) {
        if (!names.includes(name)) name = names[0];
        tabs.forEach((tab) => {
            const active = tab.dataset.tab === name;
            tab.classList.toggle('active', active);
            tab.setAttribute('aria-selected', String(active));
            tab.tabIndex = active ? 0 : -1;
        });
        document.querySelectorAll('.settings-panel').forEach((panel) => {
            panel.hidden = panel.dataset.panel !== name;
        });
        if (updateHash) history.replaceState(null, '', '#' + name);
    }
    window.showSettingsTab = (name) => showTab(name, true);
}

// ---------- Unsaved changes ----------

function markDirty() {
    if (isDirty) return;
    isDirty = true;
    updateSaveBar();
}

function clearDirty() {
    isDirty = false;
    updateSaveBar();
}

function updateSaveBar() {
    const bar = document.getElementById('save-bar');
    bar.dataset.state = isDirty ? 'dirty' : 'clean';
    document.getElementById('save-bar-text').textContent = isDirty ? 'Unsaved changes' : 'All changes saved to config.yaml';
}

function initDirtyTracking() {
    // Any edit inside the settings forms counts, except fields marked data-no-dirty (the filter box).
    const root = document.querySelector('.settings-section');
    const onEdit = (e) => {
        if (e.target.hasAttribute && e.target.hasAttribute('data-no-dirty')) return;
        if (e.target.type === 'file') return;
        markDirty();
    };
    root.addEventListener('input', onEdit);
    root.addEventListener('change', onEdit);

    window.addEventListener('beforeunload', (e) => {
        if (!isDirty) return;
        e.preventDefault();
        e.returnValue = '';
    });

    document.addEventListener('keydown', (e) => {
        if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
            e.preventDefault();
            saveConfig();
        }
    });

    // Capture phase, so this runs before the icon picker's own Escape handler closes it.
    document.addEventListener('keydown', (e) => {
        if (e.key !== 'Escape') return;
        if (IconPicker.isOpen()) return;
        if (!document.getElementById('add-widget-menu').hidden) return;
        if (servicesUI.selected) closeServiceItemEditor();
        if (widgetsUI.selected) closeWidgetPanel();
    }, true);
}

function discardChanges() {
    if (!confirm('Discard all unsaved changes?')) return;
    isDirty = false;
    window.location.reload();
}

// ---------- Toast ----------

function initToast() {
    document.getElementById('toast-close').addEventListener('click', hideToast);
}

// showToast('Deleted Plex', { undo: () => ..., error: false })
function showToast(message, options = {}) {
    const toast = document.getElementById('toast');
    const undoBtn = document.getElementById('toast-undo');
    document.getElementById('toast-msg').textContent = message;
    toast.classList.toggle('toast-error', !!options.error);
    undoBtn.hidden = !options.undo;
    undoBtn.onclick = options.undo ? () => {
        options.undo();
        markDirty();
        hideToast();
    } : null;
    toast.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(hideToast, options.error ? 9000 : 6000);
}

function hideToast() {
    clearTimeout(toastTimer);
    document.getElementById('toast').hidden = true;
}

// ---------- Layout and font ----------

function initializeLayoutSlider() {
    const slider = document.getElementById('layoutSlider');
    const widgetLabel = document.getElementById('widgetColsLabel');
    const serviceLabel = document.getElementById('serviceColsLabel');
    const cardsInput = document.getElementById('cardsPerRowSlider');
    const cardsHost = document.getElementById('cards-per-row');

    if (!currentConfig.layout) {
        currentConfig.layout = { widget_columns: 4, service_columns: 8, cards_per_row: 3 };
    }

    slider.value = currentConfig.layout.widget_columns || 4;
    cardsInput.value = currentConfig.layout.cards_per_row || 3;

    const update = () => {
        const widgetCols = parseInt(slider.value, 10);
        const cards = parseInt(cardsInput.value, 10);
        widgetLabel.textContent = widgetCols;
        serviceLabel.textContent = 12 - widgetCols;
        currentConfig.layout.widget_columns = widgetCols;
        currentConfig.layout.service_columns = 12 - widgetCols;
        currentConfig.layout.cards_per_row = cards;
        renderLayoutPreview(widgetCols, cards);
    };

    const drawCards = () => {
        const current = String(cardsInput.value);
        cardsHost.replaceChildren(segmented('Service cards per row',
            ['1', '2', '3', '4', '5'].map((n) => [n, n]), current, (n) => {
                cardsInput.value = n;
                markDirty();
                drawCards();
                update();
            }));
    };

    slider.addEventListener('input', update);
    drawCards();
    update();
}

// A small sketch of the dashboard: the widget column, then a grid of service cards.
function renderLayoutPreview(widgetCols, cardsPerRow) {
    const widgets = document.getElementById('lp-widgets');
    const services = document.getElementById('lp-services');
    widgets.style.flex = String(widgetCols);
    services.style.flex = String(12 - widgetCols);
    services.style.gridTemplateColumns = `repeat(${cardsPerRow}, minmax(0, 1fr))`;
    services.replaceChildren(...Array.from({ length: cardsPerRow * 2 }, () => document.createElement('span')));
}

const PRESET_FONTS = ['system', 'Arial', 'Helvetica', 'Georgia', 'Times New Roman', 'Courier New', 'Verdana', 'Trebuchet MS', 'Impact'];
const SYSTEM_FONT_STACK = '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif';

function initializeFontPicker() {
    const fontSelect = document.getElementById('fontFamily');
    const customFontInput = document.getElementById('customFont');
    const customField = document.getElementById('custom-font-field');
    const sample = document.getElementById('font-sample');

    const currentFont = currentConfig.theme.font_family || 'system';
    if (!PRESET_FONTS.includes(currentFont)) {
        fontSelect.value = 'custom';
        customFontInput.value = currentFont;
    } else {
        fontSelect.value = currentFont;
    }

    // The sample uses the font if this browser has it: presets, the saved
    // Google Font, or one installed locally. Others fall back to sans-serif.
    const update = () => {
        const custom = fontSelect.value === 'custom';
        customField.hidden = !custom;
        const name = custom ? customFontInput.value.trim() : fontSelect.value;
        sample.style.fontFamily = name === 'system' || !name ? SYSTEM_FONT_STACK : `"${name}", ${SYSTEM_FONT_STACK}`;
    };

    fontSelect.addEventListener('change', () => {
        if (fontSelect.value === 'custom') customFontInput.focus();
        else customFontInput.value = '';
        update();
    });
    customFontInput.addEventListener('input', update);
    update();
}

// ---------- Theme and title ----------

const themeColorInputs = [
    { id: 'primaryColor', prop: 'primary_color', css: '--primary-color' },
    { id: 'secondaryColor', prop: 'secondary_color', css: '--secondary-color' },
    { id: 'bgColor', prop: 'background_color', css: '--bg-color' },
    { id: 'cardColor', prop: 'card_color', css: '--card-color' },
    { id: 'textColor', prop: 'text_color', css: '--text-color' }
];

// Each color has a picker and a hex field kept in sync; both repaint this page live.
function initThemeColors() {
    themeColorInputs.forEach(({ id, prop, css }) => {
        const picker = document.getElementById(id);
        const hex = document.getElementById(id + 'Hex');
        const apply = (value) => {
            currentConfig.theme[prop] = value;
            document.documentElement.style.setProperty(css, value);
        };

        picker.addEventListener('input', () => {
            hex.value = picker.value;
            hex.classList.remove('invalid');
            apply(picker.value);
        });
        hex.addEventListener('input', () => {
            let value = hex.value.trim();
            if (value && !value.startsWith('#')) value = '#' + value;
            const valid = /^#[0-9a-f]{6}$/i.test(value);
            hex.classList.toggle('invalid', !valid);
            if (valid) {
                picker.value = value.toLowerCase();
                apply(picker.value);
            }
        });
        hex.addEventListener('blur', () => {
            hex.value = picker.value;
            hex.classList.remove('invalid');
        });
    });

    document.getElementById('title').addEventListener('input', (e) => { currentConfig.title = e.target.value; });
    document.getElementById('subtitle').addEventListener('input', (e) => { currentConfig.subtitle = e.target.value; });
}


// ---------- Save ----------

async function saveConfig() {
    if (!currentConfig) return;

    // Get font family (either from dropdown or custom input)
    const fontSelect = document.getElementById('fontFamily');
    const customFont = document.getElementById('customFont');
    let fontFamily = fontSelect.value;

    if (fontSelect.value === 'custom') {
        if (!customFont.value.trim()) {
            showSettingsTab('appearance');
            customFont.focus();
            showToast('Enter a custom font name, or pick one of the listed fonts', { error: true });
            return;
        }
        fontFamily = customFont.value.trim();
    }

    const serviceProblems = validateServices();
    const widgetProblems = validateWidgets();
    const problems = serviceProblems.concat(widgetProblems);
    if (problems.length > 0) {
        const first = problems[0];
        if (first.widget) {
            showSettingsTab('widgets');
            selectWidget(first.widget);
        } else {
            showSettingsTab('services');
            if (first.item) selectServiceItem(first.item);
        }
        const more = problems.length > 1 ? ` (and ${problems.length - 1} more)` : '';
        showToast(`Not saved: ${first.message}${more}`, { error: true });
        return;
    }

    currentConfig.title = document.getElementById('title').value;
    currentConfig.subtitle = document.getElementById('subtitle').value;

    currentConfig.theme = {
        primary_color: document.getElementById('primaryColor').value,
        secondary_color: document.getElementById('secondaryColor').value,
        background_color: document.getElementById('bgColor').value,
        card_color: document.getElementById('cardColor').value,
        text_color: document.getElementById('textColor').value,
        font_family: fontFamily,
        favicon: currentConfig.theme.favicon || '',
        favicon_name: currentConfig.theme.favicon_name || ''
    };

    // Update layout from sliders
    const layoutSlider = document.getElementById('layoutSlider');
    const cardsSlider = document.getElementById('cardsPerRowSlider');
    const widgetCols = layoutSlider ? parseInt(layoutSlider.value) : (currentConfig.layout?.widget_columns || 4);
    const cardsPerRow = cardsSlider ? parseInt(cardsSlider.value) : (currentConfig.layout?.cards_per_row || 3);
    currentConfig.layout = {
        widget_columns: widgetCols,
        service_columns: 12 - widgetCols,
        cards_per_row: cardsPerRow
    };

    try {
        const response = await fetch('/api/config', {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(currentConfig)
        });

        if (!response.ok) {
            const errorText = await response.text();
            throw new Error(errorText || 'Save failed');
        }
        const result = await response.json();
        clearDirty();
        if (result.warning) showToast(`Saved, but ${result.warning}`, { error: true });
        else showToast('Saved to config.yaml');
    } catch (error) {
        console.error('Save error:', error);
        showToast('Not saved: ' + (error.message || 'Save failed'), { error: true });
    }
}

// Clean unused assets (fonts and icons not currently in use)
async function cleanUnusedAssets() {
    if (isDirty) {
        // Icons picked since the last save aren't in config.yaml yet and would be deleted.
        showToast('Save your changes first, so newly picked icons are kept', { error: true });
        return;
    }
    if (!confirm('This will delete any downloaded fonts and icons that are not currently being used. Continue?')) {
        return;
    }

    try {
        const response = await fetch('/api/assets/clean-unused', { method: 'DELETE' });
        if (!response.ok) throw new Error('Cleanup failed');

        const result = await response.json();
        const total = result.fonts_removed + result.icons_removed;
        showToast(total === 0
            ? 'No unused assets found'
            : `Removed ${result.fonts_removed} fonts and ${result.icons_removed} icons`);
    } catch (error) {
        console.error('Clean unused assets error:', error);
        showToast('Cleanup failed', { error: true });
    }
}

// ---------------------------------------------------------------------------
// Favicon (General tab)
// ---------------------------------------------------------------------------

function openFaviconPicker() {
    IconPicker.open((path, iconName) => setFavicon(path, iconName));
}

function clearFavicon() {
    setFavicon('', '');
}

function setFavicon(path, iconName) {
    currentConfig.theme.favicon = path;
    currentConfig.theme.favicon_name = iconName;
    markDirty();
    updateFaviconPreview(path);
}

function updateFaviconPreview(path) {
    const preview = document.getElementById('favicon-preview');
    preview.innerHTML = path
        ? `<img src="${escapeHtml(path)}" alt="" class="favicon-img">`
        : '<span class="favicon-placeholder">🌐</span>';
    document.getElementById('favicon-path').textContent = path || 'No favicon set';
    document.querySelector('.favicon-clear-btn').hidden = !path;
}
