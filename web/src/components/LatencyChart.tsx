import React, { useEffect, useMemo, useRef } from 'react';
import uPlot from 'uplot';
import 'uplot/dist/uPlot.min.css';
import type { NodeLatencySeries } from '../types';

const PALETTE = [
  '#2563eb', '#15803d', '#7c3aed', '#b45309', '#dc2626',
  '#0284c7', '#be185d', '#475569', '#0f766e', '#334155',
];

interface LatencyChartProps {
  series: NodeLatencySeries[];
  height?: number;
  emptyText?: string;
}

function buildData(series: NodeLatencySeries[]): { data: uPlot.AlignedData; labels: string[] } {
  const tsSet = new Set<number>();
  series.forEach((s) => {
    (s.points || []).forEach((p) => {
      const t = Date.parse(p.t);
      if (!Number.isNaN(t)) tsSet.add(Math.floor(t / 1000));
    });
  });
  const xs = Array.from(tsSet).sort((a, b) => a - b);
  const idx = new Map(xs.map((x, i) => [x, i]));
  const ysList: (number | null)[][] = series.map((s) => {
    const arr: (number | null)[] = new Array(xs.length).fill(null);
    (s.points || []).forEach((p) => {
      const t = Math.floor(Date.parse(p.t) / 1000);
      const i = idx.get(t);
      if (i === undefined) return;
      // 离线点断线：online=false 或 latency 为 null 一律 null，禁止用 0 连线
      arr[i] = p.online === false || p.latency_ms == null || typeof p.latency_ms !== 'number' ? null : p.latency_ms;
    });
    return arr;
  });
  return { data: [xs, ...ysList] as uPlot.AlignedData, labels: series.map((s) => s.name || s.node_id) };
}

/** uPlot 多节点延迟曲线：离线时段断线渲染。 */
export const LatencyChart: React.FC<LatencyChartProps> = ({ series, height = 280, emptyText }) => {
  const containerRef = useRef<HTMLDivElement>(null);
  const plotRef = useRef<uPlot | null>(null);

  const hasPoints = useMemo(
    () => series.some((s) => (s.points || []).some((p) => typeof p.latency_ms === 'number' && p.online !== false)),
    [series]
  );

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    if (!hasPoints) {
      if (plotRef.current) {
        plotRef.current.destroy();
        plotRef.current = null;
      }
      return;
    }
    const { data, labels } = buildData(series);
    const width = Math.max(320, el.clientWidth || 640);
    const opts: uPlot.Options = {
      width,
      height,
      legend: { show: true, live: true },
      cursor: { drag: { x: true, y: false } },
      scales: { x: { time: true }, y: { auto: true } },
      axes: [
        {
          stroke: '#475569',
          grid: { stroke: '#e2e8f0' },
          ticks: { stroke: '#cbd5e1' },
          font: '11px ui-monospace, SFMono-Regular, Menlo, monospace',
        },
        {
          label: 'ms',
          labelFont: '11px sans-serif',
          stroke: '#475569',
          grid: { stroke: '#e2e8f0' },
          ticks: { stroke: '#cbd5e1' },
          font: '11px ui-monospace, SFMono-Regular, Menlo, monospace',
          values: (_u, vals) => vals.map((v) => (v == null ? '' : String(Math.round(v)))),
        },
      ],
      series: [
        {},
        ...labels.map((label, i) => ({
          label,
          stroke: PALETTE[i % PALETTE.length],
          width: 1.5,
          spanGaps: false,
          points: { show: false },
          value: (_u: uPlot, v: number | null) => (v == null ? '离线/无样本' : `${Math.round(v)} ms`),
        })),
      ],
    };
    if (plotRef.current) {
      plotRef.current.setData(data);
      if (plotRef.current.series.length !== opts.series.length) {
        plotRef.current.destroy();
        plotRef.current = new uPlot(opts, data, el);
      }
    } else {
      plotRef.current = new uPlot(opts, data, el);
    }
    const onResize = () => {
      if (plotRef.current && containerRef.current) {
        plotRef.current.setSize({ width: Math.max(320, containerRef.current.clientWidth), height });
      }
    };
    window.addEventListener('resize', onResize);
    return () => window.removeEventListener('resize', onResize);
  }, [series, height, hasPoints]);

  useEffect(() => {
    return () => {
      if (plotRef.current) {
        plotRef.current.destroy();
        plotRef.current = null;
      }
    };
  }, []);

  if (!hasPoints) {
    return (
      <div
        className="flex items-center justify-center text-xs text-slate-500 border border-dashed border-slate-200 rounded-md bg-slate-50"
        style={{ height }}
      >
        {emptyText || '暂无探测记录'}
      </div>
    );
  }
  return <div ref={containerRef} className="w-full overflow-x-auto" />;
};
