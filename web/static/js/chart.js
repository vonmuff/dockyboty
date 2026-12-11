/**
 * Crisp angular sparkline/area chart with continuous 60fps conveyor scrolling,
 * smooth Y-axis auto-scale damping, interactive touch/mouse scrub crosshair, and DPR scaling.
 */
export class LiveChart {
    constructor(canvas, {
        colorVar = '--accent',
        secondaryColorVar = null,
        maxVal = 100,
        minScale = 1,
        autoScale = false,
        windowSize = 48,
        tickDurationMs = 1950,
        thresholds = null,
        peakFormatter = null,
        onScrub = null,
        haptic = null,
    } = {}) {
        this.canvas = canvas;
        this.ctx = canvas.getContext('2d');
        this.colorVar = colorVar;
        this.secondaryColorVar = secondaryColorVar;
        this.maxVal = maxVal;
        this.minScale = minScale;
        this.autoScale = autoScale;
        this.windowSize = windowSize;
        this.tickDurationMs = tickDurationMs;
        this.thresholds = thresholds;
        this.peakFormatter = peakFormatter;
        this.onScrub = onScrub;
        this.haptic = haptic;

        this.seriesA = [];
        this.seriesB = [];
        this.progress = 1;
        this.animStart = 0;
        this.rafId = null;
        this.displayedMaxY = maxVal;
        this.targetMaxY = maxVal;

        // Scrub state: index within padded window (0..windowSize), or null
        this.scrubWinIdx = null;
        this.lastHapticIdx = null;
        this.attachScrub();
    }

    attachScrub() {
        const updateFromClientX = (clientX, isTouch) => {
            const rect = this.canvas.getBoundingClientRect();
            if (rect.width <= 0) return;
            const relX = Math.max(0, Math.min(rect.width, clientX - rect.left));
            const stepX = rect.width / (this.windowSize - 1);
            const offsetX = this.progress * stepX;
            const rawIdx = Math.round((relX + offsetX) / stepX);
            const count = this.windowSize + 1;
            const clampedIdx = Math.max(0, Math.min(count - 1, rawIdx));

            // Map padded window index -> offset from end of seriesA (0 = newest)
            const offsetFromEnd = (count - 1) - clampedIdx;
            if (offsetFromEnd >= this.seriesA.length) {
                // Clamp to oldest available sample
                if (this.seriesA.length === 0) return;
                this.scrubWinIdx = count - this.seriesA.length;
            } else {
                this.scrubWinIdx = clampedIdx;
            }

            const finalOffsetFromEnd = (count - 1) - this.scrubWinIdx;
            if (isTouch && this.lastHapticIdx !== this.scrubWinIdx) {
                this.lastHapticIdx = this.scrubWinIdx;
                this.haptic?.('selection');
            }
            this.onScrub?.(finalOffsetFromEnd);
            this.draw();
        };

        const clearScrub = () => {
            if (this.scrubWinIdx === null) return;
            this.scrubWinIdx = null;
            this.lastHapticIdx = null;
            this.onScrub?.(null);
            this.draw();
        };

        // PC mouse: press and hold left button to scrub (ignores casual hover)
        let mouseScrubbing = false;

        this.canvas.addEventListener('mousedown', (e) => {
            if (e.button !== 0) return;
            mouseScrubbing = true;
            e.preventDefault();
            updateFromClientX(e.clientX, false);
        });

        window.addEventListener('mousemove', (e) => {
            if (!mouseScrubbing) return;
            updateFromClientX(e.clientX, false);
        });

        const endMouseScrub = () => {
            if (!mouseScrubbing) return;
            mouseScrubbing = false;
            clearScrub();
        };
        window.addEventListener('mouseup', endMouseScrub);
        window.addEventListener('blur', endMouseScrub);

        // Mobile touch: require a short long-press (~280ms without dragging) so normal swipes & scroll never get hijacked
        const LONG_PRESS_MS = 280;
        const MOVE_CANCEL_PX = 8;
        let touchTimer = null;
        let touchScrubbing = false;
        let touchStartX = 0;
        let touchStartY = 0;

        const cancelTouchTimer = () => {
            if (touchTimer !== null) {
                clearTimeout(touchTimer);
                touchTimer = null;
            }
        };

        const endTouchScrub = () => {
            cancelTouchTimer();
            touchScrubbing = false;
            clearScrub();
        };

        this.canvas.addEventListener('touchstart', (e) => {
            if (e.touches.length !== 1) {
                endTouchScrub();
                return;
            }
            const t = e.touches[0];
            touchStartX = t.clientX;
            touchStartY = t.clientY;
            touchScrubbing = false;
            cancelTouchTimer();

            touchTimer = setTimeout(() => {
                touchTimer = null;
                touchScrubbing = true;
                this.haptic?.('light');
                updateFromClientX(touchStartX, true);
            }, LONG_PRESS_MS);
        }, { passive: true });

        this.canvas.addEventListener('touchmove', (e) => {
            if (e.touches.length !== 1) {
                endTouchScrub();
                return;
            }
            const t = e.touches[0];
            if (!touchScrubbing) {
                if (touchTimer !== null) {
                    const dx = t.clientX - touchStartX;
                    const dy = t.clientY - touchStartY;
                    if (dx * dx + dy * dy > MOVE_CANCEL_PX * MOVE_CANCEL_PX) {
                        cancelTouchTimer();
                    }
                }
                return;
            }
            if (e.cancelable) e.preventDefault();
            e.stopPropagation();
            updateFromClientX(t.clientX, true);
        }, { passive: false });

        this.canvas.addEventListener('touchend', endTouchScrub, { passive: true });
        this.canvas.addEventListener('touchcancel', endTouchScrub, { passive: true });
    }

    setData(seriesA, seriesB = [], { animate = false } = {}) {
        this.seriesA = seriesA || [];
        this.seriesB = seriesB || [];

        const winA = this.padWindow(this.seriesA, this.windowSize + 1);
        const winB = this.secondaryColorVar ? this.padWindow(this.seriesB, this.windowSize + 1) : null;
        this.targetMaxY = this.computeMax(winA, winB);

        if (!animate || document.hidden) {
            this.progress = 1;
            this.displayedMaxY = this.targetMaxY;
            this.stopLoop();
            this.draw();
            return;
        }

        if (this.displayedMaxY <= 0) {
            this.displayedMaxY = this.targetMaxY;
        }
        this.animStart = performance.now();
        this.progress = 0;
        this.startLoop();
    }

    startLoop() {
        if (this.rafId !== null) return;
        const step = (now) => {
            this.rafId = null;
            if (document.hidden) {
                this.progress = 1;
                this.displayedMaxY = this.targetMaxY;
                return;
            }

            const elapsed = now - this.animStart;
            this.progress = Math.min(1, Math.max(0, elapsed / this.tickDurationMs));

            const diff = this.targetMaxY - this.displayedMaxY;
            if (Math.abs(diff) > this.targetMaxY * 0.004) {
                this.displayedMaxY += diff * 0.14;
            } else {
                this.displayedMaxY = this.targetMaxY;
            }

            const rendered = this.draw();
            const stillMoving = this.progress < 1 || this.displayedMaxY !== this.targetMaxY;
            if (rendered && stillMoving) {
                this.rafId = requestAnimationFrame(step);
            }
        };
        this.rafId = requestAnimationFrame(step);
    }

    stopLoop() {
        if (this.rafId !== null) {
            cancelAnimationFrame(this.rafId);
            this.rafId = null;
        }
    }

    resolveColor(cssVar, fallback) {
        if (!cssVar) return fallback;
        const val = getComputedStyle(document.documentElement).getPropertyValue(cssVar).trim();
        return val || fallback;
    }

    computeMax(a, b) {
        if (!this.autoScale) return this.maxVal;
        let peak = 0;
        for (const v of a) if (v > peak) peak = v;
        if (b) {
            for (const v of b) if (v > peak) peak = v;
        }
        return Math.max(this.minScale, peak * 1.12);
    }

    draw() {
        const canvas = this.canvas;
        const rect = canvas.getBoundingClientRect();
        if (rect.width <= 0 || rect.height <= 0) return false;

        const dpr = Math.min(window.devicePixelRatio || 1, 2);
        const w = Math.round(rect.width * dpr);
        const h = Math.round(rect.height * dpr);
        if (canvas.width !== w || canvas.height !== h) {
            canvas.width = w;
            canvas.height = h;
        }

        const ctx = this.ctx;
        ctx.save();
        ctx.scale(dpr, dpr);
        const width = rect.width;
        const height = rect.height;
        ctx.clearRect(0, 0, width, height);

        const padTop = 6;
        const padBottom = 2;
        const baseY = height - padBottom;
        const plotH = baseY - padTop;

        let activeColorVar = this.colorVar;
        if (this.thresholds && this.seriesA.length > 0) {
            const latest = Number(this.seriesA[this.seriesA.length - 1]) || 0;
            if (this.thresholds.crit && latest >= this.thresholds.crit) {
                activeColorVar = '--danger';
            } else if (this.thresholds.warn && latest >= this.thresholds.warn) {
                activeColorVar = '--warning';
            }
        }

        const primaryColor = this.resolveColor(activeColorVar, '#74d4a7');
        const secondaryColor = this.secondaryColorVar ? this.resolveColor(this.secondaryColorVar, '#b4befe') : null;
        const cardBg = this.resolveColor('--bg-card', '#18181f');
        const mutedColor = this.resolveColor('--text-secondary', '#9ca3af');

        const count = this.windowSize + 1;
        const winA = this.padWindow(this.seriesA, count);
        const winB = secondaryColor ? this.padWindow(this.seriesB, count) : null;
        const maxY = Math.max(1, this.displayedMaxY);

        ctx.beginPath();
        ctx.rect(0, 0, width, height);
        ctx.clip();

        // Subtle baseline across the bottom
        ctx.strokeStyle = this.withAlpha(primaryColor, 0.45);
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(0, baseY);
        ctx.lineTo(width, baseY);
        ctx.stroke();

        const stepX = width / (this.windowSize - 1);
        const offsetX = this.progress * stepX;

        if (secondaryColor && winB) {
            this.drawAngularSeries(ctx, winB, secondaryColor, stepX, offsetX, baseY, plotH, maxY, 0.16);
        }
        this.drawAngularSeries(ctx, winA, primaryColor, stepX, offsetX, baseY, plotH, maxY, 0.22);

        // Subtle peak scale label for auto-scaled charts (e.g. Network)
        if (this.peakFormatter && this.autoScale) {
            let peak = 0;
            for (const v of winA) if (v > peak) peak = v;
            if (winB) {
                for (const v of winB) if (v > peak) peak = v;
            }
            if (peak > 0) {
                ctx.save();
                ctx.font = '500 10px "JetBrains Mono", ui-monospace, monospace';
                ctx.fillStyle = this.withAlpha(mutedColor, 0.65);
                ctx.textAlign = 'right';
                ctx.textBaseline = 'top';
                ctx.fillText(this.peakFormatter(peak), width - 2, 2);
                ctx.restore();
            }
        }

        // Interactive scrub crosshair & point markers
        if (this.scrubWinIdx !== null && this.scrubWinIdx >= 0 && this.scrubWinIdx < count) {
            const sx = this.scrubWinIdx * stepX - offsetX;
            if (sx >= -2 && sx <= width + 2) {
                ctx.save();
                ctx.strokeStyle = this.withAlpha(primaryColor, 0.55);
                ctx.lineWidth = 1;
                ctx.setLineDash([3, 3]);
                ctx.beginPath();
                ctx.moveTo(sx, padTop);
                ctx.lineTo(sx, baseY);
                ctx.stroke();
                ctx.restore();

                if (secondaryColor && winB) {
                    const normB = Math.min(1, Math.max(0, (Number(winB[this.scrubWinIdx]) || 0) / maxY));
                    this.drawDot(ctx, sx, baseY - normB * plotH, secondaryColor, cardBg);
                }
                const normA = Math.min(1, Math.max(0, (Number(winA[this.scrubWinIdx]) || 0) / maxY));
                this.drawDot(ctx, sx, baseY - normA * plotH, primaryColor, cardBg);
            }
        }

        ctx.restore();
        return true;
    }

    drawDot(ctx, x, y, color, ringColor) {
        ctx.beginPath();
        ctx.arc(x, y, 4.2, 0, Math.PI * 2);
        ctx.fillStyle = color;
        ctx.fill();
        ctx.lineWidth = 1.8;
        ctx.strokeStyle = ringColor;
        ctx.stroke();
    }

    padWindow(arr, n) {
        if (!arr || arr.length === 0) return new Array(n).fill(0);
        if (arr.length >= n) return arr.slice(-n);
        const out = new Array(n - arr.length).fill(0);
        for (let i = 0; i < arr.length; i++) out.push(arr[i]);
        return out;
    }

    drawAngularSeries(ctx, values, color, stepX, offsetX, baseY, plotH, maxY, fillAlpha) {
        if (values.length < 2) return;

        const firstX = -offsetX;
        const lastX = (values.length - 1) * stepX - offsetX;

        ctx.beginPath();
        ctx.moveTo(firstX, baseY);
        for (let i = 0; i < values.length; i++) {
            const x = i * stepX - offsetX;
            const norm = Math.min(1, Math.max(0, (Number(values[i]) || 0) / maxY));
            ctx.lineTo(x, baseY - norm * plotH);
        }
        ctx.lineTo(lastX, baseY);
        ctx.closePath();
        ctx.fillStyle = this.withAlpha(color, fillAlpha);
        ctx.fill();

        ctx.beginPath();
        for (let i = 0; i < values.length; i++) {
            const x = i * stepX - offsetX;
            const norm = Math.min(1, Math.max(0, (Number(values[i]) || 0) / maxY));
            const y = baseY - norm * plotH;
            if (i === 0) ctx.moveTo(x, y);
            else ctx.lineTo(x, y);
        }
        ctx.strokeStyle = color;
        ctx.lineWidth = 1.9;
        ctx.lineJoin = 'bevel';
        ctx.lineCap = 'round';
        ctx.stroke();
    }

    withAlpha(hexOrRgb, alpha) {
        const c = hexOrRgb.trim();
        if (c.startsWith('#') && (c.length === 7 || c.length === 4)) {
            let r, g, b;
            if (c.length === 7) {
                r = parseInt(c.slice(1, 3), 16);
                g = parseInt(c.slice(3, 5), 16);
                b = parseInt(c.slice(5, 7), 16);
            } else {
                r = parseInt(c[1] + c[1], 16);
                g = parseInt(c[2] + c[2], 16);
                b = parseInt(c[3] + c[3], 16);
            }
            return `rgba(${r}, ${g}, ${b}, ${alpha})`;
        }
        return c;
    }
}
