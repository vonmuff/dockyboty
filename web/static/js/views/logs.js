import { buildWSUrl } from '../api.js';
import { escapeHtml, formatShortISO } from '../format.js';

const MAX_LINES = 500;
const ERROR_RE = /(?:level=error|"level"\s*:\s*"(?:error|fatal|panic)"|\b(?:error|fatal|panic|critical|exception|traceback)\b)/i;
const WARN_RE = /(?:level=warn|"level"\s*:\s*"warn(?:ing)?"|\b(?:warn|warning)\b)/i;
const INFO_RE = /(?:level=info|"level"\s*:\s*"info"|\binfo\b)/i;

function detectLevel(line) {
    const msg = line.message || '';
    if (ERROR_RE.test(msg)) return 'error';
    if (WARN_RE.test(msg)) return 'warn';
    if (line.stream === 'stderr') return 'warn';
    if (INFO_RE.test(msg)) return 'info';
    return 'normal';
}

async function copyText(text) {
    if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
        return;
    }
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    document.execCommand('copy');
    ta.remove();
}

export function createLogsView(container, { haptic, toast }) {
    container.innerHTML = `
        <div class="logs-toolbar">
            <div class="logs-row">
                <select class="select-input" id="logs-select" aria-label="Контейнер">
                    <option value="">Выберите контейнер...</option>
                </select>
                <button class="btn" id="logs-pause" type="button">Пауза</button>
            </div>
            <div class="logs-row">
                <input class="text-input" id="logs-search" type="search" placeholder="Фильтр по строкам...">
                <button class="btn" id="logs-copy" type="button" title="Копировать">Копир.</button>
                <button class="btn" id="logs-clear" type="button" title="Очистить">Очист.</button>
            </div>
            <div class="filter-row logs-level-row" id="logs-levels">
                <button class="chip-btn active" data-level="all" type="button">Все</button>
                <button class="chip-btn" data-level="error" type="button">Ошибки <span class="mono" id="cnt-log-err">0</span></button>
                <button class="chip-btn" data-level="warn" type="button">Warn <span class="mono" id="cnt-log-warn">0</span></button>
            </div>
        </div>
        <div class="log-terminal-wrap">
            <div class="log-terminal" id="logs-output">
                <div class="empty-state" style="color:#9ca3af">Выберите контейнер для просмотра live-логов</div>
            </div>
            <button class="log-scroll-btn" id="logs-scroll-bottom" type="button" aria-label="Вниз">
                <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                    <path d="M12 5v14m0 0l-5-5m5 5l5-5"/>
                </svg>
                Вниз
            </button>
        </div>
    `;

    const selectEl = container.querySelector('#logs-select');
    const pauseBtn = container.querySelector('#logs-pause');
    const copyBtn = container.querySelector('#logs-copy');
    const clearBtn = container.querySelector('#logs-clear');
    const searchEl = container.querySelector('#logs-search');
    const levelsEl = container.querySelector('#logs-levels');
    const errCountEl = container.querySelector('#cnt-log-err');
    const warnCountEl = container.querySelector('#cnt-log-warn');
    const outputEl = container.querySelector('#logs-output');
    const scrollBtn = container.querySelector('#logs-scroll-bottom');

    let active = false;
    let selectedId = '';
    let paused = false;
    let levelFilter = 'all';
    let ws = null;
    let buffer = [];

    function closeStream() {
        if (ws) {
            ws.close();
            ws = null;
        }
    }

    function updateCounters() {
        let errs = 0;
        let warns = 0;
        for (const item of buffer) {
            if (item.level === 'error') errs++;
            else if (item.level === 'warn') warns++;
        }
        errCountEl.textContent = String(errs);
        warnCountEl.textContent = String(warns);
    }

    function matchesFilters(item) {
        if (levelFilter === 'error' && item.level !== 'error') return false;
        if (levelFilter === 'warn' && item.level !== 'warn' && item.level !== 'error') return false;
        const query = searchEl.value.trim().toLowerCase();
        if (query && !item.message.toLowerCase().includes(query)) return false;
        return true;
    }

    function getFilteredLines() {
        return buffer.filter(matchesFilters);
    }

    function formatLineHtml(item) {
        const cls = `log-line lvl-${item.level}`;
        const ts = item.ts ? `<span class="log-ts">${escapeHtml(formatShortISO(item.ts))}</span>` : '';
        return `<div class="${cls}">${ts}${escapeHtml(item.message)}</div>`;
    }

    function updateScrollBtn() {
        const distFromBottom = outputEl.scrollHeight - outputEl.scrollTop - outputEl.clientHeight;
        scrollBtn.classList.toggle('visible', distFromBottom > 80);
    }

    function scrollToBottom(smooth = false) {
        if (smooth) {
            outputEl.scrollTo({ top: outputEl.scrollHeight, behavior: 'smooth' });
        } else {
            outputEl.scrollTop = outputEl.scrollHeight;
        }
        updateScrollBtn();
    }

    function renderAll() {
        updateCounters();
        const filtered = getFilteredLines();
        if (filtered.length === 0) {
            outputEl.innerHTML = `<div class="empty-state" style="color:#9ca3af">${selectedId ? 'Нет строк по фильтру' : 'Выберите контейнер для просмотра live-логов'}</div>`;
            scrollBtn.classList.remove('visible');
            return;
        }

        outputEl.innerHTML = filtered.map(formatLineHtml).join('');
        scrollToBottom(false);
    }

    function appendLine(rawLine) {
        const item = { ...rawLine, level: detectLevel(rawLine) };
        buffer.push(item);
        if (buffer.length > MAX_LINES) {
            buffer.shift();
        }
        updateCounters();
        if (paused || !matchesFilters(item)) return;

        const nearBottom = (outputEl.scrollHeight - outputEl.scrollTop - outputEl.clientHeight) < 60;
        if (outputEl.querySelector('.empty-state')) {
            outputEl.innerHTML = '';
        }
        outputEl.insertAdjacentHTML('beforeend', formatLineHtml(item));
        while (outputEl.childElementCount > MAX_LINES) {
            outputEl.firstElementChild?.remove();
        }
        if (nearBottom) {
            scrollToBottom(false);
        } else {
            updateScrollBtn();
        }
    }

    function connectStream() {
        closeStream();
        if (!active || !selectedId) return;

        buffer = [];
        updateCounters();
        outputEl.innerHTML = `<div class="empty-state" style="color:#9ca3af">Подключение к потоку логов...</div>`;
        scrollBtn.classList.remove('visible');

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

    outputEl.addEventListener('scroll', updateScrollBtn, { passive: true });

    scrollBtn.addEventListener('click', () => {
        haptic?.('light');
        scrollToBottom(true);
    });

    levelsEl.addEventListener('click', (e) => {
        const btn = e.target.closest('.chip-btn');
        if (!btn) return;
        haptic?.('selection');
        levelFilter = btn.dataset.level;
        levelsEl.querySelectorAll('.chip-btn').forEach((b) => b.classList.toggle('active', b === btn));
        renderAll();
    });

    selectEl.addEventListener('change', () => {
        selectedId = selectEl.value;
        paused = false;
        pauseBtn.textContent = 'Пауза';
        pauseBtn.classList.remove('warning');
        connectStream();
    });

    pauseBtn.addEventListener('click', () => {
        haptic?.('light');
        paused = !paused;
        pauseBtn.textContent = paused ? 'Продолжить' : 'Пауза';
        pauseBtn.classList.toggle('warning', paused);
        if (!paused) renderAll();
    });

    copyBtn.addEventListener('click', async () => {
        const lines = getFilteredLines();
        if (lines.length === 0) {
            toast?.('Нечего копировать');
            return;
        }
        const text = lines.map((l) => (l.ts ? `${formatShortISO(l.ts)} ${l.message}` : l.message)).join('\n');
        try {
            await copyText(text);
            haptic?.('success');
            toast?.(`Скопировано ${lines.length} строк`);
        } catch {
            haptic?.('error');
            toast?.('Не удалось скопировать');
        }
    });

    clearBtn.addEventListener('click', () => {
        haptic?.('light');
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
