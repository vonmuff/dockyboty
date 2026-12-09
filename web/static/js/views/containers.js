import { apiGet, apiPost } from '../api.js';
import { escapeHtml, formatBytes } from '../format.js';

export function createContainersView(container, { sheet, haptic, toast, onOpenLogs, onListUpdated }) {
    container.innerHTML = `
        <div class="filter-row" id="cnt-filters">
            <button class="chip-btn active" data-filter="all" type="button">Все</button>
            <button class="chip-btn" data-filter="running" type="button">Running</button>
            <button class="chip-btn" data-filter="stopped" type="button">Stopped</button>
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

    function render() {
        const filtered = containers.filter((c) => {
            if (filter === 'running') return c.state === 'running';
            if (filter === 'stopped') return c.state !== 'running';
            return true;
        });

        if (filtered.length === 0) {
            listEl.innerHTML = `<div class="empty-state">Контейнеры не найдены</div>`;
            return;
        }

        listEl.innerHTML = filtered.map((c) => {
            const stateClass = c.state === 'running' ? 'running' : (c.state === 'dead' ? 'crit' : '');
            const dotClass = c.state === 'running' ? 'running' : (c.state === 'restarting' || c.state === 'paused' ? 'restarting' : (c.state === 'dead' ? 'dead' : ''));
            const st = c.state === 'running' ? statsById[c.id] : null;
            const statsHtml = st
                ? `<div class="container-stats">
                       <span class="c-blue">${escapeHtml(formatBytes(st.mem_usage))}</span>
                       <span class="c-muted">·</span>
                       <span class="c-accent">${st.cpu_percent.toFixed(1)}% CPU</span>
                   </div>`
                : '';
            return `
                <article class="container-card" data-id="${escapeHtml(c.id)}">
                    <div class="container-left">
                        <span class="state-dot ${dotClass}"></span>
                        <div class="container-info">
                            <div class="container-name">${escapeHtml(c.name)}</div>
                            <div class="container-image">${escapeHtml(c.image)}</div>
                            <div class="container-status">${escapeHtml(c.status)}</div>
                            ${statsHtml}
                        </div>
                    </div>
                    <span class="state-pill ${stateClass}">${escapeHtml(c.state)}</span>
                </article>
            `;
        }).join('');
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
                    <div class="detail-row"><span class="detail-key">Образ</span><span class="detail-val">${escapeHtml(detail.image)}</span></div>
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
