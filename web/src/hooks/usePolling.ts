import { useCallback, useEffect, useRef, useState } from 'react';

export interface PollingState<T> {
  data: T | null;
  error: string | null;
  loading: boolean;
  refreshing: boolean;
  lastUpdated: string | null;
  refresh: () => void;
}

/**
 * 轮询 Hook：页面不可见暂停；刷新时保留旧数据（只置 refreshing），
 * 失败保留上次成功数据与时间戳。intervalSec<=0 表示不自动刷新。
 */
export function usePolling<T>(
  fetcher: () => Promise<T>,
  intervalSec: number,
  deps: unknown[] = []
): PollingState<T> {
  const [data, setData] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [lastUpdated, setLastUpdated] = useState<string | null>(null);
  const fetcherRef = useRef(fetcher);
  fetcherRef.current = fetcher;
  const aliveRef = useRef(true);

  const run = useCallback(async (isFirst: boolean) => {
    if (isFirst) setLoading(true);
    else setRefreshing(true);
    try {
      const res = await fetcherRef.current();
      if (!aliveRef.current) return;
      setData(res);
      setError(null);
      setLastUpdated(new Date().toISOString());
    } catch (e: unknown) {
      if (!aliveRef.current) return;
      const msg = e instanceof Error ? e.message : '请求失败';
      setError(msg);
    } finally {
      if (aliveRef.current) {
        setLoading(false);
        setRefreshing(false);
      }
    }
  }, []);

  const refresh = useCallback(() => {
    void run(false);
  }, [run]);

  useEffect(() => {
    aliveRef.current = true;
    void run(true);
    return () => {
      aliveRef.current = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  useEffect(() => {
    if (intervalSec <= 0) return;
    const timer = window.setInterval(() => {
      if (document.visibilityState !== 'visible') return;
      void run(false);
    }, intervalSec * 1000);
    return () => window.clearInterval(timer);
  }, [intervalSec, run]);

  return { data, error, loading, refreshing, lastUpdated, refresh };
}
