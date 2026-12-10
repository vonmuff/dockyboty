function getInitData() {
    return window.Telegram?.WebApp?.initData || '';
}

async function request(method, path, body) {
    const headers = {};
    const initData = getInitData();
    if (initData) {
        headers['X-Telegram-Init-Data'] = initData;
    }
    const opts = { method, headers };
    if (body !== undefined) {
        headers['Content-Type'] = 'application/json';
        opts.body = JSON.stringify(body);
    }

    const resp = await fetch(path, opts);
    const data = await resp.json().catch(() => ({}));
    if (!resp.ok) {
        throw new Error(data.error || `HTTP ${resp.status}`);
    }
    return data;
}

export function apiGet(path) {
    return request('GET', path);
}

export function apiPost(path, body) {
    return request('POST', path, body);
}

export function buildWSUrl(path) {
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const url = new URL(`${proto}//${window.location.host}${path}`);
    const initData = getInitData();
    if (initData) {
        url.searchParams.set('initData', initData);
    }
    return url.toString();
}

export function createReconnectingWS(path, { onMessage, onStatus }) {
    let ws = null;
    let closed = false;
    let retryMs = 1000;
    let timer = null;

    function connect() {
        if (closed) return;
        onStatus?.('connecting');
        ws = new WebSocket(buildWSUrl(path));

        ws.addEventListener('open', () => {
            retryMs = 1000;
            onStatus?.('online');
        });

        ws.addEventListener('message', (ev) => {
            try {
                onMessage?.(JSON.parse(ev.data));
            } catch {
                // ignore malformed frame
            }
        });

        ws.addEventListener('close', () => {
            if (closed) return;
            onStatus?.('offline');
            timer = setTimeout(() => {
                retryMs = Math.min(retryMs * 1.8, 12000);
                connect();
            }, retryMs);
        });

        ws.addEventListener('error', () => {
            ws?.close();
        });
    }

    connect();

    return {
        close() {
            closed = true;
            if (timer) clearTimeout(timer);
            if (ws) ws.close();
        },
    };
}
