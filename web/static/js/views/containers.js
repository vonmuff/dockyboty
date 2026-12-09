import { apiGet, apiPost } from '../api.js';
import { escapeHtml, formatBytes } from '../format.js';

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

export function createContainersView(container, { sheet, haptic, toast, onOpenLogs, onListUpdated }) {
    container.innerHTML = `
        <div class="filter-row" id="cnt-filters">
            <button class="chip-btn active" data-filter="all" type="button">Все <span class="mono" id="cnt-all">0</span></button>
            <button class="chip-btn" data-filter="running" type="button">Running <span class="mono" id="cnt-run">0</span></button>
            <button class="chip-btn" data-filter="stopped" type="button">Stopped <span class="mono" id="cnt-stop">0</span></button>
        </div>
        <div class="stack-list" id="cnt-list">
            ${Array.from({ length: 3 }, () => `
                <div class="skeleton-card">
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
    `;

    const filtersEl = container.querySelector('#cnt-filters');
    const countAllEl = container.querySelector('#cnt-all');
    const countRunEl = container.querySelector('#cnt-run');
    const countStopEl = container.querySelector('#cnt-stop');
    const listEl = container.querySelector('#cnt-list');

    let containers = [];
    let statsById = {};
    let filter = 'all';

    filtersEl.addEventListener('click', (e) => {
        const btn = e.target.closest('.chip-btn');
        if (!btn) return;
        haptic('selection');
        filter = btn.dataset.filter;
        filtersEl.querySelectorAll('.chip-btn').forEach((b) => b.classList.toggle('active', b === btn));
        render();
    });

    function renderCard(c) {
        const stateClass = c.state === 'running' ? 'running' : (c.state === 'dead' ? 'crit' : '');
        const dotClass = c.state === 'running' ? 'running' : (c.state === 'restarting' || c.state === 'paused' ? 'restarting' : (c.state === 'dead' ? 'dead' : ''));
        const { text: cleanStatus, health } = parseHealthFromStatus(c.status);
        const st = c.state === 'running' ? statsById[c.id] : null;
        const statsHtml = st
            ? `<div class="container-stats">
                   <span class="c-blue">${escapeHtml(formatBytes(st.mem_usage))}</span>
                   <span class="c-muted">·</span>
                   <span class="c-accent">${st.cpu_percent.toFixed(1)}% CPU</span>
               </div>`
            : '';

        let healthPill = '';
        if (health === 'healthy') {
            healthPill = `<span class="health-pill healthy">healthy</span>`;
        } else if (health === 'unhealthy') {
            healthPill = `<span class="health-pill unhealthy">unhealthy</span>`;
        } else if (health === 'starting') {
            healthPill = `<span class="health-pill starting">starting</span>`;
        }

        return `
            <article class="container-card" data-id="${escapeHtml(c.id)}">
                <div class="container-left">
                    <span class="state-dot ${dotClass}"></span>
                    <div class="container-info">
                        <div class="container-name">${escapeHtml(c.name)}</div>
                        <div class="container-image" title="${escapeHtml(c.image)}">${escapeHtml(formatImageName(c.image))}</div>
                        <div class="container-status">${escapeHtml(cleanStatus)}</div>
                        ${statsHtml}
                    </div>
                </div>
                <div class="container-badges">
                    <span class="state-pill ${stateClass}">${escapeHtml(c.state)}</span>
                    ${healthPill}
                </div>
            </article>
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

        if (filtered.length === 0) {
            listEl.innerHTML = `<div class="empty-state">Контейнеры не найдены</div>`;
            return;
        }

        const hasComposeGroups = filtered.some((c) => Boolean(c.compose_project));
        if (!hasComposeGroups) {
            listEl.innerHTML = filtered.map(renderCard).join('');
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
                    <div class="compose-group-head">
                        <span class="compose-group-name">${escapeHtml(project)}</span>
                        <span class="compose-group-count mono">${items.length}</span>
                    </div>
                    <div class="stack-list">
                        ${items.map(renderCard).join('')}
                    </div>
                </div>
            `);
        }
        listEl.innerHTML = sections.join('');
    }

    listEl.addEventListener('click', (e) => {
        const card = e.target.closest('.container-card');
        if (!card) return;
        const c = containers.find((item) => item.id === card.dataset.id);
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
        const memLimit = detail.memory_limit > 0 ? formatBytes(detail.memory_limit) : 'без лимита';
        const compose = detail.compose_project ? `${detail.compose_project}/${detail.compose_service || ''}` : '—';
        const liveStatsRows = st
            ? `<div class="detail-row"><span class="detail-key">CPU</span><span class="detail-val c-accent">${st.cpu_percent.toFixed(1)}%</span></div>
               <div class="detail-row"><span class="detail-key">RAM</span><span class="detail-val c-blue">${escapeHtml(formatBytes(st.mem_usage))}${st.mem_percent > 0 ? ` (${st.mem_percent.toFixed(1)}%)` : ''}</span></div>`
            : '';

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
                    <div class="detail-row"><span class="detail-key">Compose</span><span class="detail-val">${escapeHtml(compose)}</span></div>
                </div>
                <div class="sheet-actions">
                    <button class="btn primary full" id="act-logs" type="button">Открыть live-логи</button>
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
            render();
            onListUpdated?.(containers);
            refreshStats();
        } catch (err) {
            listEl.innerHTML = `<div class="empty-state">Docker недоступен: ${escapeHtml(err.message)}</div>`;
        }
    }

    refresh();

    return { refresh };
}
