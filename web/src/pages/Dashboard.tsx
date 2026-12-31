import { useNavigate } from 'react-router-dom';
import { api } from '../api.js';
import { Icon } from '../components/Icon.js';
import { SeverityBadge, StatusBadge } from '../components/StatusBadge.js';
import { useAsync } from '../hooks.js';
import { EVENT_TYPE_LABELS } from '../types.js';
import { formatDate, relativeTime, severityColor } from '../utils.js';

export default function Dashboard(): React.JSX.Element {
  const navigate = useNavigate();
  const { data, loading, error, reload } = useAsync(() => api.dashboard(), []);

  if (loading && !data) return <div className="loading">加载中…</div>;
  if (error) return <div className="alert error">加载失败：{error}</div>;
  if (!data) return <div className="loading">暂无数据</div>;

  const counts = data.counts;
  const unhealthy =
    (counts.expiring_soon ?? 0) +
    (counts.expired ?? 0) +
    (counts.untrusted_chain ?? 0) +
    (counts.hostname_mismatch ?? 0) +
    (counts.unreachable ?? 0);

  return (
    <>
      <div className="page-head">
        <div>
          <h1>总览</h1>
          <p>HTTPS 证书状态与到期提醒一览</p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn" onClick={reload}>
            <Icon name="refresh" size={15} />
            刷新
          </button>
          <button
            type="button"
            className="btn primary"
            onClick={() => navigate('/monitors')}
          >
            <Icon name="shield" size={15} />
            管理监控目标
          </button>
        </div>
      </div>

      <div className="stat-grid">
        <div className="stat-card">
          <div className="label">
            <span className="dot" style={{ background: 'var(--accent)' }} />
            监控目标
          </div>
          <div className="value">{data.totals.monitors}</div>
          <div className="hint">
            已启用 {data.totals.enabled} · 未检测 {data.totals.unchecked}
          </div>
        </div>

        <div className="stat-card">
          <div className="label">
            <span className="dot" style={{ background: 'var(--success)' }} />
            证书正常
          </div>
          <div className="value">{data.totals.healthy}</div>
          <div className="hint">
            占比{' '}
            {data.totals.monitors > 0
              ? `${Math.round((data.totals.healthy / data.totals.monitors) * 100)}%`
              : '—'}
          </div>
        </div>

        <div className="stat-card">
          <div className="label">
            <span className="dot" style={{ background: 'var(--warning)' }} />
            需要关注
          </div>
          <div className="value">{unhealthy}</div>
          <div className="hint">
            即将过期 {counts.expiring_soon ?? 0} · 已过期 {counts.expired ?? 0}
          </div>
        </div>

        <div className="stat-card">
          <div className="label">
            <span className="dot" style={{ background: 'var(--danger)' }} />
            未处理告警
          </div>
          <div className="value">{data.totals.unacknowledgedEvents}</div>
          <div className="hint">
            <button
              type="button"
              className="btn sm ghost"
              onClick={() => navigate('/events')}
              style={{ padding: 0 }}
            >
              查看事件
              <Icon name="chevronRight" size={13} />
            </button>
          </div>
        </div>
      </div>

      <div className="grid-2">
        <section className="panel">
          <div className="panel-head">
            <h2>需要关注的目标</h2>
            <span className="sub">按剩余天数排序</span>
          </div>
          {data.attention.length === 0 ? (
            <div className="empty">
              <div className="icon">
                <Icon name="checkCircle" size={30} />
              </div>
              <p>所有证书状态正常</p>
              <div className="sub">新增监控目标后这里会显示异常的证书</div>
            </div>
          ) : (
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>名称</th>
                    <th>状态</th>
                    <th>剩余</th>
                    <th>到期时间</th>
                  </tr>
                </thead>
                <tbody>
                  {data.attention.map((monitor) => (
                    <tr
                      key={monitor.id}
                      className="clickable"
                      onClick={() => navigate(`/monitors/${monitor.id}`)}
                    >
                      <td>
                        <div>{monitor.name}</div>
                        <div className="muted-2 mono">
                          {monitor.host}:{monitor.port}
                        </div>
                      </td>
                      <td>
                        <StatusBadge status={monitor.current_status} />
                      </td>
                      <td className="num">
                        {monitor.days_remaining === null
                          ? '—'
                          : `${monitor.days_remaining} 天`}
                      </td>
                      <td className="muted">{formatDate(monitor.current_expires_at)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </section>

        <section className="panel">
          <div className="panel-head">
            <h2>最近事件</h2>
            <span className="sub">共 {data.totals.unacknowledgedEvents} 条待处理</span>
          </div>
          <div className="panel-body">
            {data.recentEvents.length === 0 ? (
              <div className="empty">
                <div className="icon">
                  <Icon name="clock" size={30} />
                </div>
                <p>暂无事件</p>
              </div>
            ) : (
              <div className="timeline">
                {data.recentEvents.map((event) => (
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
                      </div>
                      {event.message ? (
                        <div className="timeline-desc">{event.message}</div>
                      ) : null}
                      <div className="timeline-time">{relativeTime(event.created_at)}</div>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        </section>
      </div>
    </>
  );
}
