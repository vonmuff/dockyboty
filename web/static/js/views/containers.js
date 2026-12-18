import { apiGet, apiPost } from '../api.js';
import { openDiagnosisSheet } from '../diagnosis.js';
import { escapeHtml, formatBytes } from '../format.js';
import { createTopologyView } from '../topology.js';

function formatImageName(image) {
    if (!image) return '—';
    if (image.startsWith('sha256:') && image.length > 19) {
        return `${image.slice(0, 19)}…`;
    }
    return image;
}

function parseHealthFromStatus(status) {
    if (!status) return { text: '', health: '' };
    const match = status.match(/\s*\((healthy|unhealthy|health:\s*starting)\)\s*$/i);
    if (!match) return { text: status, health: '' };
    const raw = match[1].toLowerCase();
    const health = raw.includes('starting') ? 'starting' : raw;
    return {
        text: status.slice(0, match.index).trim(),
        health,
    };
}

export function createContainersView(container, { sheet, haptic, toast, isAIEnabled, onOpenLogs, onListUpdated }) {
    container.innerHTML = `
        <div class="containers-toolbar">
            <div class="filter-row" id="cnt-filters">
                <button class="chip-btn active" data-filter="all" type="button">Все <span class="mono" id="cnt-all">0</span></button>
                <button class="chip-btn" data-filter="running" type="button">Running <span class="mono" id="cnt-run">0</span></button>
                <button class="chip-btn" data-filter="stopped" type="button">Stopped <span class="mono" id="cnt-stop">0</span></button>
            </div>
            <div class="view-switch" id="cnt-view-switch" role="tablist" aria-label="Режим отображения">
                <button class="view-switch-btn active" data-mode="list" type="button" role="tab" aria-selected="true" aria-label="Список" title="Список">
                    <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
                        <line x1="8" y1="6" x2="21" y2="6"/><line x1="8" y1="12" x2="21" y2="12"/><line x1="8" y1="18" x2="21" y2="18"/>
                        <circle cx="4" cy="6" r="1"/><circle cx="4" cy="12" r="1"/><circle cx="4" cy="18" r="1"/>
                    </svg>
                </button>
                <button class="view-switch-btn" data-mode="topology" type="button" role="tab" aria-selected="false" aria-label="Схема топологии" title="Схема">
                    <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                        <circle cx="12" cy="4" r="2.2"/><circle cx="5" cy="19" r="2.2"/><circle cx="19" cy="19" r="2.2"/>
                        <path d="M12 6.2V11m0 0L6.5 17.2M12 11l5.5 6.2"/>
                    </svg>
                </button>
            </div>
        </div>
        <div class="stack-list" id="cnt-list">
            <div class="group-section">
                ${Array.from({ length: 3 }, () => `
                    <div class="group-row skeleton-row">
                        <div class="skeleton-left">
                            <div class="skel skel-dot"></div>
                            <div class="skel-stack">
                                <div class="skel skel-line"></div>
                                <div class="skel skel-line short"></div>
                            </div>
                        </div>
                        <div class="skel skel-pill"></div>
                    </div>
                `).join('')}
            </div>
        </div>
        <div class="topo-wrap" id="cnt-topology" hidden></div>
    `;

    const filtersEl = container.querySelector('#cnt-filters');
    const viewSwitchEl = container.querySelector('#cnt-view-switch');
    const countAllEl = container.querySelector('#cnt-all');
    const countRunEl = container.querySelector('#cnt-run');
    const countStopEl = container.querySelector('#cnt-stop');
    const listEl = container.querySelector('#cnt-list');
    const topologyEl = container.querySelector('#cnt-topology');

    let containers = [];
    let statsById = {};
    let filter = 'all';
    let viewMode = 'list';
    let loaded = false;

    const topologyView = createTopologyView(topologyEl, {
        haptic,
        onSelectContainer(id) {
            const c = containers.find((item) => item.id === id);
            if (c) openContainerSheet(c);
        },
    });

    filtersEl.addEventListener('click', (e) => {
        const btn = e.target.closest('.chip-btn');
        if (!btn) return;
        haptic('selection');
        filter = btn.dataset.filter;
        filtersEl.querySelectorAll('.chip-btn').forEach((b) => b.classList.toggle('active', b === btn));
        render();
    });

    viewSwitchEl.addEventListener('click', (e) => {
        const btn = e.target.closest('.view-switch-btn');
        if (!btn || btn.dataset.mode === viewMode) return;
        haptic('selection');
        viewMode = btn.dataset.mode;
        viewSwitchEl.querySelectorAll('.view-switch-btn').forEach((b) => {
            const active = b === btn;
            b.classList.toggle('active', active);
            b.setAttribute('aria-selected', String(active));
        });
        listEl.hidden = viewMode !== 'list';
        topologyEl.hidden = viewMode !== 'topology';
        if (viewMode === 'list') {
            topologyView.resetSelection();
        }
        render();
    });

    function renderRow(c) {
        const { text: cleanStatus, health } = parseHealthFromStatus(c.status);
        let dotClass = '';
        if (health === 'unhealthy' || c.state === 'dead') {
            dotClass = 'dead';
        } else if (c.state === 'restarting' || c.state === 'paused' || health === 'starting') {
            dotClass = 'warn';
        } else if (c.state === 'running') {
            dotClass = 'running';
        }

        let flagHtml = '';
        if (health === 'unhealthy') {
            flagHtml = `<span class="container-flag crit">unhealthy</span>`;
        } else if (health === 'starting') {
            flagHtml = `<span class="container-flag warn">starting</span>`;
        }

        const imageText = formatImageName(c.image);
        const metaText = cleanStatus ? `${imageText} · ${cleanStatus}` : imageText;

        const st = c.state === 'running' ? statsById[c.id] : null;
        let rightHtml = '';
        if (c.state === 'running') {
            if (st) {
                rightHtml = `
                    <div class="container-right mono tabular">
                        <span class="container-mem">${escapeHtml(formatBytes(st.mem_usage))}</span>
                        <span class="container-cpu">${st.cpu_percent.toFixed(1)}%</span>
                    </div>
                `;
            }
        } else {
            rightHtml = `
                <div class="container-right">
                    <span class="container-state-text${c.state === 'dead' ? ' c-crit' : ''}">${escapeHtml(c.state)}</span>
                </div>
            `;
        }

        return `
            <div class="group-row container-row" data-id="${escapeHtml(c.id)}" role="button" tabindex="0">
                <div class="container-left">
                    <span class="status-dot ${dotClass}"></span>
                    <div class="container-info">
                        <div class="container-name-line">
                            <span class="container-name">${escapeHtml(c.name)}</span>
                            ${flagHtml}
                        </div>
                        <div class="container-meta" title="${escapeHtml(c.image)}">${escapeHtml(metaText)}</div>
                    </div>
                </div>
                ${rightHtml}
            </div>
        `;
    }

    function render() {
        const runningCount = containers.filter((c) => c.state === 'running').length;
        countAllEl.textContent = String(containers.length);
        countRunEl.textContent = String(runningCount);
        countStopEl.textContent = String(containers.length - runningCount);

        const filtered = containers.filter((c) => {
            if (filter === 'running') return c.state === 'running';
            if (filter === 'stopped') return c.state !== 'running';
            return true;
        });

        if (viewMode === 'topology') {
            topologyView.update(filtered, statsById);
            return;
        }

        if (filtered.length === 0) {
            listEl.innerHTML = `<div class="empty-state">Контейнеры не найдены</div>`;
            return;
        }

        const hasComposeGroups = filtered.some((c) => Boolean(c.compose_project));
        if (!hasComposeGroups) {
            listEl.innerHTML = `<div class="group-section">${filtered.map(renderRow).join('')}</div>`;
            return;
        }

        const groups = new Map();
        for (const c of filtered) {
            const key = c.compose_project || 'Прочие';
            if (!groups.has(key)) groups.set(key, []);
            groups.get(key).push(c);
        }

        const sections = [];
        for (const [project, items] of groups.entries()) {
            sections.push(`
                <div class="compose-group">
                    <div class="section-label compose-group-head">
                        <span>${escapeHtml(project)}</span>
                        <span class="mono tabular">${items.length}</span>
                    </div>
                    <div class="group-section">
                        ${items.map(renderRow).join('')}
                    </div>
                </div>
            `);
        }
        listEl.innerHTML = sections.join('');
    }

    listEl.addEventListener('click', (e) => {
        const row = e.target.closest('.container-row');
        if (!row) return;
        const c = containers.find((item) => item.id === row.dataset.id);
        if (c) openContainerSheet(c);
    });

    async function openContainerSheet(c) {
        haptic('light');
        let detail = c;
        try {
            const res = await apiGet(`/api/containers/${encodeURIComponent(c.id)}`);
            if (res.container) detail = { ...c, ...res.container };
        } catch {
            // fallback to list summary
        }

        const isRunning = detail.state === 'running';
        const st = isRunning ? statsById[detail.id] : null;
        const ports = (detail.ports && detail.ports.length > 0) ? detail.ports.join(', ') : '—';
        const networks = (detail.networks && detail.networks.length > 0) ? detail.networks.join(', ') : '—';
        const memLimit = detail.memory_limit > 0 ? formatBytes(detail.memory_limit) : 'без лимита';
        const compose = detail.compose_project ? `${detail.compose_project}/${detail.compose_service || ''}` : '—';
        const liveStatsRows = st
            ? `<div class="detail-row"><span class="detail-key">CPU</span><span class="detail-val tabular">${st.cpu_percent.toFixed(1)}%</span></div>
               <div class="detail-row"><span class="detail-key">RAM</span><span class="detail-val tabular">${escapeHtml(formatBytes(st.mem_usage))}${st.mem_percent > 0 ? ` (${st.mem_percent.toFixed(1)}%)` : ''}</span></div>`
            : '';

        const aiEnabled = Boolean(isAIEnabled?.());
        const logsActionHtml = aiEnabled
            ? `<button class="btn primary" id="act-logs" type="button">Live-логи</button>
               <button class="btn" id="act-analyze" type="button">Разобрать</button>`
            : `<button class="btn primary full" id="act-logs" type="button">Открыть live-логи</button>`;

        let stopArmed = false;

        sheet.open({
            title: detail.name,
            html: `
                <div class="detail-list">
                    <div class="detail-row"><span class="detail-key">ID</span><span class="detail-val">${escapeHtml(detail.short_id)}</span></div>
                    <div class="detail-row"><span class="detail-key">Образ</span><span class="detail-val">${escapeHtml(formatImageName(detail.image))}</span></div>
                    <div class="detail-row"><span class="detail-key">Статус</span><span class="detail-val">${escapeHtml(detail.status || detail.state)}</span></div>
                    ${liveStatsRows}
                    <div class="detail-row"><span class="detail-key">Health</span><span class="detail-val">${escapeHtml(detail.health || '—')}</span></div>
                    <div class="detail-row"><span class="detail-key">Рестарты</span><span class="detail-val">${detail.restart_count ?? 0}${detail.oom_killed ? ' · OOM' : ''}</span></div>
                    <div class="detail-row"><span class="detail-key">Лимит RAM</span><span class="detail-val">${escapeHtml(memLimit)}</span></div>
                    <div class="detail-row"><span class="detail-key">Порты</span><span class="detail-val">${escapeHtml(ports)}</span></div>
                    <div class="detail-row"><span class="detail-key">Сети</span><span class="detail-val">${escapeHtml(networks)}</span></div>
                    <div class="detail-row"><span class="detail-key">Compose</span><span class="detail-val">${escapeHtml(compose)}</span></div>
                </div>
                <div class="sheet-actions">
                    ${logsActionHtml}
                    ${isRunning
                        ? `<button class="btn warning" id="act-restart" type="button">Restart</button>
                           <button class="btn danger" id="act-stop" type="button">Stop</button>`
                        : `<button class="btn primary full" id="act-start" type="button">Start</button>`
                    }
                </div>
            `,
            onMount(body) {
                body.querySelector('#act-logs')?.addEventListener('click', () => {
                    haptic('light');
                    sheet.close();
                    onOpenLogs?.(detail.id);
                });

                body.querySelector('#act-analyze')?.addEventListener('click', () => {
                    openDiagnosisSheet({
                        sheet,
                        haptic,
                        containerId: detail.id,
                        containerName: detail.name,
                    });
                });

                async function runAction(action, btn) {
                    btn.disabled = true;
                    try {
                        await apiPost(`/api/containers/${encodeURIComponent(detail.id)}/${action}`);
                        haptic('success');
                        toast(`${detail.name}: ${action}`);
                        sheet.close();
                        await refresh();
                    } catch (err) {
                        haptic('error');
                        toast(`Ошибка: ${err.message}`);
                        btn.disabled = false;
                    }
                }

                body.querySelector('#act-start')?.addEventListener('click', (e) => runAction('start', e.currentTarget));
                body.querySelector('#act-restart')?.addEventListener('click', (e) => runAction('restart', e.currentTarget));

                const stopBtn = body.querySelector('#act-stop');
                stopBtn?.addEventListener('click', () => {
                    if (!stopArmed) {
                        stopArmed = true;
                        haptic('warning');
                        stopBtn.textContent = 'Точно Stop?';
                        return;
                    }
                    runAction('stop', stopBtn);
                });
            },
        });
    }

    async function refreshStats() {
        try {
            const res = await apiGet('/api/containers/stats');
            if (res && res.stats) {
                statsById = res.stats;
                render();
            }
        } catch {
            // non-fatal: keep list rendered even if stats fail
        }
    }

    async function refresh() {
        try {
            const res = await apiGet('/api/containers');
            containers = Array.isArray(res.containers) ? res.containers : [];
            loaded = true;
            render();
            onListUpdated?.(containers);
            refreshStats();
        } catch (err) {
            const errHtml = `<div class="empty-state">Docker недоступен: ${escapeHtml(err.message)}</div>`;
            listEl.innerHTML = errHtml;
            topologyEl.innerHTML = errHtml;
        }
    }

    function ensureLoaded() {
        if (!loaded) refresh();
    }

    function openAnalyzePicker() {
        if (containers.length === 0) {
            toast?.('Нет контейнеров для разбора');
            return;
        }
        if (containers.length === 1) {
            openDiagnosisSheet({
                sheet,
                haptic,
                containerId: containers[0].id,
                containerName: containers[0].name,
            });
            return;
        }
        haptic('light');
        sheet.open({
            title: 'Разобрать логи',
            html: `
                <div class="group-section" id="diag-pick-list">
                    ${containers.map((c) => {
                        const { text: cleanStatus, health } = parseHealthFromStatus(c.status);
                        let dotClass = '';
                        if (health === 'unhealthy' || c.state === 'dead') dotClass = 'dead';
                        else if (c.state === 'restarting' || c.state === 'paused' || health === 'starting') dotClass = 'warn';
                        else if (c.state === 'running') dotClass = 'running';
                        const sub = cleanStatus ? `${formatImageName(c.image)} · ${cleanStatus}` : formatImageName(c.image);
                        return `
                            <div class="group-row diag-pick-row" data-id="${escapeHtml(c.id)}" role="button" tabindex="0">
                                <div class="container-left">
                                    <span class="status-dot ${dotClass}"></span>
                                    <div class="container-info">
                                        <div class="container-name">${escapeHtml(c.name)}</div>
                                        <div class="container-meta">${escapeHtml(sub)}</div>
                                    </div>
                                </div>
                            </div>
                        `;
                    }).join('')}
                </div>
            `,
            onMount(body) {
                body.querySelector('#diag-pick-list')?.addEventListener('click', (e) => {
                    const row = e.target.closest('.diag-pick-row');
                    if (!row) return;
                    const picked = containers.find((item) => item.id === row.dataset.id);
                    if (!picked) return;
                    openDiagnosisSheet({
                        sheet,
                        haptic,
                        containerId: picked.id,
                        containerName: picked.name,
                    });
                });
            },
        });
    }

    return { refresh, ensureLoaded, openAnalyzePicker };
}
