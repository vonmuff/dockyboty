import { apiGet, apiPost, createReconnectingWS } from '../api.js';
import { LiveChart } from '../chart.js';
import { escapeHtml, formatBytes, formatRate, formatTime, formatUptime } from '../format.js';

export function createServerView(container, { sheet, toast, onConnectionStatus, onHostInfo, haptic }) {
    container.innerHTML = `
        <div class="range-bar" id="srv-range-bar" role="tablist" aria-label="Интервал графиков">
            <button class="range-btn active" data-range="live" type="button" role="tab" aria-selected="true">Live</button>
            <button class="range-btn" data-range="1h" type="button" role="tab" aria-selected="false">1ч</button>
            <button class="range-btn" data-range="12h" type="button" role="tab" aria-selected="false">12ч</button>
            <button class="range-btn" data-range="24h" type="button" role="tab" aria-selected="false">24ч</button>
        </div>

        <article class="card metric-card">
            <div class="metric-head">
                <span class="metric-head-title">CPU</span>
                <div class="metric-head-right" id="slot-cpu">
                    <span class="metric-primary" id="srv-cpu">—%</span>
                    <span class="metric-scrub-pill" id="scrub-cpu"></span>
                </div>
            </div>
            <canvas class="chart-canvas" id="chart-cpu"></canvas>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">Load Avg</span>
                    <span class="metric-row-val" id="srv-load-row">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">Cores</span>
                    <span class="metric-row-val c-muted" id="srv-cores">—</span>
                </div>
            </div>
        </article>

        <article class="card metric-card">
            <div class="metric-head">
                <span class="metric-head-title">Memory</span>
                <div class="metric-head-right" id="slot-ram">
                    <span class="metric-primary" id="srv-ram-used">—</span>
                    <span class="metric-scrub-pill" id="scrub-ram"></span>
                </div>
            </div>
            <canvas class="chart-canvas" id="chart-ram"></canvas>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">Available</span>
                    <span class="metric-row-val" id="srv-ram-avail">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">Swap</span>
                    <span class="metric-row-val c-muted" id="srv-swap">—</span>
                </div>
            </div>
        </article>

        <article class="card metric-card">
            <div class="metric-head">
                <span class="metric-head-title">Network</span>
                <div class="metric-head-right" id="slot-net">
                    <span class="metric-scrub-pill" id="scrub-net"></span>
                </div>
            </div>
            <canvas class="chart-canvas" id="chart-net"></canvas>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="legend-dot pink"></span>
                        Download
                    </span>
                    <span class="metric-row-val" id="srv-net-rx">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="legend-dot purple"></span>
                        Upload
                    </span>
                    <span class="metric-row-val" id="srv-net-tx">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">Total</span>
                    <span class="metric-row-val c-muted" id="srv-net-total">—</span>
                </div>
            </div>
        </article>

        <article class="card metric-card">
            <div class="metric-head">
                <span class="metric-head-title">Disk /</span>
                <span class="metric-primary" id="srv-disk-pct">—%</span>
            </div>
            <div class="progress-track metric-disk-bar">
                <div class="progress-fill" id="bar-disk" style="width:0%"></div>
            </div>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">Used</span>
                    <span class="metric-row-val" id="srv-disk-used">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">Free</span>
                    <span class="metric-row-val c-muted" id="srv-disk-free">—</span>
                </div>
                <button class="metric-row metric-action-row" id="srv-docker-storage" type="button">
                    <span class="metric-row-left">Docker-хранилище</span>
                    <span class="metric-row-val c-muted metric-chevron">Очистка ›</span>
                </button>
            </div>
        </article>
    `;

    const els = {
        cpu: container.querySelector('#srv-cpu'),
        loadRow: container.querySelector('#srv-load-row'),
        cores: container.querySelector('#srv-cores'),
        ramUsed: container.querySelector('#srv-ram-used'),
        ramAvail: container.querySelector('#srv-ram-avail'),
        swap: container.querySelector('#srv-swap'),
        netRx: container.querySelector('#srv-net-rx'),
        netTx: container.querySelector('#srv-net-tx'),
        netTotal: container.querySelector('#srv-net-total'),
        barDisk: container.querySelector('#bar-disk'),
        diskPct: container.querySelector('#srv-disk-pct'),
        diskUsed: container.querySelector('#srv-disk-used'),
        diskFree: container.querySelector('#srv-disk-free'),
        slotCpu: container.querySelector('#slot-cpu'),
        slotRam: container.querySelector('#slot-ram'),
        slotNet: container.querySelector('#slot-net'),
        scrubCpu: container.querySelector('#scrub-cpu'),
        scrubRam: container.querySelector('#scrub-ram'),
        scrubNet: container.querySelector('#scrub-net'),
    };

    const rangeBarEl = container.querySelector('#srv-range-bar');
    const dockerStorageBtn = container.querySelector('#srv-docker-storage');

    function openDockerStorageSheet() {
        if (!sheet) return;
        haptic?.('light');

        const renderBody = (rootEl, df) => {
            const unused = df.unused_images_count || 0;
            const reclaimable = df.images_reclaimable || 0;
            let pruneArmed = false;

            rootEl.innerHTML = `
                <div class="detail-list">
                    <div class="detail-row">
                        <span class="detail-key">Образы</span>
                        <span class="detail-val tabular">${escapeHtml(formatBytes(df.images_size || 0))} · ${df.images_count || 0} шт.</span>
                    </div>
                    <div class="detail-row">
                        <span class="detail-key">Старые образы</span>
                        <span class="detail-val tabular${unused > 0 ? ' c-warn' : ' c-muted'}">${escapeHtml(formatBytes(reclaimable))} · ${unused} шт.</span>
                    </div>
                    <div class="detail-row">
                        <span class="detail-key">Контейнеры</span>
                        <span class="detail-val tabular">${escapeHtml(formatBytes(df.containers_size || 0))}</span>
                    </div>
                    <div class="detail-row">
                        <span class="detail-key">Тома (Volumes)</span>
                        <span class="detail-val tabular">${escapeHtml(formatBytes(df.volumes_size || 0))}</span>
                    </div>
                    <div class="detail-row">
                        <span class="detail-key">Build Cache</span>
                        <span class="detail-val tabular">${escapeHtml(formatBytes(df.build_cache_size || 0))}</span>
                    </div>
                </div>
                <div class="sheet-actions">
                    <button class="btn ${unused > 0 ? 'warning' : ''} full" id="act-prune-images" type="button" ${unused === 0 ? 'disabled' : ''}>
                        ${unused > 0 ? `Очистить старые образы (${escapeHtml(formatBytes(reclaimable))})` : 'Неиспользуемых образов нет'}
                    </button>
                </div>
            `;

            const pruneBtn = rootEl.querySelector('#act-prune-images');
            pruneBtn?.addEventListener('click', async () => {
                if (!pruneArmed) {
                    pruneArmed = true;
                    haptic?.('warning');
                    pruneBtn.textContent = 'Точно удалить старые образы?';
                    pruneBtn.classList.remove('warning');
                    pruneBtn.classList.add('danger');
                    return;
                }
                pruneBtn.disabled = true;
                pruneBtn.textContent = 'Очищаю…';
                try {
                    const res = await apiPost('/api/docker/prune/images');
                    const r = res?.result || {};
                    haptic?.('success');
                    toast?.(`Освобождено ${formatBytes(r.space_reclaimed || 0)} (${r.deleted_count || 0} обр.)`);
                    await loadDf(rootEl);
                } catch (err) {
                    haptic?.('error');
                    toast?.(`Ошибка: ${err.message}`);
                    pruneArmed = false;
                    pruneBtn.disabled = false;
                    pruneBtn.classList.remove('danger');
                    pruneBtn.classList.add('warning');
                    pruneBtn.textContent = 'Повторить очистку';
                }
            });
        };

        const loadDf = async (rootEl) => {
            try {
                const res = await apiGet('/api/docker/df');
                if (!rootEl.isConnected) return;
                renderBody(rootEl, res?.disk_usage || {});
            } catch (err) {
                if (!rootEl.isConnected) return;
                rootEl.innerHTML = `
                    <div class="group-section">
                        <div class="group-row diag-summary-row">
                            <span class="status-dot error"></span>
                            <div class="diag-summary-body">
                                <div class="diag-summary-text">Не удалось получить данные Docker</div>
                                <div class="diag-meta">${escapeHtml(err.message)}</div>
                            </div>
                        </div>
                    </div>
                `;
            }
        };

        sheet.open({
            title: 'Хранилище Docker',
            html: `
                <div id="docker-df-root">
                    <div class="group-section">
                        <div class="group-row diag-loading">
                            <span class="diag-spinner" aria-hidden="true"></span>
                            <div class="diag-loading-text">
                                <div class="diag-summary-text">Считаю объём образов и томов…</div>
                            </div>
                        </div>
                    </div>
                </div>
            `,
            onMount(body) {
                const rootEl = body.querySelector('#docker-df-root');
                if (rootEl) loadDf(rootEl);
            },
        });
    }

    dockerStorageBtn?.addEventListener('click', openDockerStorageSheet);

    let liveHistory = [];
    let rangeHistory = [];
    let currentRange = 'live';
    const maxHistory = 180;
    let active = true;
    let revealed = false;
    const cards = Array.from(container.querySelectorAll('.metric-card'));

    function activeHistory() {
        return currentRange === 'live' ? liveHistory : rangeHistory;
    }

    function revealCharts() {
        if (revealed) return;
        revealed = true;
        requestAnimationFrame(() => {
            cards.forEach((c) => c.classList.add('ready'));
        });
    }

    function isVisible() {
        return active && !document.hidden;
    }

    function stopCharts() {
        cpuChart.stopLoop();
        ramChart.stopLoop();
        netChart.stopLoop();
    }

    function sampleAtOffset(offsetFromEnd) {
        const src = activeHistory();
        if (offsetFromEnd === null || offsetFromEnd < 0 || src.length === 0) return null;
        const idx = src.length - 1 - offsetFromEnd;
        return idx >= 0 && idx < src.length ? src[idx] : null;
    }

    function setScrubPill(slotEl, pillEl, text) {
        if (!text) {
            slotEl.classList.remove('scrubbing');
            pillEl.classList.remove('visible');
            return;
        }
        pillEl.textContent = text;
        slotEl.classList.add('scrubbing');
        pillEl.classList.add('visible');
    }

    const cpuChart = new LiveChart(container.querySelector('#chart-cpu'), {
        colorVar: '--accent',
        maxVal: 100,
        windowSize: 48,
        thresholds: { warn: 75, crit: 90 },
        haptic,
        onScrub(offset) {
            const snap = sampleAtOffset(offset);
            setScrubPill(els.slotCpu, els.scrubCpu, snap ? `${formatTime(snap.ts)} · ${snap.cpu_percent.toFixed(1)}%` : '');
        },
    });
    const ramChart = new LiveChart(container.querySelector('#chart-ram'), {
        colorVar: '--blue',
        maxVal: 100,
        windowSize: 48,
        thresholds: { warn: 75, crit: 90 },
        haptic,
        onScrub(offset) {
            const snap = sampleAtOffset(offset);
            setScrubPill(els.slotRam, els.scrubRam, snap ? `${formatTime(snap.ts)} · ${formatBytes(snap.mem_used)} (${snap.mem_percent.toFixed(1)}%)` : '');
        },
    });
    const netChart = new LiveChart(container.querySelector('#chart-net'), {
        colorVar: '--pink',
        secondaryColorVar: '--purple',
        autoScale: true,
        minScale: 16 * 1024,
        windowSize: 48,
        peakFormatter: (v) => `peak ${formatRate(v)}`,
        haptic,
        onScrub(offset) {
            const snap = sampleAtOffset(offset);
            setScrubPill(els.slotNet, els.scrubNet, snap ? `${formatTime(snap.ts)} · ↓${formatRate(snap.net_rx_bytes_sec)} ↑${formatRate(snap.net_tx_bytes_sec)}` : '');
        },
    });

    function applyLevelColor(el, pct) {
        el.classList.remove('c-warn', 'c-crit');
        if (pct >= 90) el.classList.add('c-crit');
        else if (pct >= 75) el.classList.add('c-warn');
    }

    function renderSnapshot(snap) {
        if (!snap) return;
        onHostInfo?.({
            hostname: snap.hostname || 'host',
            uptime: formatUptime(snap.uptime_sec),
        });

        els.cpu.textContent = `${snap.cpu_percent.toFixed(1)}%`;
        applyLevelColor(els.cpu, snap.cpu_percent);
        els.loadRow.textContent = `${snap.load1.toFixed(2)} · ${snap.load5.toFixed(2)} · ${snap.load15.toFixed(2)}`;
        els.cores.textContent = `${snap.cpu_cores} vCPU`;

        els.ramUsed.textContent = `${formatBytes(snap.mem_used)} · ${snap.mem_percent.toFixed(1)}%`;
        applyLevelColor(els.ramUsed, snap.mem_percent);
        els.ramAvail.textContent = `${formatBytes(snap.mem_available)} / ${formatBytes(snap.mem_total)}`;
        els.swap.textContent = snap.swap_total > 0
            ? `${formatBytes(snap.swap_used)} / ${formatBytes(snap.swap_total)}`
            : 'off';

        els.netRx.textContent = formatRate(snap.net_rx_bytes_sec);
        els.netTx.textContent = formatRate(snap.net_tx_bytes_sec);
        els.netTotal.textContent = `↓${formatBytes(snap.net_rx_total)} ↑${formatBytes(snap.net_tx_total)}`;

        const diskPct = Math.max(0, Math.min(100, Number(snap.disk_percent) || 0));
        els.diskPct.textContent = `${diskPct.toFixed(1)}%`;
        applyLevelColor(els.diskPct, diskPct);
        els.barDisk.style.width = `${diskPct}%`;
        els.barDisk.classList.toggle('crit', diskPct >= 90);
        els.barDisk.classList.toggle('warn', diskPct >= 75 && diskPct < 90);
        els.diskUsed.textContent = formatBytes(snap.disk_used);
        els.diskFree.textContent = `${formatBytes(snap.disk_free)} / ${formatBytes(snap.disk_total)}`;
    }

    function redrawCharts(animate = false) {
        if (!isVisible()) return;
        const src = activeHistory();
        const isLive = currentRange === 'live';
        // In static history modes use src.length - 1 so padWindow(winSize + 1) matches real samples without a fake left zero.
        const winSize = isLive ? 48 : Math.max(2, Math.min(144, src.length > 1 ? src.length - 1 : 12));
        cpuChart.windowSize = winSize;
        ramChart.windowSize = winSize;
        netChart.windowSize = winSize;

        const doAnim = animate && isLive;
        cpuChart.setData(src.map((s) => s.cpu_percent), [], { animate: doAnim });
        ramChart.setData(src.map((s) => s.mem_percent), [], { animate: doAnim });
        netChart.setData(
            src.map((s) => s.net_rx_bytes_sec),
            src.map((s) => s.net_tx_bytes_sec),
            { animate: doAnim }
        );
    }

    async function loadRange(rangeKey) {
        try {
            const res = await apiGet(`/api/metrics?range=${encodeURIComponent(rangeKey)}`);
            if (currentRange !== rangeKey) return;
            rangeHistory = Array.isArray(res.history) ? res.history : [];
            redrawCharts(false);
        } catch {
            // keep existing chart data on transient error
        }
    }

    rangeBarEl.addEventListener('click', (e) => {
        const btn = e.target.closest('.range-btn');
        if (!btn) return;
        const nextRange = btn.dataset.range;
        if (!nextRange || nextRange === currentRange) return;
        haptic?.('selection');
        currentRange = nextRange;
        rangeBarEl.querySelectorAll('.range-btn').forEach((b) => {
            const isAct = b === btn;
            b.classList.toggle('active', isAct);
            b.setAttribute('aria-selected', String(isAct));
        });
        if (currentRange === 'live') {
            redrawCharts(false);
        } else {
            loadRange(currentRange);
        }
    });

    const ws = createReconnectingWS('/ws/metrics', {
        onStatus: onConnectionStatus,
        onMessage(msg) {
            if (msg.type === 'init') {
                liveHistory = Array.isArray(msg.history) ? msg.history.slice(-maxHistory) : [];
                renderSnapshot(msg.current || liveHistory[liveHistory.length - 1]);
                if (currentRange === 'live') {
                    redrawCharts(false);
                } else {
                    loadRange(currentRange);
                }
                revealCharts();
            } else if (msg.type === 'tick' && msg.snapshot) {
                liveHistory.push(msg.snapshot);
                if (liveHistory.length > maxHistory) liveHistory.shift();
                renderSnapshot(msg.snapshot);
                if (currentRange === 'live') {
                    redrawCharts(true);
                }
                revealCharts();
            }
        },
    });

    const handleResize = () => redrawCharts(false);
    const handleVisibility = () => {
        if (isVisible()) {
            requestAnimationFrame(() => redrawCharts(false));
        } else {
            stopCharts();
        }
    };
    window.addEventListener('resize', handleResize);
    document.addEventListener('visibilitychange', handleVisibility);

    return {
        setActive(next) {
            active = Boolean(next);
            if (isVisible()) {
                requestAnimationFrame(() => redrawCharts(false));
            } else {
                stopCharts();
            }
        },
        redraw: () => redrawCharts(false),
        refresh: () => (currentRange === 'live' ? redrawCharts(false) : loadRange(currentRange)),
        destroy() {
            stopCharts();
            ws.close();
            window.removeEventListener('resize', handleResize);
            document.removeEventListener('visibilitychange', handleVisibility);
        },
    };
}
