import { useNavigate, useParams } from 'react-router-dom';
import { api } from '../api.js';
import { Icon } from '../components/Icon.js';
import { SeverityBadge, StatusBadge } from '../components/StatusBadge.js';
import { useAsync } from '../hooks.js';
import type { CertificateRecord } from '../types.js';
import { EVENT_TYPE_LABELS } from '../types.js';
import { formatDateTime, formatFrequency, relativeTime, severityColor } from '../utils.js';

interface ChainData {
  subjects: string[];
  issuers: string[];
  selfSigned: boolean;
  trusted: boolean;
  errors: string[];
}

function parseChain(cert: CertificateRecord | undefined): ChainData | null {
  if (!cert?.chain) return null;
  try {
    return JSON.parse(cert.chain) as ChainData;
  } catch {
    return null;
  }
}

function shortFingerprint(value: string | null): string {
  if (!value) return '—';
  const clean = value.replace(/:/g, '');
  return clean.length > 16 ? `${clean.slice(0, 8)}…${clean.slice(-8)}` : clean;
}

export default function MonitorDetail(): React.JSX.Element {
  const { id } = useParams();
  const navigate = useNavigate();
  const monitorId = Number(id);

  const { data, loading, error, reload } = useAsync(
    () => api.getMonitor(monitorId),
    [monitorId],
  );
  const events = useAsync(() => api.listEvents({ monitorId, limit: 50 }), [monitorId]);

  if (loading && !data) return <div className="loading">加载中…</div>;
  if (error) return <div className="alert error">加载失败：{error}</div>;
  if (!data) return <div className="loading">暂无数据</div>;

  const { monitor, certificates } = data;
  const latest = certificates[0];
  const chain = parseChain(latest);
  const sanList = (() => {
    if (!latest?.san) return [];
    try {
      const parsed = JSON.parse(latest.san);
      return Array.isArray(parsed) ? (parsed as string[]) : [];
    } catch {
      return [];
    }
  })();

  const days = monitor.days_remaining;
  const countdownColor =
    days === null
      ? 'var(--muted-2)'
      : days < 0
        ? 'var(--danger)'
        : days <= 7
          ? 'var(--danger)'
          : days <= 30
            ? 'var(--warning)'
            : 'var(--success)';

  return (
    <>
      <button
        type="button"
        className="btn ghost sm"
        style={{ marginBottom: 12 }}
        onClick={() => navigate('/monitors')}
      >
        <Icon name="arrowLeft" size={14} />
        返回监控目标
      </button>

      <div style={{ display: 'flex', justifyContent: 'flex-end', marginTop: -40, marginBottom: 8 }}>
        <button type="button" className="btn sm" onClick={reload}>
          <Icon name="refresh" size={14} />
          刷新数据
        </button>
      </div>

      <div className="detail-head">
        <div>
          <h1>
            {monitor.name}
            <StatusBadge status={monitor.current_status} />
            <SeverityBadge severity={monitor.current_severity} />
          </h1>
          <div className="target mono">
            {monitor.check_type === 'manual'
              ? `${monitor.host} · 手动到期提醒`
              : `${monitor.host}:${monitor.port}${monitor.sni ? ` · SNI ${monitor.sni}` : ''}${monitor.resolve_ip ? ` · 解析到 ${monitor.resolve_ip}` : ''}`}
          </div>
          <div className="muted-2" style={{ marginTop: 6 }}>
            最后检测 {relativeTime(monitor.last_checked_at)} · 下次检测{' '}
            {monitor.next_check_at ? relativeTime(monitor.next_check_at) : '—'}
            {monitor.last_error ? ` · ${monitor.last_error}` : ''}
          </div>
        </div>
        <div className="countdown">
          <div className="days" style={{ color: countdownColor }}>
            {days === null ? '—' : days < 0 ? `${-days}` : days}
          </div>
          <div className="label">{days === null ? '尚未检测' : days < 0 ? '天前已过期' : '天后到期'}</div>
        </div>
      </div>

      {monitor.check_type === 'manual' ? (
        <section className="panel">
          <div className="panel-head">
            <h2>到期信息</h2>
            <span className="sub">手动维护的到期时间</span>
          </div>
          <div className="panel-body">
            <div className="kv-grid">
              <div className="kv">
                <div className="k">资产标识</div>
                <div className="v mono">{monitor.host}</div>
              </div>
              <div className="kv">
                <div className="k">到期时间</div>
                <div className="v">{formatDateTime(monitor.manual_expires_at)}</div>
              </div>
              <div className="kv">
                <div className="k">预警提前天数</div>
                <div className="v">
                  {monitor.threshold_days === null
                    ? '默认 30/15/7/3 多级预警'
                    : `${monitor.threshold_days} 天起逐级提醒`}
                </div>
              </div>
              <div className="kv">
                <div className="k">检查周期</div>
                <div className="v">{formatFrequency(monitor.frequency_minutes)}</div>
              </div>
            </div>
            <div className="hint" style={{ marginTop: 12 }}>
              手动到期项不做 TLS 握手，也不产生证书采集记录；可在监控目标列表的「编辑」中修改到期日期。
            </div>
          </div>
        </section>
      ) : (
      <div className="grid-2">
        <section className="panel">
          <div className="panel-head">
            <h2>证书信息</h2>
            <span className="sub">
              {latest ? `采集于 ${relativeTime(latest.fetched_at)}` : '暂无采集记录'}
            </span>
          </div>
          <div className="panel-body">
            {latest ? (
              <div className="kv-grid">
                <div className="kv">
                  <div className="k">主体 Subject</div>
                  <div className="v mono">{latest.subject ?? '—'}</div>
                </div>
                <div className="kv">
                  <div className="k">颁发者 Issuer</div>
                  <div className="v mono">{latest.issuer ?? '—'}</div>
                </div>
                <div className="kv">
                  <div className="k">生效时间</div>
                  <div className="v">{formatDateTime(latest.valid_from)}</div>
                </div>
                <div className="kv">
                  <div className="k">到期时间</div>
                  <div className="v">{formatDateTime(latest.valid_to)}</div>
                </div>
                <div className="kv">
                  <div className="k">序列号</div>
                  <div className="v mono">{latest.serial_number ?? '—'}</div>
                </div>
                <div className="kv">
                  <div className="k">SHA-256 指纹</div>
                  <div className="v mono">{latest.fingerprint256 ?? '—'}</div>
                </div>
                <div className="kv">
                  <div className="k">公钥算法</div>
                  <div className="v">
                    {latest.key_algorithm ?? '—'}
                    {latest.key_size ? ` · ${latest.key_size} 位` : ''}
                  </div>
                </div>
                <div className="kv">
                  <div className="k">签名算法</div>
                  <div className="v">{latest.signature_algorithm ?? '—'}</div>
                </div>
                <div className="kv">
                  <div className="k">协商协议</div>
                  <div className="v">{latest.protocol ?? '—'}</div>
                </div>
                <div className="kv">
                  <div className="k">主机名校验</div>
                  <div className="v">
                    {latest.hostname_matches === 1 ? (
                      <span className="badge healthy">匹配</span>
                    ) : (
                      <span className="badge expired">不匹配</span>
                    )}
                  </div>
                </div>
                <div className="kv">
                  <div className="k">链信任</div>
                  <div className="v">
                    {latest.chain_trusted === 1 ? (
                      <span className="badge healthy">受信任</span>
                    ) : (
                      <span className="badge untrusted_chain">不受信任</span>
                    )}
                  </div>
                </div>
                <div className="kv" style={{ gridColumn: '1 / -1' }}>
                  <div className="k">备用名称 SAN</div>
                  <div className="v mono">
                    {sanList.length > 0 ? sanList.join('  ·  ') : '—'}
                  </div>
                </div>
              </div>
            ) : (
              <div className="empty">
                <p>尚无证书采集记录</p>
                <div className="sub">点击「立即检测」抓取一次</div>
              </div>
            )}
          </div>
        </section>

        <section className="panel">
          <div className="panel-head">
            <h2>证书链</h2>
            <span className="sub">
              {chain ? `${chain.subjects.length} 张证书` : '暂无数据'}
            </span>
          </div>
          <div className="panel-body">
            {chain && chain.subjects.length > 0 ? (
              <div className="chain">
                {chain.subjects.map((subject, index) => (
                  <div
                    key={`${subject}-${index}`}
                    className={`chain-node${chain.trusted ? '' : ' bad'}`}
                  >
                    <div className="role">
                      {index === 0 ? '叶子证书' : index === chain.subjects.length - 1 ? '根 / 顶层证书' : `中间 CA ${index}`}
                    </div>
                    <div className="subject mono">{subject}</div>
                    <div className="issuer mono">颁发者：{chain.issuers[index] ?? '—'}</div>
                  </div>
                ))}
                {chain.errors.length > 0 ? (
                  <div className="alert error" style={{ marginTop: 4, marginBottom: 0 }}>
                    {chain.errors.map((item) => (
                      <div key={item}>{item}</div>
                    ))}
                  </div>
                ) : null}
              </div>
            ) : (
              <div className="empty">
                <p>暂无证书链信息</p>
              </div>
            )}
          </div>
        </section>
      </div>
      )}

      {monitor.check_type !== 'manual' ? (
      <section className="panel">
        <div className="panel-head">
          <h2>采集历史</h2>
          <span className="sub">最近 {certificates.length} 次记录</span>
        </div>
        {certificates.length === 0 ? (
          <div className="empty">
            <p>暂无历史记录</p>
          </div>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>采集时间</th>
                  <th>指纹</th>
                  <th>颁发者</th>
                  <th>剩余</th>
                  <th>状态</th>
                </tr>
              </thead>
              <tbody>
                {certificates.map((cert) => (
                  <tr key={cert.id}>
                    <td className="muted">{formatDateTime(cert.fetched_at)}</td>
                    <td className="mono">{shortFingerprint(cert.fingerprint256)}</td>
                    <td className="muted truncate" style={{ maxWidth: 280 }}>
                      {cert.issuer ?? '—'}
                    </td>
                    <td className="num">
                      {cert.days_remaining === null ? '—' : `${cert.days_remaining} 天`}
                    </td>
                    <td>
                      <StatusBadge status={cert.status} />
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
      ) : null}

      <section className="panel">
        <div className="panel-head">
          <h2>相关事件</h2>
          <span className="sub">状态变更与预警记录</span>
        </div>
        <div className="panel-body">
          {events.loading ? (
            <div className="loading">加载中…</div>
          ) : (events.data?.items.length ?? 0) === 0 ? (
            <div className="empty">
              <p>暂无事件</p>
            </div>
          ) : (
            <div className="timeline">
              {events.data!.items.map((event) => (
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
                    <div className="timeline-time">{formatDateTime(event.created_at)}</div>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </section>
    </>
  );
}
