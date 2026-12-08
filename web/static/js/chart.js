/**
 * Lightweight DPR-aware Canvas area/line chart with zero external dependencies.
 */
export class LiveChart {
    constructor(canvas, { color = '#74d4a7', secondaryColor = null, maxVal = 100, autoScale = false } = {}) {
        this.canvas = canvas;
        this.ctx = canvas.getContext('2d');
        this.color = color;
        this.secondaryColor = secondaryColor;
        this.maxVal = maxVal;
        this.autoScale = autoScale;
        this.seriesA = [];
        this.seriesB = [];
    }

    setData(seriesA, seriesB = []) {
        this.seriesA = seriesA || [];
        this.seriesB = seriesB || [];
        this.draw();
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

        const padTop = 8;
        const padBottom = 8;
        const plotH = height - padTop - padBottom;

        // Grid lines
        const styles = getComputedStyle(document.documentElement);
        const gridColor = styles.getPropertyValue('--border-subtle').trim() || 'rgba(255,255,255,0.08)';
        ctx.strokeStyle = gridColor;
        ctx.lineWidth = 1;
        for (let i = 0; i <= 2; i++) {
            const y = padTop + (plotH / 2) * i;
            ctx.beginPath();
            ctx.moveTo(0, y);
            ctx.lineTo(width, y);
            ctx.stroke();
        }

        let maxY = this.maxVal;
        if (this.autoScale) {
            let peak = 1;
            for (const v of this.seriesA) if (v > peak) peak = v;
            for (const v of this.seriesB) if (v > peak) peak = v;
            maxY = peak * 1.15;
        }

        this.drawSeries(ctx, this.seriesA, this.color, width, padTop, plotH, maxY, true);
        if (this.secondaryColor && this.seriesB.length > 0) {
            this.drawSeries(ctx, this.seriesB, this.secondaryColor, width, padTop, plotH, maxY, false);
        }

        ctx.restore();
    }

    drawSeries(ctx, values, color, width, padTop, plotH, maxY, fillArea) {
        if (!values || values.length < 2) return;

        const stepX = width / (values.length - 1);
        const points = values.map((v, i) => ({
            x: i * stepX,
            y: padTop + plotH - Math.min(1, Math.max(0, v / maxY)) * plotH,
        }));

        if (fillArea) {
            const grad = ctx.createLinearGradient(0, padTop, 0, padTop + plotH);
            grad.addColorStop(0, `${color}44`);
            grad.addColorStop(1, `${color}00`);
            ctx.beginPath();
            ctx.moveTo(points[0].x, padTop + plotH);
            for (const p of points) ctx.lineTo(p.x, p.y);
            ctx.lineTo(points[points.length - 1].x, padTop + plotH);
            ctx.closePath();
            ctx.fillStyle = grad;
            ctx.fill();
        }

        ctx.beginPath();
        ctx.moveTo(points[0].x, points[0].y);
        for (let i = 1; i < points.length; i++) {
            const prev = points[i - 1];
            const curr = points[i];
            const midX = (prev.x + curr.x) / 2;
            ctx.quadraticCurveTo(prev.x, prev.y, midX, (prev.y + curr.y) / 2);
        }
        const last = points[points.length - 1];
        ctx.lineTo(last.x, last.y);
        ctx.strokeStyle = color;
        ctx.lineWidth = 2;
        ctx.lineJoin = 'round';
        ctx.lineCap = 'round';
        ctx.stroke();
    }
}
