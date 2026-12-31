import { useCallback, useEffect, useRef, useState } from 'react';
import { api } from './api.js';
import type { CheckJob } from './types.js';

export interface AsyncState<T> {
  data: T | null;
  loading: boolean;
  error: string | null;
  reload: () => void;
}

/**
 * 轻量数据加载钩子：组件挂载时拉取数据，并通过 reload 手动刷新。
 */
export function useAsync<T>(loader: () => Promise<T>, deps: unknown[]): AsyncState<T> {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [nonce, setNonce] = useState(0);

  const reload = useCallback(() => {
    setNonce((value) => value + 1);
  }, []);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    loader()
      .then((result) => {
        if (cancelled) return;
        setData(result);
        setError(null);
      })
      .catch((cause: unknown) => {
        if (cancelled) return;
        setError(cause instanceof Error ? cause.message : String(cause));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, nonce]);

  return { data, loading, error, reload };
}

/**
 * 轮询批量检测任务进度。
 *
 * jobId 为空时返回 null；任务结束后再拉取一次便停止轮询，
 * 并只回调一次 onDone（用 ref 保存回调，避免父组件重渲染导致重复触发）。
 */
export function useCheckJob(
  jobId: string | null,
  onDone?: (job: CheckJob) => void,
): CheckJob | null {
  const [job, setJob] = useState<CheckJob | null>(null);
  const onDoneRef = useRef(onDone);
  onDoneRef.current = onDone;

  useEffect(() => {
    setJob(null);
    if (!jobId) return;

    let cancelled = false;
    let timer: number | undefined;
    let finished = false;

    const poll = async (): Promise<void> => {
      try {
        const result = await api.getCheckJob(jobId);
        if (cancelled) return;
        setJob(result.job);
        if (result.job.running) {
          timer = window.setTimeout(() => void poll(), 800);
        } else if (!finished) {
          finished = true;
          onDoneRef.current?.(result.job);
        }
      } catch {
        if (cancelled) return;
        timer = window.setTimeout(() => void poll(), 2000);
      }
    };

    void poll();
    return () => {
      cancelled = true;
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [jobId]);

  return job;
}
