import { apiGet } from './api.js';
import { openAgentSheet } from './agent.js';
import { createSheet } from './sheet.js';
import { createTabSwipeController } from './swipe.js';
import { attachPullToRefresh } from './pullrefresh.js';
import { createServerView } from './views/server.js';
import { createContainersView } from './views/containers.js';
import { createLogsView } from './views/logs.js';
import { createAlertsView } from './views/alerts.js';

const TABS = ['server', 'containers', 'logs', 'alerts'];

const tg = window.Telegram?.WebApp;
if (tg) {
    tg.ready();
    tg.expand();
    const topInset = tg.safeAreaInset?.top || 0;
    if (topInset > 0) {
        document.documentElement.style.setProperty('--tg-top-inset', `${topInset}px`);
    }
    const bottomInset = tg.safeAreaInset?.bottom || 0;
    if (bottomInset > 0) {
        document.documentElement.style.setProperty('--tg-bottom-inset', `${bottomInset}px`);
    }
}

function haptic(type = 'light') {
    const hf = tg?.HapticFeedback;
    if (!hf) return;
    try {
        if (type === 'selection') hf.selectionChanged();
        else if (type === 'success' || type === 'warning' || type === 'error') hf.notificationOccurred(type);
        else hf.impactOccurred(type);
    } catch {
        // ignore unsupported client
    }
}

// Toast helper
const toastEl = document.getElementById('toast');
let toastTimer = null;
function toast(msg) {
    toastEl.textContent = msg;
    toastEl.classList.add('visible');
    if (toastTimer) clearTimeout(toastTimer);
    toastTimer = setTimeout(() => toastEl.classList.remove('visible'), 2400);
}

// Theme management
const themeBtn = document.getElementById('theme-btn');
let themeAnimTimer = null;

let currentTheme = localStorage.getItem('dockyboty_theme') || tg?.colorScheme || 'dark';
function applyTheme(theme, animate = false) {
    const next = theme === 'light' ? 'light' : 'dark';
    if (animate) {
        document.documentElement.classList.add('theme-transitioning');
        if (themeAnimTimer) clearTimeout(themeAnimTimer);
        themeAnimTimer = setTimeout(() => {
            document.documentElement.classList.remove('theme-transitioning');
            themeAnimTimer = null;
        }, 360);
    }
    currentTheme = next;
    document.documentElement.dataset.theme = currentTheme;
    localStorage.setItem('dockyboty_theme', currentTheme);

    if (tg) {
        const bg = currentTheme === 'light' ? '#f2f2f7' : '#0b0c0f';
        try {
            tg.setHeaderColor?.(bg);
            tg.setBackgroundColor?.(bg);
        } catch {
            // ignore unsupported Telegram client version
        }
    }
}
applyTheme(currentTheme, false);

// Header scroll shadow
const headerEl = document.getElementById('app-header');
window.addEventListener('scroll', () => {
    headerEl.classList.toggle('scrolled', window.scrollY > 4);
}, { passive: true });

// Connection & host status in compact top bar
const connDot = document.getElementById('conn-dot');
const headerHost = document.getElementById('header-host');
const headerSep = document.getElementById('header-sep');
const headerUptime = document.getElementById('header-uptime');
let hasHostInfo = false;

function setConnectionStatus(status) {
    connDot.classList.remove('online', 'warn', 'offline');
    if (status === 'online') {
        connDot.classList.add('online');
    } else if (status === 'offline') {
        connDot.classList.add('offline');
        if (!hasHostInfo) headerHost.textContent = 'Нет связи…';
    } else {
        connDot.classList.add('warn');
        if (!hasHostInfo) headerHost.textContent = 'Подключение…';
    }
}

function setHostInfo({ hostname, uptime }) {
    hasHostInfo = true;
    headerHost.textContent = hostname || 'host';
    if (uptime) {
        headerUptime.textContent = uptime;
        headerSep.hidden = false;
        headerUptime.hidden = false;
    }
}

// Views & Sheet
const sheet = createSheet({ haptic });
const alertsBadge = document.getElementById('alerts-badge');

const viewEls = TABS.map((name) => document.getElementById(`view-${name}`));
const tabBtns = Array.from(document.querySelectorAll('.tab-btn'));
const indicator = document.getElementById('tab-indicator');

let activeIndex = 0;
let aiEnabled = false;
let agentEnabled = false;

const serverView = createServerView(viewEls[0], {
    sheet,
    toast,
    onConnectionStatus: setConnectionStatus,
    onHostInfo: setHostInfo,
    haptic,
});
const logsView = createLogsView(viewEls[2], { sheet, haptic, toast });
const containersView = createContainersView(viewEls[1], {
    sheet,
    haptic,
    toast,
    isAIEnabled: () => aiEnabled,
    onListUpdated(list) {
        logsView.setContainers(list);
    },
    onOpenLogs(containerId) {
        logsView.selectContainer(containerId);
        switchTab(2);
    },
});

const aiBtn = document.getElementById('ai-btn');

function syncAIButton() {
    const show = agentEnabled || (aiEnabled && (activeIndex === 1 || activeIndex === 2));
    aiBtn.hidden = !show;
}

aiBtn.addEventListener('click', () => {
    if (agentEnabled) {
        const ctxContainer = activeIndex === 2 ? logsView.getSelectedName() : '';
        openAgentSheet({ sheet, haptic, contextContainer: ctxContainer });
        return;
    }
    if (activeIndex === 2) {
        logsView.analyzeCurrent();
    } else if (activeIndex === 1) {
        containersView.openAnalyzePicker();
    }
});

apiGet('/api/ai/status')
    .then((res) => {
        aiEnabled = Boolean(res?.enabled);
        agentEnabled = Boolean(res?.agent);
        syncAIButton();
    })
    .catch(() => {
        aiEnabled = false;
        agentEnabled = false;
        syncAIButton();
    });
const alertsView = createAlertsView(viewEls[3], {
    onCountChange(count) {
        alertsBadge.hidden = count <= 0;
        alertsBadge.textContent = count > 99 ? '99+' : String(count);
    },
});

function applyActiveTab(nextIdx) {
    if (nextIdx < 0 || nextIdx >= TABS.length || nextIdx === activeIndex) return;
    activeIndex = nextIdx;

    indicator.style.transform = `translate3d(${activeIndex * 100}%, 0, 0)`;
    tabBtns.forEach((btn, i) => {
        const isAct = i === activeIndex;
        btn.classList.toggle('active', isAct);
        btn.setAttribute('aria-selected', String(isAct));
    });
    viewEls.forEach((el, i) => {
        const isAct = i === activeIndex;
        el.hidden = !isAct;
        el.classList.toggle('active', isAct);
    });

    // Manage live log WS, chart animation pause & lazy view refresh on enter
    syncAIButton();
    serverView.setActive(activeIndex === 0);
    logsView.setActive(activeIndex === 2);
    if (activeIndex === 1) containersView.refresh();
    if (activeIndex === 2) containersView.ensureLoaded();
    if (activeIndex === 3) alertsView.refresh();
}

const sheetBackdrop = document.getElementById('sheet-backdrop');
const swipeCtrl = createTabSwipeController(document.getElementById('viewport'), {
    getActiveIndex: () => activeIndex,
    getTabCount: () => TABS.length,
    isBlocked: () => sheetBackdrop.classList.contains('open'),
    onApplyTab: applyActiveTab,
    haptic,
});

function switchTab(nextIdx) {
    swipeCtrl.animateTo(nextIdx);
}

tabBtns.forEach((btn, idx) => {
    btn.addEventListener('click', () => switchTab(idx));
});

themeBtn.addEventListener('click', () => {
    haptic('light');
    applyTheme(currentTheme === 'dark' ? 'light' : 'dark', true);
    requestAnimationFrame(() => serverView.redraw());
});

const viewportEl = document.getElementById('viewport');
const refreshBtn = document.getElementById('refresh-btn');
let flashTimer = null;

function triggerRefreshFeedback() {
    refreshBtn.classList.remove('spinning');
    viewportEl.classList.remove('refresh-flash');
    void refreshBtn.offsetWidth;
    refreshBtn.classList.add('spinning');
    viewportEl.classList.add('refresh-flash');
    if (flashTimer) clearTimeout(flashTimer);
    flashTimer = setTimeout(() => {
        refreshBtn.classList.remove('spinning');
        viewportEl.classList.remove('refresh-flash');
        flashTimer = null;
    }, 520);
}

function refreshActiveTab() {
    triggerRefreshFeedback();
    if (activeIndex === 0) return serverView.refresh();
    if (activeIndex === 1) return containersView.refresh();
    if (activeIndex === 2) return logsView.refresh();
    if (activeIndex === 3) return alertsView.refresh();
}

refreshBtn.addEventListener('click', () => {
    haptic('light');
    refreshActiveTab();
    toast('Обновлено');
});

attachPullToRefresh({
    indicator: document.getElementById('ptr-indicator'),
    isBlocked: () => sheetBackdrop.classList.contains('open'),
    onRefresh: refreshActiveTab,
    haptic,
});
