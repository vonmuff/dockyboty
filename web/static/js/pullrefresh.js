/**
 * Mobile pull-to-refresh controller with rubber-band physics,
 * vertical axis lock (never fights horizontal tab swipes), and haptic arming.
 */
export function attachPullToRefresh({ indicator, isBlocked, onRefresh, haptic }) {
    if (!indicator) return;

    const iconEl = indicator.querySelector('.ptr-icon');
    const textEl = indicator.querySelector('.ptr-text');

    let startX = 0;
    let startY = 0;
    let tracking = false;
    let locked = null; // 'y' | 'x' | null
    let pull = 0;
    let armed = false;
    let refreshing = false;

    const ARM_THRESHOLD = 54;
    const MAX_PULL = 82;

    function resetIndicator() {
        indicator.classList.remove('pulling', 'armed', 'refreshing');
        indicator.style.height = '0px';
        indicator.style.opacity = '0';
        if (iconEl) iconEl.style.transform = '';
    }

    document.addEventListener('touchstart', (e) => {
        if (refreshing || isBlocked?.() || e.touches.length !== 1) return;
        if (window.scrollY > 1) return;
        if (e.target?.closest?.('.app-header, .log-terminal, .chart-canvas, input, select, textarea, .sheet-backdrop.open')) return;

        startX = e.touches[0].clientX;
        startY = e.touches[0].clientY;
        pull = 0;
        armed = false;
        locked = null;
        tracking = true;
    }, { passive: true });

    document.addEventListener('touchmove', (e) => {
        if (!tracking || refreshing || e.touches.length !== 1) return;

        const dx = e.touches[0].clientX - startX;
        const dy = e.touches[0].clientY - startY;

        if (!locked) {
            if (Math.abs(dx) < 10 && Math.abs(dy) < 10) return;
            if (dy > 0 && dy > Math.abs(dx) * 1.35 && window.scrollY <= 1) {
                locked = 'y';
                indicator.classList.add('pulling');
            } else {
                locked = 'x';
                tracking = false;
                return;
            }
        }

        if (dy <= 0) {
            pull = 0;
            resetIndicator();
            return;
        }

        if (e.cancelable) e.preventDefault();
        pull = Math.min(MAX_PULL, dy * 0.46);
        const progress = Math.min(1, pull / ARM_THRESHOLD);

        indicator.style.height = `${pull.toFixed(1)}px`;
        indicator.style.opacity = `${Math.min(1, progress * 1.15).toFixed(2)}`;
        if (iconEl) {
            iconEl.style.transform = `rotate(${Math.round(progress * 180)}deg)`;
        }

        const nowArmed = pull >= ARM_THRESHOLD;
        if (nowArmed !== armed) {
            armed = nowArmed;
            indicator.classList.toggle('armed', armed);
            if (textEl) textEl.textContent = armed ? 'Отпустите для обновления' : 'Потяните для обновления';
            if (armed) haptic?.('light');
        }
    }, { passive: false });

    async function finishPull() {
        if (!tracking) return;
        tracking = false;
        if (locked !== 'y') {
            locked = null;
            return;
        }
        locked = null;
        indicator.classList.remove('pulling');

        if (!armed) {
            resetIndicator();
            return;
        }

        refreshing = true;
        armed = false;
        indicator.classList.remove('armed');
        indicator.classList.add('refreshing');
        indicator.style.height = '44px';
        indicator.style.opacity = '1';
        if (textEl) textEl.textContent = 'Обновление...';

        try {
            await Promise.all([
                Promise.resolve(onRefresh?.()),
                new Promise((r) => setTimeout(r, 380)),
            ]);
        } finally {
            refreshing = false;
            resetIndicator();
            if (textEl) textEl.textContent = 'Потяните для обновления';
        }
    }

    document.addEventListener('touchend', finishPull, { passive: true });
    document.addEventListener('touchcancel', finishPull, { passive: true });
}
