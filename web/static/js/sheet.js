/**
 * Bottom-sheet controller with 60fps mobile touch swipe-down,
 * PC 2-finger trackpad / mouse wheel swipe-down, and handle mouse drag.
 */
export function createSheet({ haptic } = {}) {
    const backdrop = document.getElementById('sheet-backdrop');
    const panel = document.getElementById('sheet-panel');
    const handle = document.getElementById('sheet-handle');
    const titleEl = document.getElementById('sheet-title');
    const bodyEl = document.getElementById('sheet-body');
    const closeBtn = document.getElementById('sheet-close');

    let isOpen = false;

    function open({ title, html, onMount }) {
        titleEl.textContent = title || '';
        bodyEl.innerHTML = html || '';
        panel.scrollTop = 0;
        panel.classList.remove('dragging');
        panel.style.transform = '';
        isOpen = true;
        backdrop.classList.add('open');
        backdrop.setAttribute('aria-hidden', 'false');
        document.body.style.overflow = 'hidden';
        onMount?.(bodyEl);
    }

    function close() {
        if (!isOpen) return;
        isOpen = false;
        backdrop.classList.remove('open');
        backdrop.setAttribute('aria-hidden', 'true');
        panel.classList.remove('dragging');
        panel.style.transform = '';
        document.body.style.overflow = '';
    }

    closeBtn.addEventListener('click', close);
    backdrop.addEventListener('click', (e) => {
        if (e.target === backdrop) close();
    });
    document.addEventListener('keydown', (e) => {
        if (e.key === 'Escape' && isOpen) close();
    });

    // ===== 1. Mobile 60fps swipe-down anywhere on sheet panel =====
    let swipeStartY = 0;
    let swipeStartX = 0;
    let swipeStartTime = 0;
    let swipeDeltaY = 0;
    let swipeActive = false;
    let swipeDragging = false;
    let swipeRafId = null;

    function renderSwipeFrame() {
        swipeRafId = null;
        if (!swipeDragging) return;
        const dy = Math.max(0, swipeDeltaY);
        panel.style.transform = `translate3d(0, ${dy}px, 0)`;
    }

    panel.addEventListener('touchstart', (e) => {
        if (!isOpen || e.touches.length !== 1) return;
        const onHeaderOrHandle = Boolean(e.target.closest('.sheet-handle-area, .sheet-header'));
        if (!onHeaderOrHandle && panel.scrollTop > 0) return;

        swipeStartY = e.touches[0].clientY;
        swipeStartX = e.touches[0].clientX;
        swipeStartTime = Date.now();
        swipeDeltaY = 0;
        swipeActive = true;
        swipeDragging = false;
    }, { passive: true });

    panel.addEventListener('touchmove', (e) => {
        if (!swipeActive || e.touches.length !== 1) return;
        const dy = e.touches[0].clientY - swipeStartY;
        const dx = e.touches[0].clientX - swipeStartX;

        if (!swipeDragging) {
            if (Math.abs(dx) > Math.abs(dy) * 1.2 && Math.abs(dx) > 10) {
                swipeActive = false;
                return;
            }
            if (dy < 8) {
                if (dy < -8) swipeActive = false;
                return;
            }
            const onHeaderOrHandle = Boolean(e.target.closest('.sheet-handle-area, .sheet-header'));
            if (!onHeaderOrHandle && panel.scrollTop > 0) {
                swipeActive = false;
                return;
            }
            swipeDragging = true;
            panel.classList.add('dragging');
        }

        if (e.cancelable) e.preventDefault();
        swipeDeltaY = Math.max(0, dy);
        if (swipeRafId === null) {
            swipeRafId = requestAnimationFrame(renderSwipeFrame);
        }
    }, { passive: false });

    function endTouchSwipe() {
        if (!swipeActive) return;
        swipeActive = false;
        if (swipeRafId !== null) {
            cancelAnimationFrame(swipeRafId);
            swipeRafId = null;
        }
        if (!swipeDragging) return;
        swipeDragging = false;
        panel.classList.remove('dragging');

        const elapsed = Math.max(1, Date.now() - swipeStartTime);
        const vy = swipeDeltaY / elapsed;
        if (swipeDeltaY > 80 || vy > 0.5) {
            haptic?.('light');
            close();
        } else {
            panel.style.transform = '';
        }
    }

    panel.addEventListener('touchend', endTouchSwipe);
    panel.addEventListener('touchcancel', endTouchSwipe);

    // ===== 2. PC mouse drag down on handle/header =====
    let mouseDragging = false;
    let mouseStartY = 0;
    let mouseStartTime = 0;
    let mouseDeltaY = 0;

    handle.addEventListener('mousedown', (e) => {
        if (!isOpen || e.button !== 0) return;
        mouseDragging = true;
        mouseStartY = e.clientY;
        mouseStartTime = Date.now();
        mouseDeltaY = 0;
        panel.classList.add('dragging');
        e.preventDefault();
    });

    window.addEventListener('mousemove', (e) => {
        if (!mouseDragging) return;
        mouseDeltaY = Math.max(0, e.clientY - mouseStartY);
        panel.style.transform = `translate3d(0, ${mouseDeltaY}px, 0)`;
    });

    window.addEventListener('mouseup', () => {
        if (!mouseDragging) return;
        mouseDragging = false;
        panel.classList.remove('dragging');
        const elapsed = Math.max(1, Date.now() - mouseStartTime);
        const vy = mouseDeltaY / elapsed;
        if (mouseDeltaY > 80 || vy > 0.5) {
            close();
        } else {
            panel.style.transform = '';
        }
    });

    // ===== 3. PC 2-finger trackpad / mouse wheel swipe-down (spotyboty physics) =====
    let wheelDevice = null;
    let wheelDeviceAt = 0;
    let wheelAccumY = 0;
    let wheelResetTimer = null;
    let wheelLockedUntil = 0;
    let lastScrollAt = 0;

    panel.addEventListener('scroll', () => {
        lastScrollAt = Date.now();
        wheelAccumY = 0;
    }, { passive: true });

    function getWheelGesture(e) {
        const now = Date.now();
        if (now - wheelDeviceAt > 260) {
            wheelDevice = null;
        }
        wheelDeviceAt = now;

        const absY = Math.abs(e.deltaY);
        const looksTouchpad = e.deltaMode === 0 && (absY < 40 || !Number.isInteger(e.deltaY) || e.deltaX !== 0);
        if (looksTouchpad) {
            wheelDevice = 'touchpad';
        } else if (!wheelDevice) {
            wheelDevice = 'mouse';
        }

        const isTouchpad = wheelDevice === 'touchpad';
        const isDown = isTouchpad ? (e.deltaY < 0) : (e.deltaY > 0);
        return { isTouchpad, isDown };
    }

    backdrop.addEventListener('wheel', (e) => {
        if (!isOpen || e.ctrlKey) return;
        const insideSheet = Boolean(e.target.closest('#sheet-panel'));
        if (!insideSheet && e.cancelable) e.preventDefault();

        const absX = Math.abs(e.deltaX);
        const absY = Math.abs(e.deltaY);
        if (absY < 4 || absY <= absX * 1.35) return;

        const { isTouchpad, isDown } = getWheelGesture(e);
        const onHeaderOrHandle = Boolean(e.target.closest('.sheet-handle-area, .sheet-header'));
        const canScroll = panel.scrollHeight > panel.clientHeight + 2;
        const atEdge = isTouchpad
            ? (panel.scrollTop <= 1)
            : (panel.scrollTop + panel.clientHeight >= panel.scrollHeight - 2);

        if (!isDown) {
            wheelAccumY = 0;
            if (!insideSheet || onHeaderOrHandle || !canScroll) {
                if (e.cancelable) e.preventDefault();
            }
            return;
        }

        if (insideSheet && !onHeaderOrHandle && canScroll && (!atEdge || (Date.now() - lastScrollAt) < 380)) {
            wheelAccumY = 0;
            return;
        }

        if (e.cancelable) e.preventDefault();

        if (wheelResetTimer) clearTimeout(wheelResetTimer);
        wheelResetTimer = setTimeout(() => {
            wheelAccumY = 0;
            wheelResetTimer = null;
        }, 200);

        const now = Date.now();
        if (now < wheelLockedUntil) return;

        wheelAccumY += e.deltaY;
        if (Math.abs(wheelAccumY) < 110) return;

        wheelAccumY = 0;
        wheelLockedUntil = now + 550;
        haptic?.('light');
        close();
    }, { passive: false });

    return { open, close };
}
