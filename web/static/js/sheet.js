export function createSheet() {
    const backdrop = document.getElementById('sheet-backdrop');
    const panel = document.getElementById('sheet-panel');
    const handle = document.getElementById('sheet-handle');
    const titleEl = document.getElementById('sheet-title');
    const bodyEl = document.getElementById('sheet-body');
    const closeBtn = document.getElementById('sheet-close');

    let dragStartY = 0;
    let dragDelta = 0;
    let dragging = false;

    function open({ title, html, onMount }) {
        titleEl.textContent = title || '';
        bodyEl.innerHTML = html || '';
        panel.style.transform = '';
        backdrop.classList.add('open');
        backdrop.setAttribute('aria-hidden', 'false');
        document.body.style.overflow = 'hidden';
        onMount?.(bodyEl);
    }

    function close() {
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
        if (e.key === 'Escape' && backdrop.classList.contains('open')) close();
    });

    // Swipe down handle to dismiss
    handle.addEventListener('touchstart', (e) => {
        if (e.touches.length !== 1) return;
        dragStartY = e.touches[0].clientY;
        dragDelta = 0;
        dragging = true;
        panel.classList.add('dragging');
    }, { passive: true });

    handle.addEventListener('touchmove', (e) => {
        if (!dragging || e.touches.length !== 1) return;
        dragDelta = Math.max(0, e.touches[0].clientY - dragStartY);
        panel.style.transform = `translate3d(0, ${dragDelta}px, 0)`;
    }, { passive: true });

    function endDrag() {
        if (!dragging) return;
        dragging = false;
        panel.classList.remove('dragging');
        if (dragDelta > 80) {
            close();
        } else {
            panel.style.transform = '';
        }
    }

    handle.addEventListener('touchend', endDrag, { passive: true });
    handle.addEventListener('touchcancel', endDrag, { passive: true });

    return { open, close };
}
