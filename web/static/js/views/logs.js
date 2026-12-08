import { buildWSUrl } from '../api.js';
import { escapeHtml, formatShortISO } from '../format.js';

const MAX_LINES = 500;

export function createLogsView(container, { haptic }) {
    container.innerHTML = `
        <div class="logs-toolbar">
            <div class="logs-row">
                <select class="select-input" id="logs-select" aria-label="Контейнер">
                    <option value="">Выберите контейнер...</option>
                </select>
                <button class="btn" id="logs-pause" type="button">Пауза</button>
                <button class="btn" id="logs-clear" type="button">Очистить</button>
            </div>
            <input class="text-input" id="logs-search" type="search" placeholder="Фильтр по строкам...">
        </div>
        <div class="log-terminal" id="logs-output">
            <div class="empty-state" style="color:#9ca3af">Выберите контейнер для просмотра live-логов</div>
        </div>
    `;

    const selectEl = container.querySelector('#logs-select');
    const pauseBtn = container.querySelector('#logs-pause');
    const clearBtn = container.querySelector('#logs-clear');
    const searchEl = container.querySelector('#logs-search');
    const outputEl = container.querySelector('#logs-output');

    let active = false;
    let selectedId = '';
    let paused = false;
    let ws = null;
    let buffer = [];

    function closeStream() {
        if (ws) {
            ws.close();
            ws = null;
        }
    }

    function renderAll() {
        const query = searchEl.value.trim().toLowerCase();
        const filtered = query
            ? buffer.filter((l) => l.message.toLowerCase().includes(query))
            : buffer;

        if (filtered.length === 0) {
            outputEl.innerHTML = `<div class="empty-state" style="color:#9ca3af">${selectedId ? 'Нет строк' : 'Выберите контейнер для просмотра live-логов'}</div>`;
            return;
        }

        outputEl.innerHTML = filtered.map(formatLineHtml).join('');
        scrollToBottom();
    }

    function formatLineHtml(line) {
        const cls = line.stream === 'stderr' ? 'log-line stderr' : 'log-line';
        const ts = line.ts ? `<span class="log-ts">${escapeHtml(formatShortISO(line.ts))}</span>` : '';
        return `<div class="${cls}">${ts}${escapeHtml(line.message)}</div>`;
    }

    function scrollToBottom() {
        outputEl.scrollTop = outputEl.scrollHeight;
    }

    function appendLine(line) {
        buffer.push(line);
        if (buffer.length > MAX_LINES) {
            buffer.shift();
        }
        if (paused) return;

        const query = searchEl.value.trim().toLowerCase();
        if (query && !line.message.toLowerCase().includes(query)) return;

        const nearBottom = (outputEl.scrollHeight - outputEl.scrollTop - outputEl.clientHeight) < 60;
        if (outputEl.querySelector('.empty-state')) {
            outputEl.innerHTML = '';
        }
        outputEl.insertAdjacentHTML('beforeend', formatLineHtml(line));
        while (outputEl.childElementCount > MAX_LINES) {
            outputEl.firstElementChild?.remove();
        }
        if (nearBottom) scrollToBottom();
    }

    function connectStream() {
        closeStream();
        if (!active || !selectedId) return;

        buffer = [];
        outputEl.innerHTML = `<div class="empty-state" style="color:#9ca3af">Подключение к потоку логов...</div>`;

        const url = buildWSUrl(`/ws/logs/${encodeURIComponent(selectedId)}?tail=150&follow=1`);
        const sock = new WebSocket(url);
        ws = sock;

        sock.addEventListener('message', (ev) => {
            if (ws !== sock) return;
            try {
                const msg = JSON.parse(ev.data);
                if (msg.type === 'log' && msg.line) {
                    appendLine(msg.line);
                } else if (msg.type === 'error') {
                    appendLine({ stream: 'stderr', message: `[stream error] ${msg.error}` });
                } else if (msg.type === 'eof') {
                    appendLine({ stream: 'stdout', message: '--- конец потока ---' });
                }
            } catch {
                // ignore
            }
        });
    }

    selectEl.addEventListener('change', () => {
        selectedId = selectEl.value;
        paused = false;
        pauseBtn.textContent = 'Пауза';
        connectStream();
    });

    pauseBtn.addEventListener('click', () => {
        haptic('light');
        paused = !paused;
        pauseBtn.textContent = paused ? 'Продолжить' : 'Пауза';
        pauseBtn.classList.toggle('warning', paused);
        if (!paused) renderAll();
    });

    clearBtn.addEventListener('click', () => {
        haptic('light');
        buffer = [];
        renderAll();
    });

    searchEl.addEventListener('input', renderAll);

    return {
        setContainers(list) {
            const prev = selectedId || selectEl.value;
            selectEl.innerHTML = `<option value="">Выберите контейнер...</option>` + list.map((c) => (
                `<option value="${escapeHtml(c.id)}">${escapeHtml(c.name)} (${escapeHtml(c.state)})</option>`
            )).join('');
            if (prev && list.some((c) => c.id === prev)) {
                selectEl.value = prev;
                selectedId = prev;
            } else if (!selectedId && list.length > 0) {
                selectedId = list[0].id;
                selectEl.value = selectedId;
            }
        },
        selectContainer(id) {
            selectedId = id;
            selectEl.value = id;
            paused = false;
            pauseBtn.textContent = 'Пауза';
            pauseBtn.classList.remove('warning');
            if (active) connectStream();
        },
        setActive(isActive) {
            active = isActive;
            if (active) {
                connectStream();
            } else {
                closeStream();
            }
        },
        refresh() {
            if (active) connectStream();
        },
    };
}
