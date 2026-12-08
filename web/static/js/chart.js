/**
 * Crisp angular sparkline/area chart with translucent tinted fill,
 * clean baseline, no grid clutter, and DPR scaling.
 */
export class LiveChart {
    constructor(canvas, {
        colorVar = '--accent',
        secondaryColorVar = null,
        maxVal = 100,
        autoScale = false,
        windowSize = 48,
    } = {}) {
        this.canvas = canvas;
        this.ctx = canvas.getContext('2d');
        this.colorVar = colorVar;
        this.secondaryColorVar = secondaryColorVar;
        this.maxVal = maxVal;
        this.autoScale = autoScale;
        this.windowSize = windowSize;
        this.seriesA = [];
        this.seriesB = [];
    }

    setData(seriesA, seriesB = []) {
        this.seriesA = seriesA || [];
        this.seriesB = seriesB || [];
        this.draw();
    }

    resolveColor(cssVar, fallback) {
        if (!cssVar) return fallback;
        const val = getComputedStyle(document.documentElement).getPropertyValue(cssVar).trim();
        return val || fallback;
    }

    draw() {
        const canvas = this.canvas;
        const rect = canvas.getBoundingClientRect();
        if (rect.width <= 0 || rect.height <= 0) return;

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

        const winA = this.padWindow(this.seriesA);
        const winB = secondaryColor ? this.padWindow(this.seriesB) : null;

        let maxY = this.maxVal;
        if (this.autoScale) {
            let peak = 1;
            for (const v of winA) if (v > peak) peak = v;
            if (winB) {
                for (const v of winB) if (v > peak) peak = v;
            }
            maxY = peak * 1.12;
        }

        // Subtle baseline across the bottom
        ctx.strokeStyle = this.withAlpha(primaryColor, 0.45);
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(0, baseY);
        ctx.lineTo(width, baseY);
        ctx.stroke();

        // Draw secondary series first (behind primary), then primary on top
        if (secondaryColor && winB) {
            this.drawAngularSeries(ctx, winB, secondaryColor, width, baseY, plotH, maxY, 0.16);
        }
        this.drawAngularSeries(ctx, winA, primaryColor, width, baseY, plotH, maxY, 0.22);

        ctx.restore();
    }

    padWindow(arr) {
        const n = this.windowSize;
        if (!arr || arr.length === 0) return new Array(n).fill(0);
        if (arr.length >= n) return arr.slice(-n);
        const out = new Array(n - arr.length).fill(0);
        for (let i = 0; i < arr.length; i++) out.push(arr[i]);
        return out;
    }

    drawAngularSeries(ctx, values, color, width, baseY, plotH, maxY, fillAlpha) {
        if (values.length < 2) return;
        const stepX = width / (values.length - 1);

        // Filled polygon
        ctx.beginPath();
        ctx.moveTo(0, baseY);
        for (let i = 0; i < values.length; i++) {
            const x = i * stepX;
            const norm = Math.min(1, Math.max(0, (Number(values[i]) || 0) / maxY));
            const y = baseY - norm * plotH;
            ctx.lineTo(x, y);
        }
        ctx.lineTo(width, baseY);
        ctx.closePath();
        ctx.fillStyle = this.withAlpha(color, fillAlpha);
        ctx.fill();

        // Crisp angular stroke
        ctx.beginPath();
        for (let i = 0; i < values.length; i++) {
            const x = i * stepX;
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
