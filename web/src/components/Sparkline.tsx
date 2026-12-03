import React, { useMemo } from 'react';
import type { SparklinePoint } from '../types';

interface SparklineProps {
  points?: SparklinePoint[];
  width?: number;
  height?: number;
  stroke?: string;
}

/** 轻量 SVG 迷你曲线：null 断线，不用 0 连线。 */
export const Sparkline: React.FC<SparklineProps> = ({
  points,
  width = 120,
  height = 32,
  stroke = '#2563eb',
}) => {
  const segments = useMemo(() => {
    const pts = (points || []).filter((p) => p && typeof p.t === 'string');
    const vals = pts.map((p) => (typeof p.latency_ms === 'number' ? p.latency_ms : null));
    const numeric = vals.filter((v): v is number => typeof v === 'number');
    if (numeric.length < 2) return [] as string[];
    const min = Math.min(...numeric);
    const max = Math.max(...numeric);
    const span = max - min || 1;
    const n = vals.length;
    const out: string[] = [];
    let cur: string[] = [];
    vals.forEach((v, i) => {
      if (v === null) {
        if (cur.length > 1) out.push(cur.join(' '));
        cur = [];
        return;
      }
      const x = n <= 1 ? 0 : (i / (n - 1)) * (width - 4) + 2;
      const y = height - 3 - ((v - min) / span) * (height - 6);
      cur.push(`${x.toFixed(1)},${y.toFixed(1)}`);
    });
    if (cur.length > 1) out.push(cur.join(' '));
    return out;
  }, [points, width, height]);

  if (segments.length === 0) {
    return <span className="text-[11px] font-mono tabular-nums text-slate-400">—</span>;
  }
  return (
    <svg width={width} height={height} className="shrink-0" aria-hidden="true">
      {segments.map((s, i) => (
        <polyline
          key={i}
          points={s}
          fill="none"
          stroke={stroke}
          strokeWidth={1.5}
          strokeLinejoin="round"
          strokeLinecap="round"
        />
      ))}
    </svg>
  );
};
