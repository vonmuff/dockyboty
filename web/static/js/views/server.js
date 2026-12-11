import { createReconnectingWS } from '../api.js';
import { LiveChart } from '../chart.js';
import { formatBytes, formatRate, formatTime, formatUptime } from '../format.js';

export function createServerView(container, { onConnectionStatus, onHostInfo, haptic }) {
    container.innerHTML = `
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

    let history = [];
    const maxHistory = 180;
    let active = true;
    let revealed = false;
    const cards = Array.from(container.querySelectorAll('.metric-card'));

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
        if (offsetFromEnd === null || offsetFromEnd < 0 || history.length === 0) return null;
        const idx = history.length - 1 - offsetFromEnd;
        return idx >= 0 && idx < history.length ? history[idx] : null;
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
                revealCharts();
            } else if (msg.type === 'tick' && msg.snapshot) {
                history.push(msg.snapshot);
                if (history.length > maxHistory) history.shift();
                renderSnapshot(msg.snapshot);
                redrawCharts(true);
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
        refresh: () => redrawCharts(false),
        destroy() {
            stopCharts();
            ws.close();
            window.removeEventListener('resize', handleResize);
            document.removeEventListener('visibilitychange', handleVisibility);
        },
    };
}
