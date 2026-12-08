/**
 * Two-phase horizontal tab swipe controller.
 * Phase 1: tracks finger with axis lock and edge rubber-banding.
 * Phase 2: commits slide-out -> switches tab -> slides new tab in from opposite side.
 */
export function attachTabSwipe(viewport, { getActiveIndex, getTabCount, getActiveView, onSwitch }) {
    let startX = 0;
    let startY = 0;
    let startTime = 0;
    let dx = 0;
    let locked = null; // 'x' | 'y' | null
    let tracking = false;
    let busy = false;

    function shouldIgnoreTarget(target) {
        if (!target) return true;
        return Boolean(target.closest('input, select, textarea, .log-terminal, .filter-row, .sheet-backdrop.open'));
    }

    viewport.addEventListener('touchstart', (e) => {
        if (busy || e.touches.length !== 1 || shouldIgnoreTarget(e.target)) return;
        const t = e.touches[0];
        startX = t.clientX;
        startY = t.clientY;
        startTime = performance.now();
        dx = 0;
        locked = null;
        tracking = true;
    }, { passive: true });

    viewport.addEventListener('touchmove', (e) => {
        if (!tracking || e.touches.length !== 1) return;
        const t = e.touches[0];
        const deltaX = t.clientX - startX;
        const deltaY = t.clientY - startY;

        if (!locked) {
            if (Math.abs(deltaX) < 10 && Math.abs(deltaY) < 10) return;
            locked = Math.abs(deltaX) > Math.abs(deltaY) * 1.2 ? 'x' : 'y';
            if (locked === 'y') {
                tracking = false;
                return;
            }
        }

        const idx = getActiveIndex();
        const maxIdx = getTabCount() - 1;
        const atEdge = (idx === 0 && deltaX > 0) || (idx === maxIdx && deltaX < 0);
        dx = atEdge ? deltaX * 0.24 : deltaX * 0.85;

        const view = getActiveView();
        if (!view) return;
        view.classList.remove('animating');
        view.classList.add('swiping');
        view.style.transform = `translate3d(${dx}px, 0, 0)`;
        const fade = Math.max(0.55, 1 - Math.abs(dx) / (viewport.clientWidth * 1.5));
        view.style.opacity = String(fade);
    }, { passive: true });

    function finishGesture() {
        if (!tracking) return;
        tracking = false;
        if (locked !== 'x') return;

        const view = getActiveView();
        if (!view) return;

        const idx = getActiveIndex();
        const maxIdx = getTabCount() - 1;
        const elapsed = Math.max(1, performance.now() - startTime);
        const velocity = Math.abs(dx) / elapsed;
        const threshold = Math.min(72, viewport.clientWidth * 0.18);

        let nextIdx = idx;
        if ((Math.abs(dx) > threshold || velocity > 0.4) && Math.abs(dx) > 20) {
            if (dx < 0 && idx < maxIdx) nextIdx = idx + 1;
            if (dx > 0 && idx > 0) nextIdx = idx - 1;
        }

        view.classList.remove('swiping');
        view.classList.add('animating');

        if (nextIdx === idx) {
            view.style.transform = 'translate3d(0, 0, 0)';
            view.style.opacity = '1';
            setTimeout(() => {
                view.classList.remove('animating');
                view.style.transform = '';
                view.style.opacity = '';
            }, 280);
            return;
        }

        // Phase 2: slide old view out, switch tab, slide new view in
        busy = true;
        const dir = nextIdx > idx ? -1 : 1;
        view.style.transform = `translate3d(${dir * 42}px, 0, 0)`;
        view.style.opacity = '0';

        setTimeout(() => {
            view.classList.remove('animating');
            view.style.transform = '';
            view.style.opacity = '';

            onSwitch(nextIdx);
            const nextView = getActiveView();
            if (nextView) {
                nextView.classList.remove('animating');
                nextView.style.transform = `translate3d(${-dir * 36}px, 0, 0)`;
                nextView.style.opacity = '0';
                // Force layout before animating in
                void nextView.offsetWidth;
                nextView.classList.add('animating');
                nextView.style.transform = 'translate3d(0, 0, 0)';
                nextView.style.opacity = '1';
                setTimeout(() => {
                    nextView.classList.remove('animating');
                    nextView.style.transform = '';
                    nextView.style.opacity = '';
                    busy = false;
                }, 280);
            } else {
                busy = false;
            }
        }, 120);
    }

    viewport.addEventListener('touchend', finishGesture, { passive: true });
    viewport.addEventListener('touchcancel', finishGesture, { passive: true });
}
