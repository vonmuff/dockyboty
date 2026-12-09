import { apiGet } from '../api.js';
import { escapeHtml, formatTime } from '../format.js';

export function createAlertsView(container, { onCountChange }) {
    container.innerHTML = `
        <div class="section-head"><span class="section-title">Пороги мониторинга</span></div>
        <div class="rules-grid" id="alerts-rules">
            <div class="rule-box"><div class="rule-label">RAM</div><div class="rule-val">—</div></div>
            <div class="rule-box"><div class="rule-label">Диск</div><div class="rule-val">—</div></div>
            <div class="rule-box"><div class="rule-label">Cooldown</div><div class="rule-val">—</div></div>
        </div>

        <div id="ssl-section" hidden>
            <div class="section-head"><span class="section-title">SSL-сертификаты</span></div>
            <div class="card" id="ssl-list" style="margin-bottom:14px"></div>
        </div>

        <div class="section-head"><span class="section-title">Последние события</span></div>
        <div class="stack-list" id="alerts-list">
            ${Array.from({ length: 2 }, () => `
                <div class="skeleton-card">
                    <div class="skel-stack">
                        <div class="skel skel-line"></div>
                        <div class="skel skel-line wide short"></div>
                    </div>
                </div>
            `).join('')}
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
                <div class="rule-box"><div class="rule-label">RAM</div><div class="rule-val">${rules.ram_threshold ?? 90}%</div></div>
                <div class="rule-box"><div class="rule-label">Диск</div><div class="rule-val">${rules.disk_threshold ?? 85}%</div></div>
                <div class="rule-box"><div class="rule-label">Cooldown</div><div class="rule-val">${cooldownMin}</div></div>
            `;

            if (ssl.length > 0) {
                sslSection.hidden = false;
                sslList.innerHTML = ssl.map((s) => {
                    const pillClass = s.error ? 'crit' : (s.ok ? 'running' : 'warn');
                    const label = s.error ? 'ошибка' : `${s.days_left} дн.`;
                    return `
                        <div class="ssl-row">
                            <div>
                                <div class="container-name" style="font-size:13.5px">${escapeHtml(s.domain)}</div>
                                <div class="container-status">${escapeHtml(s.error || (s.expires_at ? `до ${s.expires_at.slice(0, 10)}` : ''))}</div>
                            </div>
                            <span class="state-pill ${pillClass}">${escapeHtml(label)}</span>
                        </div>
                    `;
                }).join('');
            } else {
                sslSection.hidden = true;
            }

            onCountChange?.(alerts.length);

            if (alerts.length === 0) {
                listEl.innerHTML = `
                    <div class="card calm-card">
                        <div class="calm-icon">
                            <svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
                                <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/>
                                <polyline points="9 12 11 14 15 10"/>
                            </svg>
                        </div>
                        <div class="calm-title">Всё спокойно</div>
                        <div class="calm-sub">Активных алертов нет — мониторинг работает</div>
                    </div>
                `;
                return;
            }

            listEl.innerHTML = alerts.map((a) => `
                <article class="alert-card ${escapeHtml(a.severity)}">
                    <div class="alert-head">
                        <span class="alert-title">${escapeHtml(a.title)}</span>
                        <span class="alert-time">${escapeHtml(formatTime(a.ts))}</span>
                    </div>
                    <div class="alert-msg">${escapeHtml(a.message)}</div>
                </article>
            `).join('');
        } catch (err) {
            listEl.innerHTML = `<div class="empty-state">Не удалось загрузить алерты: ${escapeHtml(err.message)}</div>`;
        }
    }

    refresh();
    return { refresh };
}
