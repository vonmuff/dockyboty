import { createReconnectingWS } from '../api.js';
import { LiveChart } from '../chart.js';
import { formatBytes, formatRate, formatTime, formatUptime } from '../format.js';

export function createServerView(container, { onConnectionStatus, haptic }) {
    container.innerHTML = `
        <div class="card host-banner">
            <div>
                <div class="host-name" id="srv-hostname">—</div>
                <div class="host-sub" id="srv-uptime">Uptime: —</div>
            </div>
            <div class="load-pill" id="srv-load">load —</div>
        </div>

        <article class="card metric-card">
            <div class="metric-head">
                <div class="metric-head-left">
                    <span class="metric-head-icon c-accent">
                        <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                            <rect x="4" y="4" width="16" height="16" rx="2"/><rect x="9" y="9" width="6" height="6"/>
                            <path d="M9 1v3m6-3v3M9 20v3m6-3v3M20 9h3m-3 6h3M1 9h3m-3 6h3"/>
                        </svg>
                    </span>
                    <span class="metric-head-title">CPU</span>
                </div>
                <span class="metric-scrub-pill c-accent" id="scrub-cpu"></span>
            </div>
            <canvas class="chart-canvas" id="chart-cpu"></canvas>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-accent">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 18 12 15 21 9 3 6 12 2 12"/></svg>
                        </span>
                        Usage
                    </span>
                    <span class="metric-row-val c-accent" id="srv-cpu">—%</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-muted">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/></svg>
                        </span>
                        Load Avg
                    </span>
                    <span class="metric-row-val" id="srv-load-row">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-muted">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7"/><rect x="14" y="3" width="7" height="7"/><rect x="14" y="14" width="7" height="7"/><rect x="3" y="14" width="7" height="7"/></svg>
                        </span>
                        Cores
                    </span>
                    <span class="metric-row-val c-muted" id="srv-cores">—</span>
                </div>
            </div>
        </article>

        <article class="card metric-card">
            <div class="metric-head">
                <div class="metric-head-left">
                    <span class="metric-head-icon c-blue">
                        <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                            <rect x="2" y="6" width="20" height="12" rx="2"/><path d="M6 10v4m4-4v4m4-4v4m4-4v4"/>
                        </svg>
                    </span>
                    <span class="metric-head-title">Memory</span>
                </div>
                <span class="metric-scrub-pill c-blue" id="scrub-ram"></span>
            </div>
            <canvas class="chart-canvas" id="chart-ram"></canvas>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-blue">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2v20M2 12h20"/></svg>
                        </span>
                        Used
                    </span>
                    <span class="metric-row-val c-blue" id="srv-ram-used">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-muted">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/></svg>
                        </span>
                        Available
                    </span>
                    <span class="metric-row-val" id="srv-ram-avail">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-muted">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M16 3l4 4-4 4"/><path d="M20 7H4"/><path d="M8 21l-4-4 4-4"/><path d="M4 17h16"/></svg>
                        </span>
                        Swap
                    </span>
                    <span class="metric-row-val c-muted" id="srv-swap">—</span>
                </div>
            </div>
        </article>

        <article class="card metric-card">
            <div class="metric-head">
                <div class="metric-head-left">
                    <span class="metric-head-icon c-purple">
                        <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                            <path d="M7 20V4m0 0L3 8m4-4l4 4"/><path d="M17 4v16m0 0l4-4m-4 4l-4-4"/>
                        </svg>
                    </span>
                    <span class="metric-head-title">Network</span>
                </div>
                <span class="metric-scrub-pill c-pink" id="scrub-net"></span>
            </div>
            <canvas class="chart-canvas" id="chart-net"></canvas>
            <div class="metric-rows">
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-pink">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3v12m0 0l-4-4m4 4l4-4"/><path d="M4 19h16"/></svg>
                        </span>
                        Download
                    </span>
                    <span class="metric-row-val c-pink" id="srv-net-rx">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-purple">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 15V3m0 0l-4 4m4-4l4 4"/><path d="M4 19h16"/></svg>
                        </span>
                        Upload
                    </span>
                    <span class="metric-row-val c-purple" id="srv-net-tx">—</span>
                </div>
                <div class="metric-row">
                    <span class="metric-row-left">
                        <span class="metric-row-icon c-muted">
                            <svg viewBox="0 0 24 24" width="15" height="15" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 1 0 3-6.7L3 8"/><path d="M3 3v5h5"/><path d="M12 7v5l3 2"/></svg>
                        </span>
                        Total
                    </span>
                    <span class="metric-row-val c-muted" id="srv-net-total">—</span>
                </div>
            </div>
        </article>

        <article class="card metric-card">
            <div class="metric-head">
                <div class="metric-head-left">
                    <span class="metric-head-icon c-accent">
                        <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                            <ellipse cx="12" cy="5" rx="9" ry="3"/><path d="M3 5v14c0 1.66 4 3 9 3s9-1.34 9-3V5"/><path d="M3 12c0 1.66 4 3 9 3s9-1.34 9-3"/>
                        </svg>
                    </span>
                    <span class="metric-head-title">Disk /</span>
                </div>
            </div>
            <div class="progress-track" style="margin-bottom:12px;height:6px">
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
            </div>
        </article>
    `;

    const els = {
        hostname: container.querySelector('#srv-hostname'),
        uptime: container.querySelector('#srv-uptime'),
        load: container.querySelector('#srv-load'),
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
        diskUsed: container.querySelector('#srv-disk-used'),
        diskFree: container.querySelector('#srv-disk-free'),
        scrubCpu: container.querySelector('#scrub-cpu'),
        scrubRam: container.querySelector('#scrub-ram'),
        scrubNet: container.querySelector('#scrub-net'),
    };

    let history = [];
    const maxHistory = 180;

    function sampleAtOffset(offsetFromEnd) {
        if (offsetFromEnd === null || offsetFromEnd < 0 || history.length === 0) return null;
        const idx = history.length - 1 - offsetFromEnd;
        return idx >= 0 && idx < history.length ? history[idx] : null;
    }

    function setScrubPill(el, text) {
        if (!text) {
            el.classList.remove('visible');
            return;
        }
        el.textContent = text;
        el.classList.add('visible');
    }

    const cpuChart = new LiveChart(container.querySelector('#chart-cpu'), {
        colorVar: '--accent',
        maxVal: 100,
        windowSize: 48,
        thresholds: { warn: 75, crit: 90 },
        haptic,
        onScrub(offset) {
            const snap = sampleAtOffset(offset);
            setScrubPill(els.scrubCpu, snap ? `${formatTime(snap.ts)} · ${snap.cpu_percent.toFixed(1)}%` : '');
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
            setScrubPill(els.scrubRam, snap ? `${formatTime(snap.ts)} · ${formatBytes(snap.mem_used)} (${snap.mem_percent.toFixed(1)}%)` : '');
        },
    });
    const netChart = new LiveChart(container.querySelector('#chart-net'), {
        colorVar: '--pink',
        secondaryColorVar: '--purple',
        autoScale: true,
        windowSize: 48,
        peakFormatter: (v) => `peak ${formatRate(v)}`,
        haptic,
        onScrub(offset) {
            const snap = sampleAtOffset(offset);
            setScrubPill(els.scrubNet, snap ? `${formatTime(snap.ts)} · ↓${formatRate(snap.net_rx_bytes_sec)} ↑${formatRate(snap.net_tx_bytes_sec)}` : '');
        },
    });

    function applyLevelColor(el, pct, defaultClass) {
        el.classList.remove(defaultClass, 'c-warn', 'c-crit');
        if (pct >= 90) el.classList.add('c-crit');
        else if (pct >= 75) el.classList.add('c-warn');
        else el.classList.add(defaultClass);
    }

    function renderSnapshot(snap) {
        if (!snap) return;
        els.hostname.textContent = snap.hostname || 'host';
        els.uptime.textContent = `Uptime: ${formatUptime(snap.uptime_sec)}`;
        els.load.textContent = `load ${snap.load1.toFixed(2)}`;

        els.cpu.textContent = `${snap.cpu_percent.toFixed(1)}%`;
        applyLevelColor(els.cpu, snap.cpu_percent, 'c-accent');
        els.loadRow.textContent = `${snap.load1.toFixed(2)} · ${snap.load5.toFixed(2)} · ${snap.load15.toFixed(2)}`;
        els.cores.textContent = `${snap.cpu_cores} vCPU`;

        els.ramUsed.textContent = `${formatBytes(snap.mem_used)} (${snap.mem_percent.toFixed(1)}%)`;
        applyLevelColor(els.ramUsed, snap.mem_percent, 'c-blue');
        els.ramAvail.textContent = `${formatBytes(snap.mem_available)} / ${formatBytes(snap.mem_total)}`;
        els.swap.textContent = snap.swap_total > 0
            ? `${formatBytes(snap.swap_used)} / ${formatBytes(snap.swap_total)}`
            : 'off';

        els.netRx.textContent = formatRate(snap.net_rx_bytes_sec);
        els.netTx.textContent = formatRate(snap.net_tx_bytes_sec);
        els.netTotal.textContent = `↓${formatBytes(snap.net_rx_total)} ↑${formatBytes(snap.net_tx_total)}`;

        const diskPct = Math.max(0, Math.min(100, Number(snap.disk_percent) || 0));
        els.barDisk.style.width = `${diskPct}%`;
        els.barDisk.classList.toggle('crit', diskPct >= 90);
        els.barDisk.classList.toggle('warn', diskPct >= 75 && diskPct < 90);
        els.diskUsed.textContent = `${formatBytes(snap.disk_used)} (${diskPct.toFixed(1)}%)`;
        els.diskFree.textContent = `${formatBytes(snap.disk_free)} / ${formatBytes(snap.disk_total)}`;
    }

    function redrawCharts(animate = false) {
        cpuChart.setData(history.map((s) => s.cpu_percent), [], { animate });
        ramChart.setData(history.map((s) => s.mem_percent), [], { animate });
        netChart.setData(
            history.map((s) => s.net_rx_bytes_sec),
            history.map((s) => s.net_tx_bytes_sec),
            { animate }
        );
    }

    const ws = createReconnectingWS('/ws/metrics', {
        onStatus: onConnectionStatus,
        onMessage(msg) {
            if (msg.type === 'init') {
                history = Array.isArray(msg.history) ? msg.history.slice(-maxHistory) : [];
                renderSnapshot(msg.current || history[history.length - 1]);
                redrawCharts(false);
            } else if (msg.type === 'tick' && msg.snapshot) {
                history.push(msg.snapshot);
                if (history.length > maxHistory) history.shift();
                renderSnapshot(msg.snapshot);
                redrawCharts(true);
            }
        },
    });

    const handleResize = () => redrawCharts(false);
    window.addEventListener('resize', handleResize);

    return {
        redraw: () => redrawCharts(false),
        refresh: () => redrawCharts(false),
        destroy() {
            cpuChart.stopLoop();
            ramChart.stopLoop();
            netChart.stopLoop();
            ws.close();
            window.removeEventListener('resize', handleResize);
        },
    };
}
