import { escapeHtml, formatBytes } from './format.js';

const NETWORK_PALETTE = [
    { key: 'blue', stroke: 'var(--blue)', soft: 'var(--blue-soft)' },
    { key: 'purple', stroke: 'var(--purple)', soft: 'var(--purple-soft)' },
    { key: 'accent', stroke: 'var(--accent)', soft: 'var(--accent-soft)' },
    { key: 'pink', stroke: 'var(--pink)', soft: 'var(--pink-soft)' },
    { key: 'warning', stroke: 'var(--warning)', soft: 'var(--warning-soft)' },
];

function parseHealth(status) {
    if (!status) return '';
    const m = status.match(/\s*\((healthy|unhealthy|health:\s*starting)\)\s*$/i);
    if (!m) return '';
    const raw = m[1].toLowerCase();
    return raw.includes('starting') ? 'starting' : raw;
}

function containerTone(c) {
    const health = parseHealth(c.status);
    if (health === 'unhealthy' || c.state === 'dead') return 'dead';
    if (c.state === 'restarting' || c.state === 'paused' || health === 'starting') return 'warn';
    if (c.state === 'running') return 'running';
    return 'stopped';
}

function parsePublishedPorts(containers) {
    const byKey = new Map();
    for (const c of containers) {
        if (!Array.isArray(c.ports)) continue;
        for (const raw of c.ports) {
            const match = String(raw).match(/^(\d+)->(\d+)\/(\w+)$/);
            if (!match) continue;
            const [, pub, priv, proto] = match;
            const key = `${pub}/${proto}`;
            let entry = byKey.get(key);
            if (!entry) {
                entry = {
                    key,
                    label: proto === 'tcp' ? `:${pub}` : `:${pub}/${proto}`,
                    pubNum: Number(pub),
                    priv,
                    proto,
                    containers: [],
                };
                byKey.set(key, entry);
            }
            if (!entry.containers.includes(c.id)) {
                entry.containers.push(c.id);
            }
        }
    }
    return [...byKey.values()].sort((a, b) => a.pubNum - b.pubNum || a.key.localeCompare(b.key));
}

function collectNetworks(containers) {
    const byName = new Map();
    for (const c of containers) {
        if (!Array.isArray(c.networks)) continue;
        for (const name of c.networks) {
            if (!name) continue;
            let entry = byName.get(name);
            if (!entry) {
                entry = { name, containers: [] };
                byName.set(name, entry);
            }
            if (!entry.containers.includes(c.id)) {
                entry.containers.push(c.id);
            }
        }
    }
    return [...byName.values()]
        .sort((a, b) => b.containers.length - a.containers.length || a.name.localeCompare(b.name))
        .map((net, idx) => ({
            ...net,
            color: NETWORK_PALETTE[idx % NETWORK_PALETTE.length],
        }));
}

function truncateText(text, maxLen) {
    const str = String(text ?? '');
    if (str.length <= maxLen) return str;
    return `${str.slice(0, Math.max(1, maxLen - 1))}…`;
}

function layoutPillRows(items, { canvasW, padX, startY, pillH, gapX, gapY, measureWidth }) {
    const maxRowW = canvasW - padX * 2;
    const rows = [];
    let current = [];
    let currentW = 0;

    for (const item of items) {
        const w = Math.min(maxRowW, measureWidth(item));
        const nextW = current.length === 0 ? w : currentW + gapX + w;
        if (current.length > 0 && nextW > maxRowW) {
            rows.push({ items: current, totalW: currentW });
            current = [{ item, w }];
            currentW = w;
        } else {
            current.push({ item, w });
            currentW = nextW;
        }
    }
    if (current.length > 0) {
        rows.push({ items: current, totalW: currentW });
    }

    const placed = [];
    let y = startY;
    for (const row of rows) {
        let x = (canvasW - row.totalW) / 2;
        for (const entry of row.items) {
            placed.push({
                ...entry.item,
                x,
                y,
                w: entry.w,
                h: pillH,
                cx: x + entry.w / 2,
                cy: y + pillH / 2,
            });
            x += entry.w + gapX;
        }
        y += pillH + gapY;
    }

    const bottomY = rows.length > 0 ? y - gapY : startY;
    return { placed, bottomY };
}

function buildLayout(containers, statsById) {
    const canvasW = 360;
    const padX = 12;
    const ports = parsePublishedPorts(containers);
    const networks = collectNetworks(containers);

    let cursorY = 26;

    // Layer 1: Host published ports
    const portsHeaderY = 14;
    const portLayout = layoutPillRows(ports, {
        canvasW,
        padX,
        startY: cursorY,
        pillH: 26,
        gapX: 8,
        gapY: 8,
        measureWidth: (p) => Math.max(60, p.label.length * 7.6 + 26),
    });

    if (portLayout.placed.length > 0) {
        cursorY = portLayout.bottomY + 34;
    } else {
        cursorY = 48;
    }

    // Layer 2: Container cards (2-column responsive grid inside 360px viewBox)
    const containersHeaderY = cursorY - 12;
    const cols = containers.length === 1 ? 1 : 2;
    const cardGapX = 12;
    const cardGapY = 12;
    const cardW = cols === 1 ? 210 : (canvasW - padX * 2 - cardGapX) / 2;
    const cardH = 66;

    const placedContainers = [];
    const containerById = new Map();

    containers.forEach((c, idx) => {
        const row = Math.floor(idx / cols);
        const col = idx % cols;
        const itemsInRow = Math.min(cols, containers.length - row * cols);
        const rowTotalW = itemsInRow * cardW + (itemsInRow - 1) * cardGapX;
        const rowStartX = (canvasW - rowTotalW) / 2;

        const x = rowStartX + col * (cardW + cardGapX);
        const y = cursorY + row * (cardH + cardGapY);
        const tone = containerTone(c);
        const st = c.state === 'running' ? statsById[c.id] : null;

        const node = {
            ...c,
            x,
            y,
            w: cardW,
            h: cardH,
            cx: x + cardW / 2,
            cy: y + cardH / 2,
            tone,
            stats: st,
        };
        placedContainers.push(node);
        containerById.set(c.id, node);
    });

    const rowsCount = Math.ceil(containers.length / cols);
    cursorY = rowsCount > 0
        ? cursorY + rowsCount * cardH + (rowsCount - 1) * cardGapY + 38
        : cursorY + 40;

    // Layer 3: Docker networks
    const networksHeaderY = cursorY - 12;
    const netLayout = layoutPillRows(networks, {
        canvasW,
        padX,
        startY: cursorY,
        pillH: 30,
        gapX: 8,
        gapY: 8,
        measureWidth: (n) => Math.max(82, truncateText(n.name, 14).length * 7.2 + 44),
    });

    const totalH = netLayout.placed.length > 0 ? netLayout.bottomY + 18 : cursorY + 28;

    // Build edges
    const portEdges = [];
    for (const p of portLayout.placed) {
        for (const cid of p.containers) {
            const target = containerById.get(cid);
            if (!target) continue;
            const x1 = p.cx;
            const y1 = p.y + p.h;
            const x2 = target.cx;
            const y2 = target.y;
            const midY = y1 + (y2 - y1) * 0.52;
            portEdges.push({
                kind: 'port',
                portKey: p.key,
                containerId: cid,
                running: target.tone === 'running',
                d: `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${x1.toFixed(1)} ${midY.toFixed(1)}, ${x2.toFixed(1)} ${midY.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`,
            });
        }
    }

    const netEdges = [];
    for (const net of netLayout.placed) {
        for (const cid of net.containers) {
            const src = containerById.get(cid);
            if (!src) continue;
            const x1 = src.cx;
            const y1 = src.y + src.h;
            const x2 = net.cx;
            const y2 = net.y;
            const midY = y1 + (y2 - y1) * 0.5;
            netEdges.push({
                kind: 'network',
                netName: net.name,
                containerId: cid,
                stroke: net.color.stroke,
                running: src.tone === 'running',
                d: `M ${x1.toFixed(1)} ${y1.toFixed(1)} C ${x1.toFixed(1)} ${midY.toFixed(1)}, ${x2.toFixed(1)} ${midY.toFixed(1)}, ${x2.toFixed(1)} ${y2.toFixed(1)}`,
            });
        }
    }

    return {
        canvasW,
        totalH,
        portsHeaderY,
        containersHeaderY,
        networksHeaderY,
        ports: portLayout.placed,
        containers: placedContainers,
        networks: netLayout.placed,
        portEdges,
        netEdges,
    };
}

function renderSVG(layout, selection) {
    const hasFilter = Boolean(selection);
    const activeContainerIds = new Set();

    if (selection?.type === 'network') {
        const net = layout.networks.find((n) => n.name === selection.id);
        if (net) net.containers.forEach((id) => activeContainerIds.add(id));
    } else if (selection?.type === 'port') {
        const port = layout.ports.find((p) => p.key === selection.id);
        if (port) port.containers.forEach((id) => activeContainerIds.add(id));
    }

    const isPortActive = (key) => !hasFilter || (selection.type === 'port' && selection.id === key);
    const isNetActive = (name) => !hasFilter || (selection.type === 'network' && selection.id === name);
    const isContainerActive = (id) => !hasFilter || activeContainerIds.has(id);

    const edgesMarkup = [
        ...layout.portEdges.map((e) => {
            const active = selection?.type === 'port'
                ? selection.id === e.portKey
                : !hasFilter;
            const cls = [
                'topo-edge',
                'topo-edge-port',
                e.running ? 'is-live' : 'is-idle',
                active ? 'is-active' : 'is-dim',
            ].join(' ');
            return `<path class="${cls}" d="${e.d}" />`;
        }),
        ...layout.netEdges.map((e) => {
            const active = selection?.type === 'network'
                ? selection.id === e.netName
                : !hasFilter;
            const cls = [
                'topo-edge',
                'topo-edge-net',
                e.running ? 'is-live' : 'is-idle',
                active ? 'is-active' : 'is-dim',
            ].join(' ');
            return `<path class="${cls}" style="--edge-color:${e.stroke}" d="${e.d}" />`;
        }),
    ].join('');

    const portsMarkup = layout.ports.length > 0
        ? layout.ports.map((p) => {
            const active = isPortActive(p.key);
            const selected = selection?.type === 'port' && selection.id === p.key;
            const cls = `topo-node topo-port ${active ? '' : 'is-dim'} ${selected ? 'is-selected' : ''}`;
            return `
                <g class="${cls}" data-topo-type="port" data-topo-id="${escapeHtml(p.key)}" tabindex="0" role="button" aria-label="Порт ${escapeHtml(p.label)}">
                    <rect x="${p.x.toFixed(1)}" y="${p.y.toFixed(1)}" width="${p.w.toFixed(1)}" height="${p.h}" rx="13" />
                    <circle class="topo-port-dot" cx="${(p.x + 12).toFixed(1)}" cy="${p.cy.toFixed(1)}" r="3" />
                    <text class="topo-port-label" x="${(p.x + p.w / 2 + 4).toFixed(1)}" y="${(p.cy + 4).toFixed(1)}" text-anchor="middle">${escapeHtml(p.label)}</text>
                </g>
            `;
        }).join('')
        : `<text class="topo-empty-layer" x="${layout.canvasW / 2}" y="40" text-anchor="middle">Нет опубликованных портов хоста</text>`;

    const containersMarkup = layout.containers.map((c) => {
        const active = isContainerActive(c.id);
        const cls = `topo-node topo-container tone-${c.tone} ${active ? '' : 'is-dim'}`;
        const nameLabel = truncateText(c.name, 16);
        const subRaw = c.compose_project ? `${c.compose_project} · ${c.image}` : c.image;
        const subLabel = truncateText(subRaw, 20);

        let metricsText = c.state;
        let memPct = 0;
        if (c.stats) {
            metricsText = `${formatBytes(c.stats.mem_usage)} · ${c.stats.cpu_percent.toFixed(1)}%`;
            memPct = Math.max(4, Math.min(100, Number(c.stats.mem_percent) || 0));
        }

        const barW = c.w - 20;
        const fillW = c.stats ? (barW * memPct) / 100 : 0;

        return `
            <g class="${cls}" data-topo-type="container" data-topo-id="${escapeHtml(c.id)}" tabindex="0" role="button" aria-label="Контейнер ${escapeHtml(c.name)}">
                <rect class="topo-card-bg" x="${c.x.toFixed(1)}" y="${c.y.toFixed(1)}" width="${c.w.toFixed(1)}" height="${c.h}" rx="12" />
                <circle class="topo-status-dot tone-${c.tone}" cx="${(c.x + 14).toFixed(1)}" cy="${(c.y + 17).toFixed(1)}" r="4" />
                <text class="topo-card-name" x="${(c.x + 24).toFixed(1)}" y="${(c.y + 21).toFixed(1)}">${escapeHtml(nameLabel)}</text>
                <text class="topo-card-sub" x="${(c.x + 10).toFixed(1)}" y="${(c.y + 37).toFixed(1)}">${escapeHtml(subLabel)}</text>
                <text class="topo-card-metrics" x="${(c.x + 10).toFixed(1)}" y="${(c.y + 52).toFixed(1)}">${escapeHtml(metricsText)}</text>
                <rect class="topo-bar-track" x="${(c.x + 10).toFixed(1)}" y="${(c.y + c.h - 7).toFixed(1)}" width="${barW.toFixed(1)}" height="2.5" rx="1.25" />
                ${fillW > 0 ? `<rect class="topo-bar-fill tone-${c.tone}" x="${(c.x + 10).toFixed(1)}" y="${(c.y + c.h - 7).toFixed(1)}" width="${fillW.toFixed(1)}" height="2.5" rx="1.25" />` : ''}
            </g>
        `;
    }).join('');

    const networksMarkup = layout.networks.length > 0
        ? layout.networks.map((n) => {
            const active = isNetActive(n.name);
            const selected = selection?.type === 'network' && selection.id === n.name;
            const cls = `topo-node topo-net ${active ? '' : 'is-dim'} ${selected ? 'is-selected' : ''}`;
            const label = truncateText(n.name, 14);
            return `
                <g class="${cls}" style="--net-color:${n.color.stroke};--net-soft:${n.color.soft}" data-topo-type="network" data-topo-id="${escapeHtml(n.name)}" tabindex="0" role="button" aria-label="Сеть ${escapeHtml(n.name)}">
                    <rect x="${n.x.toFixed(1)}" y="${n.y.toFixed(1)}" width="${n.w.toFixed(1)}" height="${n.h}" rx="15" />
                    <circle class="topo-net-dot" cx="${(n.x + 13).toFixed(1)}" cy="${n.cy.toFixed(1)}" r="3.5" />
                    <text class="topo-net-label" x="${(n.x + 22).toFixed(1)}" y="${(n.cy + 4).toFixed(1)}">${escapeHtml(label)}</text>
                    <text class="topo-net-count" x="${(n.x + n.w - 11).toFixed(1)}" y="${(n.cy + 4).toFixed(1)}" text-anchor="end">${n.containers.length}</text>
                </g>
            `;
        }).join('')
        : `<text class="topo-empty-layer" x="${layout.canvasW / 2}" y="${layout.networksHeaderY + 24}" text-anchor="middle">Нет подключённых Docker-сетей</text>`;

    return `
        <svg class="topo-svg" viewBox="0 0 ${layout.canvasW} ${layout.totalH}" role="img" aria-label="Топология Docker-контейнеров">
            <g class="topo-layer-labels">
                <text class="topo-section-label" x="14" y="${layout.portsHeaderY}">ПОРТЫ ХОСТА</text>
                <text class="topo-section-label" x="14" y="${layout.containersHeaderY}">КОНТЕЙНЕРЫ (${layout.containers.length})</text>
                <text class="topo-section-label" x="14" y="${layout.networksHeaderY}">DOCKER-СЕТИ (${layout.networks.length})</text>
            </g>
            <g class="topo-edges">${edgesMarkup}</g>
            <g class="topo-nodes">
                ${portsMarkup}
                ${containersMarkup}
                ${networksMarkup}
            </g>
        </svg>
    `;
}

export function createTopologyView(containerEl, { haptic, onSelectContainer }) {
    let lastContainers = [];
    let lastStats = {};
    let selection = null; // { type: 'network' | 'port', id: string }

    function render() {
        if (!lastContainers.length) {
            containerEl.innerHTML = `<div class="empty-state">Нет контейнеров для отображения схемы</div>`;
            return;
        }

        const layout = buildLayout(lastContainers, lastStats);

        // Drop stale selection if filtered out
        if (selection?.type === 'network' && !layout.networks.some((n) => n.name === selection.id)) {
            selection = null;
        } else if (selection?.type === 'port' && !layout.ports.some((p) => p.key === selection.id)) {
            selection = null;
        }

        let bannerHtml = '';
        if (selection) {
            const title = selection.type === 'network'
                ? `Сеть ${selection.id}`
                : `Порт ${selection.id}`;
            const count = selection.type === 'network'
                ? (layout.networks.find((n) => n.name === selection.id)?.containers.length ?? 0)
                : (layout.ports.find((p) => p.key === selection.id)?.containers.length ?? 0);
            bannerHtml = `
                <div class="topo-selection-bar">
                    <span class="topo-selection-text mono">${escapeHtml(title)} · ${count} конт.</span>
                    <button class="topo-clear-btn" type="button" data-topo-clear="1">Сбросить</button>
                </div>
            `;
        } else {
            bannerHtml = `
                <div class="topo-hint">Тап по сети или порту — подсветка связей · тап по контейнеру — детали</div>
            `;
        }

        containerEl.innerHTML = `
            <div class="topo-card">
                ${bannerHtml}
                <div class="topo-stage">
                    ${renderSVG(layout, selection)}
                </div>
            </div>
        `;
    }

    containerEl.addEventListener('click', (e) => {
        if (e.target.closest('[data-topo-clear]')) {
            haptic?.('selection');
            selection = null;
            render();
            return;
        }

        const node = e.target.closest('[data-topo-type]');
        if (!node) {
            if (selection && e.target.closest('.topo-svg')) {
                haptic?.('selection');
                selection = null;
                render();
            }
            return;
        }

        const type = node.dataset.topoType;
        const id = node.dataset.topoId;
        if (!type || !id) return;

        if (type === 'container') {
            haptic?.('light');
            onSelectContainer?.(id);
            return;
        }

        haptic?.('selection');
        if (selection && selection.type === type && selection.id === id) {
            selection = null;
        } else {
            selection = { type, id };
        }
        render();
    });

    containerEl.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' && e.key !== ' ') return;
        const node = e.target.closest('[data-topo-type]');
        if (!node) return;
        e.preventDefault();
        node.click();
    });

    return {
        update(containers, statsById = {}) {
            lastContainers = Array.isArray(containers) ? containers : [];
            lastStats = statsById || {};
            render();
        },
        resetSelection() {
            if (!selection) return;
            selection = null;
            render();
        },
    };
}
