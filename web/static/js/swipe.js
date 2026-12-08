/**
 * 60fps 2-phase tab swipe controller (touch + PC 2-finger trackpad with anti-inertia),
 * matching the exact physics and feel of spotyboty.
 */
export function createTabSwipeController(viewport, {
    getActiveIndex,
    getTabCount,
    isBlocked,
    onApplyTab,
    haptic,
}) {
    let switchTimer = null;

    // Touch state
    let startX = 0;
    let startY = 0;
    let startTime = 0;
    let deltaX = 0;
    let active = false;
    let locked = null; // 'horizontal' | 'vertical' | null
    let rafId = null;

    // Trackpad wheel + anti-inertia state
    let wheelAccumX = 0;
    let wheelLocked = false;
    let wheelLockedAt = 0;
    let wheelResetTimer = null;
    let wheelSuppressUntil = 0;
    let wheelSuppressHardEnd = 0;
    let wheelLastEventAt = 0;

    function suppressTouchpadMomentum(durationMs = 550) {
        const now = Date.now();
        wheelSuppressUntil = now + durationMs;
        wheelSuppressHardEnd = now + 1100;
        wheelLastEventAt = now;
    }

    function renderDragFrame() {
        rafId = null;
        if (!active || locked !== 'horizontal') return;
        const curIdx = getActiveIndex();
        const maxIdx = getTabCount() - 1;
        const atEdge = (curIdx <= 0 && deltaX > 0) || (curIdx >= maxIdx && deltaX < 0);

        const visualX = atEdge
            ? Math.max(-36, Math.min(36, deltaX * 0.22))
            : Math.max(-130, Math.min(130, deltaX * 0.65));
        const op = atEdge ? 1 : Math.max(0.72, 1 - Math.abs(visualX) / 420);

        viewport.style.transform = `translate3d(${visualX}px, 0, 0)`;
        viewport.style.opacity = `${op}`;
    }

    /**
     * 2-phase animated tab switch:
     * direction: -1 (swipe left -> next tab), +1 (swipe right -> prev tab)
     */
    function animateTo(targetIdx, direction = 0, dragOffsetPx = 0) {
        const curIdx = getActiveIndex();
        if (targetIdx < 0 || targetIdx >= getTabCount() || targetIdx === curIdx) return;

        const dir = direction !== 0 ? direction : (targetIdx > curIdx ? -1 : 1);

        if (switchTimer) {
            clearTimeout(switchTimer);
            switchTimer = null;
        }

        const currentOffset = Math.min(130, Math.abs(dragOffsetPx) * 0.65);
        const exitX = dir * Math.max(72, currentOffset + 42);

        viewport.classList.remove('swiping');
        viewport.classList.add('swipe-out');
        viewport.style.transform = `translate3d(${exitX}px, 0, 0)`;
        viewport.style.opacity = '0';
        haptic?.('light');

        switchTimer = setTimeout(() => {
            switchTimer = null;
            onApplyTab(targetIdx);
            window.scrollTo(0, 0);

            viewport.classList.remove('swipe-out');
            viewport.classList.add('swiping');
            viewport.style.transform = `translate3d(${-dir * 26}px, 0, 0)`;
            viewport.style.opacity = '0';

            requestAnimationFrame(() => {
                requestAnimationFrame(() => {
                    viewport.classList.remove('swiping');
                    viewport.style.transform = '';
                    viewport.style.opacity = '';
                });
            });
        }, 155);
    }

    // ===== Mobile Touch Swipe =====
    document.addEventListener('touchstart', (e) => {
        if (isBlocked?.() || e.touches.length !== 1) return;
        if (e.target?.closest?.('.app-header, input, select, textarea, button, .log-terminal, .filter-row, .sheet-backdrop.open')) return;

        startX = e.touches[0].clientX;
        startY = e.touches[0].clientY;
        startTime = Date.now();
        deltaX = 0;
        locked = null;
        active = true;
    }, { passive: true });

    document.addEventListener('touchmove', (e) => {
        if (!active || e.touches.length !== 1) return;
        const dx = e.touches[0].clientX - startX;
        const dy = e.touches[0].clientY - startY;

        if (!locked) {
            if (Math.abs(dx) < 12 && Math.abs(dy) < 12) return;
            if (Math.abs(dx) > Math.abs(dy) * 1.35) {
                locked = 'horizontal';
                viewport.classList.remove('swipe-out');
                viewport.classList.add('swiping');
            } else {
                locked = 'vertical';
                active = false;
                return;
            }
        }

        if (locked === 'horizontal') {
            if (e.cancelable) e.preventDefault();
            deltaX = dx;
            if (rafId === null) {
                rafId = requestAnimationFrame(renderDragFrame);
            }
        }
    }, { passive: false });

    function endTouchSwipe() {
        if (!active) return;
        active = false;
        if (rafId !== null) {
            cancelAnimationFrame(rafId);
            rafId = null;
        }
        if (locked !== 'horizontal') {
            locked = null;
            return;
        }
        locked = null;

        const curIdx = getActiveIndex();
        const maxIdx = getTabCount() - 1;
        const elapsed = Math.max(1, Date.now() - startTime);
        const vx = Math.abs(deltaX) / elapsed;
        const triggered = Math.abs(deltaX) > 60 || vx > 0.42;
        const drag = deltaX;
        deltaX = 0;

        if (triggered && drag < 0 && curIdx < maxIdx) {
            animateTo(curIdx + 1, -1, drag);
        } else if (triggered && drag > 0 && curIdx > 0) {
            animateTo(curIdx - 1, 1, drag);
        } else {
            viewport.classList.remove('swiping', 'swipe-out');
            viewport.style.transform = '';
            viewport.style.opacity = '';
        }
    }

    document.addEventListener('touchend', endTouchSwipe);
    document.addEventListener('touchcancel', endTouchSwipe);

    // ===== PC Two-Finger Trackpad Horizontal Swipe (wheel + anti-inertia) =====
    window.addEventListener('wheel', (e) => {
        if (e.ctrlKey) return;

        const now = Date.now();
        if (now < wheelSuppressUntil) {
            if (e.cancelable) e.preventDefault();
            if (now - wheelLastEventAt < 90 && now < wheelSuppressHardEnd) {
                wheelSuppressUntil = Math.min(wheelSuppressHardEnd, now + 260);
            }
            wheelLastEventAt = now;
            return;
        }

        if (isBlocked?.()) return;
        if (e.target?.closest?.('.log-terminal, .filter-row, .sheet-backdrop.open')) return;

        const absX = Math.abs(e.deltaX);
        const absY = Math.abs(e.deltaY);
        if (absX < 4 || absX <= absY * 1.35) return;

        if (e.cancelable) e.preventDefault();

        if (wheelResetTimer) clearTimeout(wheelResetTimer);
        wheelResetTimer = setTimeout(() => {
            wheelAccumX = 0;
            wheelLocked = false;
            wheelResetTimer = null;
        }, 180);

        if (wheelLocked) {
            if (now - wheelLockedAt < 520) return;
            wheelLocked = false;
            wheelAccumX = 0;
        }

        wheelAccumX += e.deltaX;
        if (Math.abs(wheelAccumX) < 55) return;

        const goNext = wheelAccumX > 0;
        wheelAccumX = 0;
        wheelLocked = true;
        wheelLockedAt = now;

        const curIdx = getActiveIndex();
        const maxIdx = getTabCount() - 1;
        if (goNext && curIdx < maxIdx) {
            suppressTouchpadMomentum(550);
            animateTo(curIdx + 1, -1, 0);
        } else if (!goNext && curIdx > 0) {
            suppressTouchpadMomentum(550);
            animateTo(curIdx - 1, 1, 0);
        }
    }, { passive: false });

    return { animateTo };
}
