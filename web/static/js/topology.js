import { escapeHtml, formatBytes } from './format.js';

const ROW_H = 58;

function parseHealth(status) {
    if (!status) return '';
    const m = status.match(/\s*\((healthy|unhealthy|health:\s*starting)\)\s*$/i);
    if (!m) return '';
    const raw = m[1].toLowerCase();
    return raw.includes('starting') ? 'starting' : raw;
}

function statusDotClass(c) {
    const health = parseHealth(c.status);
    if (health === 'unhealthy' || c.state === 'dead') return 'dead';
    if (c.state === 'restarting' || c.state === 'paused' || health === 'starting') return 'warn';
    if (c.state === 'running') return 'running';
    return '';
}

function formatImageShort(image) {
    if (!image) return '—';
    if (image.startsWith('sha256:') && image.length > 19) {
        return `${image.slice(0, 19)}…`;
    }
    const parts = image.split('/');
    return parts[parts.length - 1] || image;
}

function extractPublicPorts(ports) {
    if (!Array.isArray(ports)) return [];
    const seen = new Set();
    const out = [];
    for (const raw of ports) {
        const m = String(raw).match(/^(\d+)->(\d+)\/(\w+)$/);
        if (!m) continue;
        const label = m[3] === 'tcp' ? `:${m[1]}` : `:${m[1]}/${m[3]}`;
        if (!seen.has(label)) {
            seen.add(label);
            out.push(label);
        }
    }
    return out;
}

function collectNetworks(containers) {
    const byName = new Map();
    containers.forEach((c, rowIdx) => {
        if (!Array.isArray(c.networks)) return;
        for (const name of c.networks) {
            if (!name) continue;
            let entry = byName.get(name);
            if (!entry) {
                entry = { name, rows: [] };
                byName.set(name, entry);
            }
            if (!entry.rows.includes(rowIdx)) {
                entry.rows.push(rowIdx);
            }
        }
    });
    return [...byName.values()].sort(
        (a, b) => b.rows.length - a.rows.length || a.rows[0] - b.rows[0] || a.name.localeCompare(b.name)
    );
}

function renderRailsSVG(containers, networks, selectedNet) {
    if (networks.length === 0) return { html: '', width: 0 };

    const laneStep = networks.length > 5 ? 14 : 18;
    const padLeft = 14;
    const padRight = 12;
    const width = padLeft + (networks.length - 1) * laneStep + padRight;
    const height = containers.length * ROW_H;

    const netIndex = new Map();
    const laneX = (i) => padLeft + i * laneStep;
    networks.forEach((n, i) => netIndex.set(n.name, i));

    const verticalLines = [];
    const horizontalLines = [];
    const nodes = [];
    const hitAreas = [];

    // Vertical network rails spanning from first to last connected container
    networks.forEach((net, i) => {
        const x = laneX(i);
        const isSelected = selectedNet === net.name;
        const isDim = Boolean(selectedNet) && !isSelected;
        const cls = `rail-line${isSelected ? ' is-active' : ''}${isDim ? ' is-dim' : ''}`;

        if (net.rows.length >= 2) {
            const y1 = net.rows[0] * ROW_H + ROW_H / 2;
            const y2 = net.rows[net.rows.length - 1] * ROW_H + ROW_H / 2;
            verticalLines.push(
                `<line class="${cls}" x1="${x}" y1="${y1}" x2="${x}" y2="${y2}" />`
            );
        }

        // Invisible wide hit-area so tapping a rail selects its network
        hitAreas.push(
            `<rect class="rail-hit" data-topo-net="${escapeHtml(net.name)}" x="${x - laneStep / 2}" y="0" width="${laneStep}" height="${height}" />`
        );
    });

    // Horizontal connectors & junction dots per container row
    containers.forEach((c, rowIdx) => {
        const cy = rowIdx * ROW_H + ROW_H / 2;
        const lanes = [];
        if (Array.isArray(c.networks)) {
            for (const name of c.networks) {
                if (netIndex.has(name)) lanes.push({ name, idx: netIndex.get(name) });
            }
        }
        if (lanes.length === 0) return;

        lanes.sort((a, b) => a.idx - b.idx);
        const hasSelected = Boolean(selectedNet) && lanes.some((l) => l.name === selectedNet);
        const isDimRow = Boolean(selectedNet) && !hasSelected;

        // Base horizontal branch from leftmost connected lane to the container card edge
        const baseStartX = laneX(lanes[0].idx);
        horizontalLines.push(
            `<line class="rail-branch${isDimRow ? ' is-dim' : ''}" x1="${baseStartX}" y1="${cy}" x2="${width}" y2="${cy}" />`
        );

        // Highlighted segment from selected network lane to the card edge
        if (hasSelected) {
            const selIdx = netIndex.get(selectedNet);
            horizontalLines.push(
                `<line class="rail-branch is-active" x1="${laneX(selIdx)}" y1="${cy}" x2="${width}" y2="${cy}" />`
            );
        }

        for (const lane of lanes) {
            const x = laneX(lane.idx);
            const isActiveNode = selectedNet === lane.name;
            const isDimNode = Boolean(selectedNet) && !isActiveNode;
            const cls = `rail-node${isActiveNode ? ' is-active' : ''}${isDimNode ? ' is-dim' : ''}`;
            nodes.push(
                `<circle class="${cls}" cx="${x}" cy="${cy}" r="${isActiveNode ? 4 : 3.2}" />`
            );
        }
    });

    const html = `
        <svg class="topo-rails-svg" width="${width}" height="${height}" viewBox="0 0 ${width} ${height}" aria-hidden="true">
            <g class="rail-layer-v">${verticalLines.join('')}</g>
            <g class="rail-layer-h">${horizontalLines.join('')}</g>
            <g class="rail-layer-nodes">${nodes.join('')}</g>
            <g class="rail-layer-hits">${hitAreas.join('')}</g>
        </svg>
    `;
    return { html, width };
}

export function createTopologyView(containerEl, { haptic, onSelectContainer }) {
    let lastContainers = [];
    let lastStats = {};
    let selectedNet = '';

    function render() {
        if (!lastContainers.length) {
            containerEl.innerHTML = `<div class="empty-state">Нет контейнеров для отображения схемы</div>`;
            return;
        }

        const networks = collectNetworks(lastContainers);
        if (selectedNet && !networks.some((n) => n.name === selectedNet)) {
            selectedNet = '';
        }

        const netBarHtml = networks.length > 0
            ? `
                <div class="topo-net-bar" role="tablist" aria-label="Docker-сети">
                    <button class="topo-net-chip${selectedNet === '' ? ' active' : ''}" data-topo-net="" type="button" role="tab" aria-selected="${selectedNet === ''}">
                        Все сети
                    </button>
                    ${networks.map((n) => {
                        const active = selectedNet === n.name;
                        return `
                            <button class="topo-net-chip${active ? ' active' : ''}" data-topo-net="${escapeHtml(n.name)}" type="button" role="tab" aria-selected="${active}">
                                <span class="mono">${escapeHtml(n.name)}</span>
                                <span class="topo-net-chip-count mono">${n.rows.length}</span>
                            </button>
                        `;
                    }).join('')}
                </div>
            `
            : '';

        const rails = renderRailsSVG(lastContainers, networks, selectedNet);

        const rowsHtml = lastContainers.map((c) => {
            const dot = statusDotClass(c);
            const st = c.state === 'running' ? lastStats[c.id] : null;
            const connectedToSelected = !selectedNet || (Array.isArray(c.networks) && c.networks.includes(selectedNet));
            const ports = extractPublicPorts(c.ports);
            const sub = c.compose_project
                ? `${c.compose_project} · ${formatImageShort(c.image)}`
                : formatImageShort(c.image);

            const metricHtml = st
                ? `<span class="topo-row-metric mono tabular">${escapeHtml(formatBytes(st.mem_usage))} · ${st.cpu_percent.toFixed(1)}%</span>`
                : `<span class="topo-row-metric is-muted">${escapeHtml(c.state)}</span>`;

            const portsHtml = ports.length > 0
                ? `<div class="topo-ports">${ports.map((p) => `<span class="topo-port-tag mono">${escapeHtml(p)}</span>`).join('')}</div>`
                : '';

            return `
                <div class="topo-row${connectedToSelected ? '' : ' is-dim'}" data-topo-container="${escapeHtml(c.id)}" role="button" tabindex="0">
                    <div class="topo-row-top">
                        <div class="topo-row-name-wrap">
                            <span class="status-dot ${dot}"></span>
                            <span class="topo-row-name">${escapeHtml(c.name)}</span>
                        </div>
                        ${metricHtml}
                    </div>
                    <div class="topo-row-bottom">
                        <span class="topo-row-sub mono">${escapeHtml(sub)}</span>
                        ${portsHtml}
                    </div>
                </div>
            `;
        }).join('');

        containerEl.innerHTML = `
            ${netBarHtml}
            <div class="topo-board">
                ${rails.width > 0 ? `<div class="topo-rails-col" style="width:${rails.width}px">${rails.html}</div>` : ''}
                <div class="topo-rows-col">${rowsHtml}</div>
            </div>
        `;
    }

    containerEl.addEventListener('click', (e) => {
        const netBtn = e.target.closest('[data-topo-net]');
        if (netBtn) {
            const net = netBtn.dataset.topoNet || '';
            haptic?.('selection');
            selectedNet = selectedNet === net ? '' : net;
            render();
            return;
        }

        const row = e.target.closest('[data-topo-container]');
        if (row) {
            haptic?.('light');
            onSelectContainer?.(row.dataset.topoContainer);
        }
    });

    containerEl.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        const row = e.target.closest('[data-topo-container]');
        if (!row) return;
        e.preventDefault();
        row.click();
    });

    return {
        update(containers, statsById = {}) {
            lastContainers = Array.isArray(containers) ? containers : [];
            lastStats = statsById || {};
            render();
        },
        resetSelection() {
            if (!selectedNet) return;
            selectedNet = '';
            render();
        },
    };
}
