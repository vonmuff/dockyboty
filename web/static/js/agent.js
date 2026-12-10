import { apiPost } from './api.js';
import { escapeHtml } from './format.js';

function buildPresets(contextContainer) {
    const list = [];
    if (contextContainer) {
        list.push({
            label: `Что с ${contextContainer}?`,
            prompt: `Проверь статус и последние логи контейнера ${contextContainer}. Есть ли ошибки или предупреждения?`,
        });
    }
    list.push(
        {
            label: 'Состояние сервера',
            prompt: 'Дай краткую сводку состояния сервера: CPU, RAM, диск и нагрузка. Есть ли риски?',
        },
        {
            label: 'Проблемы с контейнерами',
            prompt: 'Проверь все Docker-контейнеры: есть ли остановленные, упавшие, unhealthy или с ошибками в логах?',
        },
        {
            label: 'Алерты и SSL',
            prompt: 'Проверь последние алерты, пороги мониторинга и статус SSL-сертификатов.',
        },
    );
    return list.slice(0, 4);
}

function formatToolsLabel(toolsUsed) {
    if (!Array.isArray(toolsUsed) || toolsUsed.length === 0) return '';
    const uniq = [];
    for (const t of toolsUsed) {
        if (!uniq.includes(t)) uniq.push(t);
    }
    return uniq.join(', ');
}

function renderLoadingHtml() {
    return `
        <div class="group-section">
            <div class="group-row diag-loading">
                <span class="diag-spinner" aria-hidden="true"></span>
                <div class="diag-loading-text">
                    <div class="diag-summary-text">Проверяю сервер…</div>
                    <div class="diag-meta">Собираю метрики, контейнеры и логи</div>
                </div>
            </div>
        </div>
    `;
}

function formatAgentText(text) {
    let html = escapeHtml(text || '');
    html = html.replace(/`([^`\n]+)`/g, '<code class="agent-code">$1</code>');
    html = html.replace(/\*\*([^*\n]+)\*\*/g, '<strong>$1</strong>');
    return html;
}

function renderAnswerHtml(res) {
    const metaParts = [];
    if (res.model) metaParts.push(res.model);
    if (res.steps > 0) metaParts.push(`${res.steps} ш.`);
    const toolsText = formatToolsLabel(res.tools_used);
    if (toolsText) metaParts.push(toolsText);

    return `
        <div class="group-section">
            <div class="group-row agent-answer-row">
                <div class="agent-answer">${formatAgentText(res.answer)}</div>
                ${metaParts.length > 0 ? `<div class="diag-meta mono tabular agent-meta">${escapeHtml(metaParts.join(' · '))}</div>` : ''}
            </div>
        </div>
    `;
}

function renderErrorHtml(message) {
    return `
        <div class="group-section">
            <div class="group-row diag-summary-row">
                <span class="status-dot error"></span>
                <div class="diag-summary-body">
                    <div class="diag-summary-text">Не удалось получить ответ</div>
                    <div class="diag-meta">${escapeHtml(message)}</div>
                </div>
            </div>
        </div>
    `;
}

export function openAgentSheet({ sheet, haptic, contextContainer = '' }) {
    haptic?.('light');
    const presets = buildPresets(contextContainer);

    sheet.open({
        title: 'Ops-ассистент',
        html: `
            <div class="agent-root">
                <form class="agent-form" id="agent-form">
                    <input class="text-input agent-input" id="agent-input" type="text" maxlength="1000" autocomplete="off" placeholder="Спроси о сервере или контейнерах…">
                    <button class="icon-btn agent-send-btn" id="agent-send" type="submit" aria-label="Отправить">
                        <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                            <line x1="12" y1="19" x2="12" y2="5"/><polyline points="5 12 12 5 19 12"/>
                        </svg>
                    </button>
                </form>
                <div class="agent-presets" id="agent-presets">
                    ${presets.map((p, idx) => `<button class="chip-btn agent-chip" data-idx="${idx}" type="button">${escapeHtml(p.label)}</button>`).join('')}
                </div>
                <div class="agent-output" id="agent-output"></div>
            </div>
        `,
        onMount(body) {
            const form = body.querySelector('#agent-form');
            const input = body.querySelector('#agent-input');
            const sendBtn = body.querySelector('#agent-send');
            const presetsEl = body.querySelector('#agent-presets');
            const outputEl = body.querySelector('#agent-output');
            let busy = false;

            async function submitQuestion(question) {
                const q = question.trim();
                if (!q || busy) return;
                busy = true;
                input.value = q;
                input.disabled = true;
                sendBtn.disabled = true;
                presetsEl.querySelectorAll('button').forEach((b) => { b.disabled = true; });
                outputEl.innerHTML = renderLoadingHtml();

                try {
                    const data = await apiPost('/api/ai/ask', { question: q });
                    if (!outputEl.isConnected) return;
                    if (!data || !data.result) {
                        throw new Error('Пустой ответ сервера');
                    }
                    haptic?.('success');
                    outputEl.innerHTML = renderAnswerHtml(data.result);
                } catch (err) {
                    if (!outputEl.isConnected) return;
                    haptic?.('error');
                    outputEl.innerHTML = renderErrorHtml(err.message || 'Ошибка запроса');
                } finally {
                    busy = false;
                    if (outputEl.isConnected) {
                        input.disabled = false;
                        sendBtn.disabled = false;
                        presetsEl.querySelectorAll('button').forEach((b) => { b.disabled = false; });
                    }
                }
            }

            form?.addEventListener('submit', (e) => {
                e.preventDefault();
                haptic?.('light');
                submitQuestion(input.value);
            });

            presetsEl?.addEventListener('click', (e) => {
                const btn = e.target.closest('.agent-chip');
                if (!btn) return;
                const preset = presets[Number(btn.dataset.idx)];
                if (!preset) return;
                haptic?.('selection');
                submitQuestion(preset.prompt);
            });
        },
    });
}
