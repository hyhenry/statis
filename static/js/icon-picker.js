// Icon picker modal: search the dashboard-icons library or upload an image.
//
//   IconPicker.open((path, iconName) => { ... })
//
// opens the picker; the callback gets the chosen icon's local path (e.g.
// /icons/plex.svg) and its library name ('' for uploads). IconPicker.upload
// is also used directly by the service editor's Upload tab.

const IconPicker = (() => {
    const CDN_PREVIEW_BASE = 'https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/svg';
    const MAX_SHOWN = 100;
    const UPLOAD_TYPES = ['image/svg+xml', 'image/png', 'image/jpeg', 'image/gif', 'image/webp'];
    const UPLOAD_EXTS = ['.svg', '.png', '.jpg', '.jpeg', '.gif', '.webp'];
    const MAX_UPLOAD_BYTES = 5 * 1024 * 1024;

    let onPick = null;     // callback for the current opening
    let library = null;    // every icon name, loaded on first open
    let searchTimer = null;

    const el = (id) => document.getElementById(id);
    const isOpen = () => el('icon-picker-modal')?.style.display === 'block';

    function open(callback) {
        onPick = callback;
        el('icon-picker-modal').style.display = 'block';
        const search = el('icon-search');
        search.value = '';
        search.focus();
        if (library) showIcons(library);
        else loadLibrary();
    }

    function close() {
        el('icon-picker-modal').style.display = 'none';
        onPick = null;
    }

    async function loadLibrary() {
        el('icon-grid').innerHTML = '<div class="icon-picker-loading">Loading icons...</div>';
        try {
            const response = await fetch('/api/icons/search');
            if (!response.ok) throw new Error(`HTTP ${response.status}`);
            library = (await response.json()).icons || [];
            showIcons(filterLibrary(el('icon-search').value));
        } catch (err) {
            el('icon-grid').innerHTML = '<div class="icon-picker-loading">Failed to load icons</div>';
            el('icon-count').textContent = 'Error loading icons';
        }
    }

    function filterLibrary(query) {
        const q = query.trim().toLowerCase();
        return q ? library.filter((name) => name.includes(q)) : library;
    }

    function showIcons(names) {
        const grid = el('icon-grid');
        el('icon-count').textContent = names === library
            ? `${library.length} icons available`
            : `${names.length} icons found`;

        if (names.length === 0) {
            grid.innerHTML = '<div class="icon-picker-loading">No icons found</div>';
            return;
        }
        const tiles = names.slice(0, MAX_SHOWN).map((name) => `
            <div class="icon-picker-item" data-icon="${escapeHtml(name)}" title="${escapeHtml(name)}">
                <img src="${CDN_PREVIEW_BASE}/${encodeURIComponent(name)}.svg" alt="" loading="lazy">
                <span>${escapeHtml(name.length > 12 ? name.substring(0, 10) + '...' : name)}</span>
            </div>`);
        if (names.length > MAX_SHOWN) {
            tiles.push(`<div class="icon-grid-message">Showing first ${MAX_SHOWN} of ${names.length} results. Use search to narrow down.</div>`);
        }
        grid.innerHTML = tiles.join('');
    }

    // Download the chosen library icon to the server, then hand it over.
    async function pickLibraryIcon(tile) {
        const name = tile.dataset.icon;
        tile.classList.add('selected');
        try {
            const response = await fetch('/api/icons/download', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ name, format: 'svg' }),
            });
            if (!response.ok) throw new Error('Failed to download icon');
            finish((await response.json()).path, name);
        } catch (err) {
            tile.classList.remove('selected');
            showToast('Failed to download icon. Please try again.', { error: true });
        }
    }

    async function pickUpload(file) {
        const dropzone = el('icon-upload-dropzone');
        dropzone.classList.add('uploading');
        try {
            finish(await upload(file), '');
        } catch (err) {
            showToast(err.message || 'Upload failed', { error: true });
        } finally {
            dropzone.classList.remove('uploading');
        }
    }

    function finish(path, iconName) {
        const callback = onPick;
        close();
        if (callback) callback(path, iconName);
    }

    /**
     * Upload an image and return the path it is served at. Throws an Error
     * with a readable message if the file is rejected.
     */
    async function upload(file) {
        const ext = '.' + file.name.split('.').pop().toLowerCase();
        if (!UPLOAD_TYPES.includes(file.type) && !UPLOAD_EXTS.includes(ext)) {
            throw new Error('Invalid file type. Allowed: SVG, PNG, JPG, GIF, WebP');
        }
        if (file.size > MAX_UPLOAD_BYTES) {
            throw new Error('File too large. Maximum size is 5MB.');
        }
        const form = new FormData();
        form.append('icon', file);
        const response = await fetch('/api/icons/upload', { method: 'POST', body: form });
        if (!response.ok) throw new Error((await response.text()) || 'Upload failed');
        return (await response.json()).path;
    }

    // Wire up the modal once.
    document.addEventListener('DOMContentLoaded', () => {
        const modal = el('icon-picker-modal');
        if (!modal) return;

        modal.addEventListener('click', (e) => {
            if (e.target === modal || e.target.closest('[data-close-icon-picker]')) close();
        });
        document.addEventListener('keydown', (e) => {
            if (e.key === 'Escape' && isOpen()) close();
        });

        el('icon-search').addEventListener('input', (e) => {
            clearTimeout(searchTimer);
            searchTimer = setTimeout(() => {
                if (library) showIcons(filterLibrary(e.target.value));
            }, 150);
        });
        el('icon-grid').addEventListener('click', (e) => {
            const tile = e.target.closest('.icon-picker-item');
            if (tile && !tile.classList.contains('selected')) pickLibraryIcon(tile);
        });
        // Broken previews hide themselves (image errors don't bubble).
        el('icon-grid').addEventListener('error', (e) => {
            if (e.target.tagName === 'IMG') e.target.style.display = 'none';
        }, true);

        const dropzone = el('icon-upload-dropzone');
        const fileInput = el('icon-upload-input');
        dropzone.addEventListener('dragover', (e) => {
            e.preventDefault();
            dropzone.classList.add('dragover');
        });
        dropzone.addEventListener('dragleave', () => dropzone.classList.remove('dragover'));
        dropzone.addEventListener('drop', (e) => {
            e.preventDefault();
            dropzone.classList.remove('dragover');
            if (e.dataTransfer.files.length) pickUpload(e.dataTransfer.files[0]);
        });
        fileInput.addEventListener('change', () => {
            if (fileInput.files.length) pickUpload(fileInput.files[0]);
            fileInput.value = ''; // so picking the same file again still fires
        });
    });

    return { open, close, isOpen, upload };
})();
