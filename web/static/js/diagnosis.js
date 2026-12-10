import { apiPost } from './api.js';
import { escapeHtml } from './format.js';

function severityDotClass(severity) {
    if (severity === 'critical') return 'error';
    if (severity === 'warning') return 'warn';
    return 'online';
}

function renderLoadingHtml() {
    return `
        <div class="diag-root" data-diag-active="1">
            <div class="group-section">
                <div class="group-row diag-loading">
                    <span class="diag-spinner" aria-hidden="true"></span>
                    <div class="diag-loading-text">
                        <div class="diag-summary-text">Анализирую логи…</div>
                        <div class="diag-meta">Проверяю метаданные контейнера и последние строки</div>
                    </div>
                </div>
            </div>
        </div>
    `;
}

function renderDiagnosisHtml(diag) {
    const dotClass = severityDotClass(diag.severity);
    const metaParts = [];
    if (diag.model) metaParts.push(diag.model);
    if (typeof diag.lines_used === 'number') metaParts.push(`${diag.lines_used} строк`);
    if (diag.cached) metaParts.push('кэш');
    const metaHtml = metaParts.length > 0
        ? `<div class="diag-meta mono tabular">${escapeHtml(metaParts.join(' · '))}</div>`
        : '';

    const causeHtml = diag.root_cause
        ? `
            <div class="section-label">Причина</div>
            <div class="group-section">
                <div class="group-row diag-cause mono">${escapeHtml(diag.root_cause)}</div>
            </div>
        `
        : '';

    const actions = Array.isArray(diag.actions) ? diag.actions.filter(Boolean) : [];
    const actionsHtml = actions.length > 0
        ? `
            <div class="section-label">Что проверить</div>
            <div class="group-section">
                ${actions.map((step, i) => `
                    <div class="group-row diag-action-row">
                        <span class="diag-step-num mono tabular">${i + 1}</span>
                        <span class="diag-step-text">${escapeHtml(step)}</span>
                    </div>
                `).join('')}
            </div>
        `
        : '';

    return `
        <div class="group-section">
            <div class="group-row diag-summary-row">
                <span class="status-dot ${dotClass}"></span>
                <div class="diag-summary-body">
                    <div class="diag-summary-text">${escapeHtml(diag.summary)}</div>
                    ${metaHtml}
                </div>
            </div>
        </div>
        ${causeHtml}
        ${actionsHtml}
    `;
}

function renderErrorHtml(message) {
    return `
        <div class="group-section">
            <div class="group-row diag-summary-row">
                <span class="status-dot error"></span>
                <div class="diag-summary-body">
                    <div class="diag-summary-text">Не удалось разобрать логи</div>
                    <div class="diag-meta">${escapeHtml(message)}</div>
                </div>
            </div>
        </div>
        <div class="sheet-actions" style="margin-top:12px">
            <button class="btn primary full" id="diag-retry" type="button">Повторить</button>
        </div>
    `;
}

export function openDiagnosisSheet({ sheet, haptic, containerId, containerName, lines = null }) {
    haptic?.('light');
    const title = containerName ? `Разбор · ${containerName}` : 'Разбор логов';

    async function run(rootEl) {
        try {
            const payload = Array.isArray(lines) && lines.length > 0 ? { lines } : undefined;
            const res = await apiPost(`/api/containers/${encodeURIComponent(containerId)}/analyze`, payload);
            if (!rootEl.isConnected) return;
            if (!res || !res.diagnosis) {
                throw new Error('Пустой ответ сервера');
            }
            haptic?.('success');
            rootEl.innerHTML = renderDiagnosisHtml(res.diagnosis);
        } catch (err) {
            if (!rootEl.isConnected) return;
            haptic?.('error');
            rootEl.innerHTML = renderErrorHtml(err.message || 'Ошибка запроса');
            rootEl.querySelector('#diag-retry')?.addEventListener('click', () => {
                haptic?.('light');
                rootEl.innerHTML = renderLoadingHtml();
                const nested = rootEl.querySelector('.diag-root') || rootEl;
                run(nested);
            });
        }
    }

    sheet.open({
        title,
        html: renderLoadingHtml(),
        onMount(body) {
            const rootEl = body.querySelector('.diag-root');
            if (rootEl) run(rootEl);
        },
    });
}
