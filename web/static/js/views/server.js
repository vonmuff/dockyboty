import { createReconnectingWS } from '../api.js';
import { LiveChart } from '../chart.js';
import { escapeHtml, formatBytes, formatRate, formatUptime } from '../format.js';

export function createServerView(container, { onConnectionStatus }) {
    container.innerHTML = `
        <div class="card host-banner">
            <div>
                <div class="host-name" id="srv-hostname">—</div>
                <div class="host-sub" id="srv-uptime">Uptime: —</div>
            </div>
            <div class="load-pill" id="srv-load">load —</div>
        </div>

        <div class="kpi-grid">
            <div class="kpi-card">
                <div class="kpi-label"><span>CPU</span><span class="mono" id="srv-cores">—</span></div>
                <div class="kpi-value" id="srv-cpu">—%</div>
                <div class="progress-track"><div class="progress-fill" id="bar-cpu" style="width:0%"></div></div>
                <div class="kpi-meta" id="srv-cpu-meta">load1 —</div>
            </div>
            <div class="kpi-card">
                <div class="kpi-label"><span>RAM</span><span class="mono" id="srv-swap">swap —</span></div>
                <div class="kpi-value" id="srv-ram">—%</div>
                <div class="progress-track"><div class="progress-fill" id="bar-ram" style="width:0%"></div></div>
                <div class="kpi-meta" id="srv-ram-meta">— / —</div>
            </div>
            <div class="kpi-card">
                <div class="kpi-label"><span>Диск</span><span class="mono">/</span></div>
                <div class="kpi-value" id="srv-disk">—%</div>
                <div class="progress-track"><div class="progress-fill" id="bar-disk" style="width:0%"></div></div>
                <div class="kpi-meta" id="srv-disk-meta">— / —</div>
            </div>
            <div class="kpi-card">
                <div class="kpi-label"><span>Сеть</span><span class="mono">RX/TX</span></div>
                <div class="kpi-value" id="srv-net-rx" style="font-size:16px">—</div>
                <div class="kpi-meta" id="srv-net-tx">↑ —</div>
                <div class="kpi-meta" id="srv-net-total">Σ —</div>
            </div>
        </div>

        <div class="card chart-card">
            <div class="chart-head">
                <span class="chart-title">CPU %</span>
                <span class="chart-val" id="chart-cpu-val">—</span>
            </div>
            <canvas class="chart-canvas" id="chart-cpu"></canvas>
        </div>

        <div class="card chart-card">
            <div class="chart-head">
                <span class="chart-title">Память %</span>
                <span class="chart-val" id="chart-ram-val">—</span>
            </div>
            <canvas class="chart-canvas" id="chart-ram"></canvas>
        </div>

        <div class="card chart-card">
            <div class="chart-head">
                <span class="chart-title">Сеть (RX / TX)</span>
                <span class="chart-val" id="chart-net-val">—</span>
            </div>
            <canvas class="chart-canvas" id="chart-net"></canvas>
        </div>
    `;

    const els = {
        hostname: container.querySelector('#srv-hostname'),
        uptime: container.querySelector('#srv-uptime'),
        load: container.querySelector('#srv-load'),
        cores: container.querySelector('#srv-cores'),
        cpu: container.querySelector('#srv-cpu'),
        cpuMeta: container.querySelector('#srv-cpu-meta'),
        barCpu: container.querySelector('#bar-cpu'),
        swap: container.querySelector('#srv-swap'),
        ram: container.querySelector('#srv-ram'),
        ramMeta: container.querySelector('#srv-ram-meta'),
        barRam: container.querySelector('#bar-ram'),
        disk: container.querySelector('#srv-disk'),
        diskMeta: container.querySelector('#srv-disk-meta'),
        barDisk: container.querySelector('#bar-disk'),
        netRx: container.querySelector('#srv-net-rx'),
        netTx: container.querySelector('#srv-net-tx'),
        netTotal: container.querySelector('#srv-net-total'),
        chartCpuVal: container.querySelector('#chart-cpu-val'),
        chartRamVal: container.querySelector('#chart-ram-val'),
        chartNetVal: container.querySelector('#chart-net-val'),
    };

    const cpuChart = new LiveChart(container.querySelector('#chart-cpu'), { color: '#74d4a7', maxVal: 100 });
    const ramChart = new LiveChart(container.querySelector('#chart-ram'), { color: '#60a5fa', maxVal: 100 });
    const netChart = new LiveChart(container.querySelector('#chart-net'), {
        color: '#a78bfa',
        secondaryColor: '#f59e0b',
        autoScale: true,
    });

    let history = [];
    const maxHistory = 180;

    function setBar(el, pct) {
        const clamped = Math.max(0, Math.min(100, Number(pct) || 0));
        el.style.width = `${clamped}%`;
        el.classList.toggle('crit', clamped >= 90);
        el.classList.toggle('warn', clamped >= 75 && clamped < 90);
    }

    function renderSnapshot(snap) {
        if (!snap) return;
        els.hostname.textContent = snap.hostname || 'host';
        els.uptime.textContent = `Uptime: ${formatUptime(snap.uptime_sec)}`;
        els.load.textContent = `${snap.load1.toFixed(2)} · ${snap.load5.toFixed(2)} · ${snap.load15.toFixed(2)}`;

        els.cores.textContent = `${snap.cpu_cores} vCPU`;
        els.cpu.textContent = `${snap.cpu_percent.toFixed(1)}%`;
        els.cpuMeta.textContent = `load1 ${snap.load1.toFixed(2)}`;
        setBar(els.barCpu, snap.cpu_percent);

        els.ram.textContent = `${snap.mem_percent.toFixed(1)}%`;
        els.ramMeta.textContent = `${formatBytes(snap.mem_used)} / ${formatBytes(snap.mem_total)}`;
        els.swap.textContent = snap.swap_total > 0 ? `swap ${formatBytes(snap.swap_used)}` : 'no swap';
        setBar(els.barRam, snap.mem_percent);

        els.disk.textContent = `${snap.disk_percent.toFixed(1)}%`;
        els.diskMeta.textContent = `${formatBytes(snap.disk_used)} / ${formatBytes(snap.disk_total)}`;
        setBar(els.barDisk, snap.disk_percent);

        els.netRx.textContent = `↓ ${formatRate(snap.net_rx_bytes_sec)}`;
        els.netTx.textContent = `↑ ${formatRate(snap.net_tx_bytes_sec)}`;
        els.netTotal.textContent = `Σ ${formatBytes(snap.net_rx_total + snap.net_tx_total)}`;

        els.chartCpuVal.textContent = `${snap.cpu_percent.toFixed(1)}%`;
        els.chartRamVal.textContent = `${snap.mem_percent.toFixed(1)}%`;
        els.chartNetVal.textContent = `↓ ${formatRate(snap.net_rx_bytes_sec)} · ↑ ${formatRate(snap.net_tx_bytes_sec)}`;
    }

    function redrawCharts() {
        cpuChart.setData(history.map((s) => s.cpu_percent));
        ramChart.setData(history.map((s) => s.mem_percent));
        netChart.setData(
            history.map((s) => s.net_rx_bytes_sec),
            history.map((s) => s.net_tx_bytes_sec)
        );
    }

    const ws = createReconnectingWS('/ws/metrics', {
        onStatus: onConnectionStatus,
        onMessage(msg) {
            if (msg.type === 'init') {
                history = Array.isArray(msg.history) ? msg.history.slice(-maxHistory) : [];
                renderSnapshot(msg.current || history[history.length - 1]);
                redrawCharts();
            } else if (msg.type === 'tick' && msg.snapshot) {
                history.push(msg.snapshot);
                if (history.length > maxHistory) history.shift();
                renderSnapshot(msg.snapshot);
                redrawCharts();
            }
        },
    });

    window.addEventListener('resize', redrawCharts);

    return {
        redraw: redrawCharts,
        refresh: redrawCharts,
        destroy() {
            ws.close();
            window.removeEventListener('resize', redrawCharts);
        },
    };
}
