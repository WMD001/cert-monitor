import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { api } from '../api.js';
import { Icon } from '../components/Icon.js';
import { SeverityBadge } from '../components/StatusBadge.js';
import { useAsync } from '../hooks.js';
import { EVENT_TYPE_LABELS } from '../types.js';
import { formatDateTime, relativeTime, severityColor } from '../utils.js';

type Filter = 'all' | 'open' | 'acked';

export default function Events(): React.JSX.Element {
  const navigate = useNavigate();
  const [filter, setFilter] = useState<Filter>('open');
  const [busyId, setBusyId] = useState<number | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const acknowledged = filter === 'open' ? false : filter === 'acked' ? true : undefined;
  const { data, loading, error, reload } = useAsync(
    () => api.listEvents(acknowledged !== undefined ? { acknowledged, limit: 200 } : { limit: 200 }),
    [filter],
  );

  const ack = async (id: number): Promise<void> => {
    setBusyId(id);
    setActionError(null);
    try {
      await api.ackEvent(id);
      reload();
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setBusyId(null);
    }
  };

  const items = data?.items ?? [];

  return (
    <>
      <div className="page-head">
        <div>
          <h1>告警事件</h1>
          <p>证书状态变更、到期预警与恢复记录</p>
        </div>
        <div className="page-actions">
          <div className="segmented">
            <button
              type="button"
              className={filter === 'open' ? 'active' : ''}
              onClick={() => setFilter('open')}
            >
              待处理
            </button>
            <button
              type="button"
              className={filter === 'all' ? 'active' : ''}
              onClick={() => setFilter('all')}
            >
              全部
            </button>
            <button
              type="button"
              className={filter === 'acked' ? 'active' : ''}
              onClick={() => setFilter('acked')}
            >
              已处理
            </button>
          </div>
        </div>
      </div>

      {actionError ? <div className="alert error">{actionError}</div> : null}

      <section className="panel">
        {loading && !data ? (
          <div className="loading">加载中…</div>
        ) : error ? (
          <div className="alert error" style={{ margin: 16 }}>
            加载失败：{error}
          </div>
        ) : items.length === 0 ? (
          <div className="empty">
            <div className="icon">
              <Icon name="inbox" size={30} />
            </div>
            <p>{filter === 'open' ? '没有待处理事件' : '暂无事件记录'}</p>
            <div className="sub">
              {filter === 'open' ? '所有告警都已确认' : '状态变化时会在这里留下记录'}
            </div>
          </div>
        ) : (
          <div className="panel-body">
            <div className="timeline">
              {items.map((event) => (
                <div className="timeline-item" key={event.id}>
                  <span
                    className="timeline-dot"
                    style={{ background: severityColor(event.severity) }}
                  />
                  <div className="timeline-body">
                    <div className="timeline-title">
                      <span>{event.title}</span>
                      <SeverityBadge severity={event.severity} />
                      <span className="badge neutral">
                        {EVENT_TYPE_LABELS[event.type] ?? event.type}
                      </span>
                      {event.acknowledged_at ? (
                        <span className="badge healthy">已确认</span>
                      ) : null}
                    </div>
                    {event.message ? (
                      <div className="timeline-desc">{event.message}</div>
                    ) : null}
                    <div className="timeline-time">
                      <button
                        type="button"
                        className="btn ghost sm"
                        style={{ padding: 0, marginRight: 10, display: 'inline-flex', alignItems: 'center', gap: 2 }}
                        onClick={() => navigate(`/monitors/${event.monitor_id}`)}
                      >
                        {event.monitor_name ?? `监控 #${event.monitor_id}`}
                        <Icon name="chevronRight" size={12} />
                      </button>
                      {relativeTime(event.created_at)} · {formatDateTime(event.created_at)}
                    </div>
                  </div>
                  {event.acknowledged_at ? null : (
                    <button
                      type="button"
                      className="btn sm"
                      disabled={busyId === event.id}
                      onClick={() => void ack(event.id)}
                    >
                      <Icon name={busyId === event.id ? 'loader' : 'check'} size={13} className={busyId === event.id ? 'spin' : undefined} />
                      {busyId === event.id ? '处理中…' : '确认'}
                    </button>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
      </section>
    </>
  );
}
