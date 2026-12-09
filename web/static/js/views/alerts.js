import { apiGet } from '../api.js';
import { escapeHtml, formatTime } from '../format.js';

export function createAlertsView(container, { onCountChange }) {
    container.innerHTML = `
        <div class="section-label">Пороги мониторинга</div>
        <div class="group-section rules-strip" id="alerts-rules">
            <div class="rule-cell"><div class="rule-label">RAM</div><div class="rule-val mono tabular">—</div></div>
            <div class="rule-cell"><div class="rule-label">Диск</div><div class="rule-val mono tabular">—</div></div>
            <div class="rule-cell"><div class="rule-label">Cooldown</div><div class="rule-val mono tabular">—</div></div>
        </div>

        <div id="ssl-section" hidden>
            <div class="section-label">SSL-сертификаты</div>
            <div class="group-section" id="ssl-list"></div>
        </div>

        <div class="section-label">Последние события</div>
        <div id="alerts-list">
            <div class="group-section">
                ${Array.from({ length: 2 }, () => `
                    <div class="group-row skeleton-row">
                        <div class="skel-stack">
                            <div class="skel skel-line"></div>
                            <div class="skel skel-line wide short"></div>
                        </div>
                    </div>
                `).join('')}
            </div>
        </div>
    `;

    const rulesEl = container.querySelector('#alerts-rules');
    const sslSection = container.querySelector('#ssl-section');
    const sslList = container.querySelector('#ssl-list');
    const listEl = container.querySelector('#alerts-list');

    async function refresh() {
        try {
            const res = await apiGet('/api/alerts');
            const rules = res.rules || {};
            const alerts = Array.isArray(res.alerts) ? res.alerts : [];
            const ssl = Array.isArray(res.ssl) ? res.ssl : [];

            const cooldownMin = rules.cooldown_sec ? `${Math.round(rules.cooldown_sec / 60)}m` : '0m';
            rulesEl.innerHTML = `
                <div class="rule-cell"><div class="rule-label">RAM</div><div class="rule-val mono tabular">${rules.ram_threshold ?? 90}%</div></div>
                <div class="rule-cell"><div class="rule-label">Диск</div><div class="rule-val mono tabular">${rules.disk_threshold ?? 85}%</div></div>
                <div class="rule-cell"><div class="rule-label">Cooldown</div><div class="rule-val mono tabular">${cooldownMin}</div></div>
            `;

            if (ssl.length > 0) {
                sslSection.hidden = false;
                sslList.innerHTML = ssl.map((s) => {
                    const dotClass = s.error ? 'dead' : (s.ok ? 'online' : 'warn');
                    const daysClass = s.error ? 'c-crit' : (s.ok ? '' : 'c-warn');
                    const label = s.error ? 'ошибка' : `${s.days_left} дн.`;
                    const sub = s.error || (s.expires_at ? `до ${s.expires_at.slice(0, 10)}` : '');
                    return `
                        <div class="group-row ssl-row">
                            <div class="ssl-left">
                                <span class="status-dot ${dotClass}"></span>
                                <div class="ssl-info">
                                    <div class="ssl-domain">${escapeHtml(s.domain)}</div>
                                    ${sub ? `<div class="ssl-sub">${escapeHtml(sub)}</div>` : ''}
                                </div>
                            </div>
                            <span class="ssl-days mono tabular ${daysClass}">${escapeHtml(label)}</span>
                        </div>
                    `;
                }).join('');
            } else {
                sslSection.hidden = true;
            }

            onCountChange?.(alerts.length);

            if (alerts.length === 0) {
                listEl.innerHTML = `
                    <div class="group-section">
                        <div class="group-row calm-row">
                            <div class="calm-left">
                                <span class="status-dot online"></span>
                                <span class="calm-text">Активных алертов нет</span>
                            </div>
                            <span class="calm-meta">Мониторинг активен</span>
                        </div>
                    </div>
                `;
                return;
            }

            listEl.innerHTML = `
                <div class="group-section">
                    ${alerts.map((a) => {
                        const sev = a.severity || 'warning';
                        const dotClass = sev === 'critical'
                            ? 'error'
                            : (sev === 'recovery' ? 'online' : (sev === 'info' ? '' : 'warn'));
                        return `
                            <div class="group-row alert-row">
                                <div class="alert-head">
                                    <div class="alert-title-wrap">
                                        <span class="status-dot ${dotClass}"></span>
                                        <span class="alert-title">${escapeHtml(a.title)}</span>
                                    </div>
                                    <span class="alert-time mono tabular">${escapeHtml(formatTime(a.ts))}</span>
                                </div>
                                <div class="alert-msg">${escapeHtml(a.message)}</div>
                            </div>
                        `;
                    }).join('')}
                </div>
            `;
        } catch (err) {
            listEl.innerHTML = `<div class="empty-state">Не удалось загрузить алерты: ${escapeHtml(err.message)}</div>`;
        }
    }

    refresh();
    return { refresh };
}
