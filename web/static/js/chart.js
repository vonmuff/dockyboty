/**
 * Crisp angular sparkline/area chart with continuous 60fps conveyor scrolling,
 * smooth Y-axis auto-scale damping, translucent tinted fill, and DPR scaling.
 */
export class LiveChart {
    constructor(canvas, {
        colorVar = '--accent',
        secondaryColorVar = null,
        maxVal = 100,
        autoScale = false,
        windowSize = 48,
        tickDurationMs = 1950,
    } = {}) {
        this.canvas = canvas;
        this.ctx = canvas.getContext('2d');
        this.colorVar = colorVar;
        this.secondaryColorVar = secondaryColorVar;
        this.maxVal = maxVal;
        this.autoScale = autoScale;
        this.windowSize = windowSize;
        this.tickDurationMs = tickDurationMs;

        this.seriesA = [];
        this.seriesB = [];
        this.progress = 1;
        this.animStart = 0;
        this.rafId = null;
        this.displayedMaxY = maxVal;
        this.targetMaxY = maxVal;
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

            // Smoothly damp Y-axis scale transitions (prevents jumps on Network spikes)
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
        let peak = 1;
        for (const v of a) if (v > peak) peak = v;
        if (b) {
            for (const v of b) if (v > peak) peak = v;
        }
        return peak * 1.12;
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

        const primaryColor = this.resolveColor(this.colorVar, '#74d4a7');
        const secondaryColor = this.secondaryColorVar ? this.resolveColor(this.secondaryColorVar, '#b4befe') : null;

        const count = this.windowSize + 1;
        const winA = this.padWindow(this.seriesA, count);
        const winB = secondaryColor ? this.padWindow(this.seriesB, count) : null;
        const maxY = Math.max(1, this.displayedMaxY);

        // Clip horizontally so incoming/outgoing points glide cleanly at edges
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

        ctx.restore();
        return true;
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

        // Filled polygon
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

        // Crisp angular stroke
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
