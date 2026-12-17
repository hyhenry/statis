// Services editor: compact rows grouped by section, a side panel for editing
// one service, drag-and-drop reordering and undoable deletes.
//
// Works directly on currentConfig.services (defined in settings.js). Items are
// tracked by object reference rather than by index, so reordering never breaks
// a handler. Depends on: editor-ui.js (h, svgIcon, field, ...), settings.js
// (currentConfig, markDirty, showToast) and icon-picker.js (IconPicker).

const servicesUI = {
    selected: null,              // the item object open in the side panel
    collapsed: new WeakSet(),    // section objects that are collapsed
    iconModes: new WeakMap(),    // item -> 'library' | 'upload' | 'emoji' | 'url'
    filter: '',
    drag: null                   // { type: 'item', item } or { type: 'section', section }
};

function serviceIconTile(item, className) {
    const tile = h('span', { className, 'aria-hidden': 'true' });
    if (item.icon) {
        tile.append(h('img', { src: item.icon, alt: '', loading: 'lazy' }));
    } else {
        tile.append(h('span', { className: 'svc-tile-text' }, item.icon_text || '🔗'));
    }
    return tile;
}

function serviceCountLabel(n) {
    return n + (n === 1 ? ' service' : ' services');
}

// ---------- Lookup ----------

function findServiceItem(item) {
    const sections = currentConfig.services;
    for (let si = 0; si < sections.length; si++) {
        const ii = sections[si].items.indexOf(item);
        if (ii >= 0) return { section: sections[si], si, ii };
    }
    return null;
}

function getIconMode(item) {
    if (!servicesUI.iconModes.has(item)) {
        let mode = 'library';
        if (item.icon && /^https?:\/\//i.test(item.icon) && !item.icon_name) mode = 'url';
        else if (!item.icon && item.icon_text) mode = 'emoji';
        servicesUI.iconModes.set(item, mode);
    }
    return servicesUI.iconModes.get(item);
}

// ---------- List rendering ----------

function renderServicesEditor() {
    const list = document.getElementById('services-list');
    if (!list || !currentConfig) return;

    const query = servicesUI.filter.trim().toLowerCase();
    const matches = (item) => !query ||
        [item.name, item.url, item.description].some((v) => (v || '').toLowerCase().includes(query));

    list.replaceChildren();
    currentConfig.services.forEach((section, si) => {
        const visible = section.items.filter(matches);
        if (query && visible.length === 0) return;
        list.append(renderSection(section, si, visible, !!query));
    });

    if (currentConfig.services.length === 0) {
        list.append(h('div', { className: 'services-empty' }, 'No sections yet. Add a section, then add your services to it.'));
    } else if (query && list.children.length === 0) {
        list.append(h('div', { className: 'services-empty' }, `No services match "${servicesUI.filter.trim()}".`));
    }

    const total = currentConfig.services.reduce((n, s) => n + s.items.length, 0);
    const sectionCount = currentConfig.services.length;
    document.getElementById('services-summary').textContent =
        `${sectionCount} ${sectionCount === 1 ? 'section' : 'sections'} · ${serviceCountLabel(total)}`;

    const toggleAll = document.getElementById('toggle-all-sections');
    const allCollapsed = sectionCount > 0 && currentConfig.services.every((s) => servicesUI.collapsed.has(s));
    toggleAll.textContent = allCollapsed ? 'Expand all' : 'Collapse all';
    toggleAll.disabled = !!query || sectionCount === 0;
}

function renderSection(section, si, visibleItems, filtering) {
    const open = filtering || !servicesUI.collapsed.has(section);
    const card = h('section', { className: 'svc-section', 'aria-label': section.name || 'Untitled section' });

    const header = h('div', { className: 'svc-section-header' },
        h('span', {
            className: 'drag-handle',
            title: 'Drag to reorder section',
            onMousedown: () => { card.draggable = true; },
            onMouseup: () => { card.draggable = false; }
        }, svgIcon('grip')),
        h('button', {
            type: 'button',
            className: 'icon-btn chevron' + (open ? ' open' : ''),
            'aria-expanded': String(open),
            'aria-label': (open ? 'Collapse ' : 'Expand ') + (section.name || 'section'),
            disabled: filtering,
            onClick: () => {
                if (servicesUI.collapsed.has(section)) servicesUI.collapsed.delete(section);
                else servicesUI.collapsed.add(section);
                renderServicesEditor();
            }
        }, svgIcon('chevron')),
        h('input', {
            type: 'text',
            className: 'svc-section-name',
            value: section.name,
            placeholder: 'Section name',
            'aria-label': 'Section name',
            onInput: (e) => {
                section.name = e.target.value;
                markDirty();
                refreshSectionSelect();
            }
        }),
        h('span', { className: 'svc-count' }, serviceCountLabel(section.items.length)),
        h('span', { className: 'toolbar-spacer' }),
        h('button', { type: 'button', className: 'btn-ghost btn-sm', 'aria-label': 'Add service to ' + (section.name || 'section'), onClick: () => addItem(section) },
            svgIcon('plus'), h('span', { className: 'btn-label' }, 'Service')),
        iconButton('trash', 'Delete section ' + (section.name || ''), () => removeSection(section), { className: 'danger' })
    );
    card.append(header);

    if (open) {
        visibleItems.forEach((item) => card.append(renderServiceRow(section, item)));
        if (section.items.length === 0) {
            card.append(h('div', { className: 'svc-empty' }, 'No services yet. Drag one here or add a new one.'));
        }
    }

    attachSectionDrag(card, section);
    return card;
}

function renderServiceRow(section, item) {
    const ii = section.items.indexOf(item);
    const name = item.name || 'Untitled service';
    const row = h('div', { className: 'svc-row' + (item === servicesUI.selected ? ' is-selected' : '') });

    row.append(
        h('span', {
            className: 'drag-handle',
            title: 'Drag to reorder or move to another section',
            onMousedown: () => { row.draggable = true; },
            onMouseup: () => { row.draggable = false; }
        }, svgIcon('grip')),
        serviceIconTile(item, 'svc-tile'),
        h('button', {
            type: 'button',
            className: 'svc-name' + (item.name ? '' : ' missing'),
            onClick: () => selectServiceItem(item)
        }, name),
        h('span', { className: 'svc-url' + (item.url ? '' : ' missing') }, item.url || 'No URL'),
        h('span', { className: 'svc-desc' }, item.description || ''),
        h('div', { className: 'svc-actions' },
            iconButton('up', 'Move ' + name + ' up', () => moveItemBy(item, -1), { disabled: ii === 0 }),
            iconButton('down', 'Move ' + name + ' down', () => moveItemBy(item, 1), { disabled: ii === section.items.length - 1 }),
            iconButton('edit', 'Edit ' + name, () => selectServiceItem(item), { className: 'hide-sm' }),
            iconButton('copy', 'Duplicate ' + name, () => duplicateItem(item), { className: 'hide-sm' }),
            iconButton('trash', 'Delete ' + name, () => removeItem(item), { className: 'danger' })
        )
    );

    attachRowDrag(row, section, item);
    return row;
}

// ---------- Drag and drop ----------

function attachRowDrag(row, section, item) {
    row.addEventListener('dragstart', (e) => {
        e.stopPropagation();
        servicesUI.drag = { type: 'item', item };
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', item.name || '');
        row.classList.add('dragging');
    });
    row.addEventListener('dragend', () => {
        row.draggable = false;
        row.classList.remove('dragging');
        servicesUI.drag = null;
        clearDropMarkers();
    });
    row.addEventListener('dragover', (e) => {
        if (servicesUI.drag?.type !== 'item') return; // sections bubble up to the card
        e.preventDefault();
        e.stopPropagation();
        clearDropMarkers();
        if (servicesUI.drag.item !== item) row.classList.add('drop-' + dropPosition(row, e));
    });
    row.addEventListener('drop', (e) => {
        if (servicesUI.drag?.type !== 'item') return;
        e.preventDefault();
        e.stopPropagation();
        const dragged = servicesUI.drag.item;
        if (dragged !== item) {
            const index = section.items.indexOf(item) + (dropPosition(row, e) === 'after' ? 1 : 0);
            moveItemTo(dragged, section, index);
        }
        clearDropMarkers();
    });
}

function attachSectionDrag(card, section) {
    card.addEventListener('dragstart', (e) => {
        servicesUI.drag = { type: 'section', section };
        e.dataTransfer.effectAllowed = 'move';
        e.dataTransfer.setData('text/plain', section.name || '');
        card.classList.add('dragging');
    });
    card.addEventListener('dragend', () => {
        card.draggable = false;
        card.classList.remove('dragging');
        servicesUI.drag = null;
        clearDropMarkers();
    });
    card.addEventListener('dragover', (e) => {
        const drag = servicesUI.drag;
        if (!drag) return;
        e.preventDefault();
        clearDropMarkers();
        if (drag.type === 'section' && drag.section !== section) {
            card.classList.add('drop-' + dropPosition(card, e));
        } else if (drag.type === 'item') {
            card.classList.add('drop-into'); // dropped on the header or empty area: append
        }
    });
    card.addEventListener('drop', (e) => {
        const drag = servicesUI.drag;
        if (!drag) return;
        e.preventDefault();
        if (drag.type === 'section' && drag.section !== section) {
            const sections = currentConfig.services;
            sections.splice(sections.indexOf(drag.section), 1);
            const index = sections.indexOf(section) + (dropPosition(card, e) === 'after' ? 1 : 0);
            sections.splice(index, 0, drag.section);
            markDirty();
            renderServicesEditor();
            refreshSectionSelect();
        } else if (drag.type === 'item') {
            moveItemTo(drag.item, section, section.items.length);
        }
        clearDropMarkers();
    });
}

// ---------- Mutations ----------

function moveItemTo(item, toSection, toIndex) {
    const from = findServiceItem(item);
    if (!from) return;
    from.section.items.splice(from.ii, 1);
    if (from.section === toSection && from.ii < toIndex) toIndex--;
    toSection.items.splice(toIndex, 0, item);
    servicesUI.collapsed.delete(toSection);
    markDirty();
    renderServicesEditor();
    if (servicesUI.selected === item) renderServiceItemEditor();
}

function moveItemBy(item, delta) {
    const loc = findServiceItem(item);
    if (!loc) return;
    const target = loc.ii + delta;
    if (target < 0 || target >= loc.section.items.length) return;
    loc.section.items.splice(loc.ii, 1);
    loc.section.items.splice(target, 0, item);
    markDirty();
    renderServicesEditor();
}

function addSection() {
    const section = { name: '', items: [] };
    currentConfig.services.push(section);
    markDirty();
    servicesUI.filter = '';
    document.getElementById('services-filter').value = '';
    renderServicesEditor();
    refreshSectionSelect();
    const inputs = document.querySelectorAll('#services-list .svc-section-name');
    inputs[inputs.length - 1]?.focus();
}

function removeSection(section) {
    const sections = currentConfig.services;
    const index = sections.indexOf(section);
    if (index < 0) return;
    sections.splice(index, 1);
    if (servicesUI.selected && section.items.includes(servicesUI.selected)) servicesUI.selected = null;
    markDirty();
    renderServicesEditor();
    renderServiceItemEditor();
    showToast(`Deleted section "${section.name || 'Untitled'}" and its ${serviceCountLabel(section.items.length)}`, {
        undo: () => {
            sections.splice(Math.min(index, sections.length), 0, section);
            renderServicesEditor();
            refreshSectionSelect();
        }
    });
}

function addItem(section) {
    const item = { name: '', url: '', icon: '', icon_name: '', icon_text: '', description: '', target: '' };
    section.items.push(item);
    servicesUI.collapsed.delete(section);
    servicesUI.iconModes.set(item, 'library');
    markDirty();
    selectServiceItem(item);
    document.getElementById('svc-edit-name')?.focus();
}

function duplicateItem(item) {
    const loc = findServiceItem(item);
    if (!loc) return;
    const copy = { ...item, name: item.name ? item.name + ' copy' : '' };
    loc.section.items.splice(loc.ii + 1, 0, copy);
    servicesUI.iconModes.set(copy, getIconMode(item));
    markDirty();
    selectServiceItem(copy);
}

function removeItem(item) {
    const loc = findServiceItem(item);
    if (!loc) return;
    loc.section.items.splice(loc.ii, 1);
    if (servicesUI.selected === item) servicesUI.selected = null;
    markDirty();
    renderServicesEditor();
    renderServiceItemEditor();
    showToast(`Deleted ${item.name || 'service'}`, {
        undo: () => {
            const section = currentConfig.services.includes(loc.section) ? loc.section : currentConfig.services[0];
            if (!section) return;
            section.items.splice(Math.min(loc.ii, section.items.length), 0, item);
            renderServicesEditor();
        }
    });
}

// ---------- Side panel ----------

function selectServiceItem(item) {
    servicesUI.selected = item;
    renderServicesEditor();
    renderServiceItemEditor();
    const panel = document.getElementById('service-panel');
    if (window.matchMedia('(max-width: 1000px)').matches) {
        panel.scrollIntoView({ block: 'start' });
    }
}

function closeServiceItemEditor() {
    servicesUI.selected = null;
    renderServicesEditor();
    renderServiceItemEditor();
}

function serviceItemToYaml(item) {
    const fields = ['name', 'url', 'icon', 'icon_name', 'icon_text', 'description', 'target'];
    return fields.map((key, i) => (i === 0 ? '- ' : '  ') + key + ': ' + yamlScalar(item[key])).join('\n');
}

function refreshSectionSelect() {
    const select = document.getElementById('svc-edit-section');
    const item = servicesUI.selected;
    if (!select || !item) return;
    const loc = findServiceItem(item);
    select.replaceChildren(...currentConfig.services.map((s, i) =>
        h('option', { value: String(i) }, s.name || 'Untitled section')));
    if (loc) select.value = String(loc.si);
}

function renderServiceItemEditor() {
    const panel = document.getElementById('service-panel');
    if (!panel) return;
    const item = servicesUI.selected;
    const loc = item && findServiceItem(item);
    if (!loc) {
        servicesUI.selected = null;
        panel.hidden = true;
        panel.replaceChildren();
        return;
    }
    panel.hidden = false;

    const preview = h('div', { className: 'edit-panel-preview' });
    const yamlPre = h('pre', {});
    const refresh = () => {
        const info = h('div', { className: 'service-info' },
            h('h5', { className: 'service-name' }, item.name || 'Untitled service'),
            item.description ? h('p', { className: 'service-desc' }, item.description) : null);
        const icon = h('div', { className: 'service-icon' },
            item.icon ? h('img', { src: item.icon, alt: '', className: 'icon-img' })
                : h('span', { className: 'icon-text' }, item.icon_text || '🔗'));
        preview.replaceChildren(h('div', { className: 'service-card' }, icon, info));
        yamlPre.textContent = serviceItemToYaml(item);
    };
    // Field edits update the model, the row and the preview, without
    // re-rendering the panel (so the focused input keeps focus).
    const update = (changes) => {
        Object.assign(item, changes);
        markDirty();
        renderServicesEditor();
        refresh();
    };

    const iconArea = h('div', { className: 'icon-source' });
    const renderIconArea = () => {
        const mode = getIconMode(item);
        const tabs = segmented('Icon source', [['library', 'Library'], ['upload', 'Upload'], ['emoji', 'Emoji'], ['url', 'URL']], mode, (m) => {
            servicesUI.iconModes.set(item, m);
            renderIconArea();
        });
        let body;
        if (mode === 'library') {
            body = h('div', { className: 'icon-current' },
                serviceIconTile(item, 'svc-tile'),
                h('span', { className: 'icon-current-path' }, item.icon_name || item.icon || 'No image icon'),
                h('button', {
                    type: 'button', className: 'btn-ghost',
                    onClick: () => {
                        const at = findServiceItem(item);
                        if (at) openIconPicker(at.si, at.ii);
                    }
                }, 'Browse'));
        } else if (mode === 'upload') {
            const fileInput = h('input', { type: 'file', accept: '.svg,.png,.jpg,.jpeg,.gif,.webp', hidden: true });
            const zone = h('button', { type: 'button', className: 'panel-dropzone', onClick: () => fileInput.click() },
                'Drop an image or click to browse', h('br'), 'SVG, PNG, JPG, GIF, WebP up to 5 MB');
            const upload = async (file) => {
                if (!file) return;
                zone.textContent = 'Uploading…';
                try {
                    const path = await IconPicker.upload(file);
                    update({ icon: path, icon_name: '', icon_text: '' });
                    servicesUI.iconModes.set(item, 'library');
                    renderIconArea();
                } catch (err) {
                    showToast(err.message || 'Upload failed', { error: true });
                    renderIconArea();
                }
            };
            fileInput.addEventListener('change', () => upload(fileInput.files[0]));
            zone.addEventListener('dragover', (e) => { e.preventDefault(); zone.classList.add('dragover'); });
            zone.addEventListener('dragleave', () => zone.classList.remove('dragover'));
            zone.addEventListener('drop', (e) => {
                e.preventDefault();
                zone.classList.remove('dragover');
                upload(e.dataTransfer.files[0]);
            });
            body = h('div', {}, zone, fileInput);
        } else if (mode === 'emoji') {
            body = field('Emoji or text', h('input', {
                type: 'text', value: item.icon_text, placeholder: 'e.g. 🎬',
                onInput: (e) => update({ icon_text: e.target.value, icon: '', icon_name: '' })
            }), 'Replaces the image icon');
        } else {
            body = field('Image URL', h('input', {
                type: 'url', value: /^https?:\/\//i.test(item.icon) ? item.icon : '',
                placeholder: 'https://example.com/icon.png',
                onInput: (e) => update({ icon: e.target.value.trim(), icon_name: '', icon_text: '' })
            }));
        }
        iconArea.replaceChildren(tabs, body);
    };

    const targetArea = h('div', {});
    const renderTargetArea = () => {
        targetArea.replaceChildren(segmented('Opens in', [['', 'New tab'], ['_self', 'Same tab']], item.target === '_blank' ? '' : item.target, (t) => {
            update({ target: t });
            renderTargetArea();
        }));
    };

    const sectionSelect = h('select', {
        id: 'svc-edit-section',
        onChange: (e) => {
            const to = currentConfig.services[Number(e.target.value)];
            if (to) moveItemTo(item, to, to.items.length);
        }
    });

    panel.replaceChildren(
        h('div', { className: 'edit-panel-head' },
            h('h4', {}, 'Edit service'),
            iconButton('close', 'Close editor', closeServiceItemEditor)),
        h('div', {}, h('span', { className: 'field-label' }, 'Preview'), preview),
        field('Name', h('input', {
            id: 'svc-edit-name', type: 'text', value: item.name, placeholder: 'e.g. Plex',
            onInput: (e) => update({ name: e.target.value })
        })),
        field('URL', h('input', {
            type: 'url', value: item.url, placeholder: 'https://service.local',
            onInput: (e) => update({ url: e.target.value.trim() })
        })),
        field('Description', h('input', {
            type: 'text', value: item.description, placeholder: 'Optional, shown under the name',
            onInput: (e) => update({ description: e.target.value })
        })),
        h('div', {}, h('span', { className: 'field-label' }, 'Icon'), iconArea),
        h('div', { className: 'field-row' },
            h('div', {}, h('span', { className: 'field-label' }, 'Opens in'), targetArea),
            field('Section', sectionSelect)),
        h('details', { className: 'yaml-peek' },
            h('summary', {}, 'YAML for this service'),
            yamlPre),
        h('div', { className: 'edit-panel-foot' },
            h('button', { type: 'button', className: 'btn-ghost danger', onClick: () => removeItem(item) }, 'Delete'),
            h('span', { className: 'toolbar-spacer' }),
            h('button', { type: 'button', className: 'button', onClick: closeServiceItemEditor }, 'Done'))
    );

    refresh();
    renderIconArea();
    renderTargetArea();
    refreshSectionSelect();
}

// Called by IconPicker after a library pick or an upload in the modal.
function applyPickedServiceIcon(sectionIndex, itemIndex, iconPath, iconName) {
    const item = currentConfig.services[sectionIndex]?.items[itemIndex];
    if (!item) return;
    item.icon = iconPath;
    item.icon_name = iconName || '';
    item.icon_text = '';
    servicesUI.iconModes.set(item, 'library');
    markDirty();
    renderServicesEditor();
    if (servicesUI.selected === item) renderServiceItemEditor();
}

// Returns a list of problems that would make the saved config broken.
function validateServices() {
    const problems = [];
    currentConfig.services.forEach((section) => {
        if (!section.name.trim()) problems.push({ section, message: 'A section has no name' });
        section.items.forEach((item) => {
            if (!item.name.trim()) problems.push({ item, message: `A service in "${section.name || 'Untitled'}" has no name` });
            else if (!item.url.trim()) problems.push({ item, message: `${item.name} has no URL` });
        });
    });
    return problems;
}

function initServicesEditor() {
    const filter = document.getElementById('services-filter');
    filter.addEventListener('input', () => {
        servicesUI.filter = filter.value;
        renderServicesEditor();
    });
    document.getElementById('toggle-all-sections').addEventListener('click', () => {
        const sections = currentConfig.services;
        const allCollapsed = sections.every((s) => servicesUI.collapsed.has(s));
        sections.forEach((s) => (allCollapsed ? servicesUI.collapsed.delete(s) : servicesUI.collapsed.add(s)));
        renderServicesEditor();
    });
    renderServicesEditor();
}
