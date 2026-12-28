import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { api, type MonitorPayload } from '../api.js';
import { BulkImportModal } from '../components/BulkImportModal.js';
import { JsonExportDrawer } from '../components/JsonExportDrawer.js';
import { Modal } from '../components/Modal.js';
import { StatusBadge } from '../components/StatusBadge.js';
import { buildMonitorsExport, exportFileName, formatExport } from '../exporters.js';
import { useAsync } from '../hooks.js';
import { STATUS_LABELS, type CheckType, type Monitor, type MonitorStatus } from '../types.js';
import { formatDateTime, formatFrequency, relativeTime } from '../utils.js';
import { parseNumberField, parseOptionalNumberField, RANGES } from '../validation.js';

interface FormState {
  name: string;
  host: string;
  /** 端口用字符串存，输入框才清得空 */
  port: string;
  sni: string;
  resolve_ip: string;
  check_type: CheckType;
  /** 手动到期时间，YYYY-MM-DD */
  manual_expires_at: string;
  /** 检查周期（分钟），字符串存储 */
  frequency_minutes: string;
  threshold_days: string;
  enabled: boolean;
}

const emptyForm: FormState = {
  name: '',
  host: '',
  port: '443',
  sni: '',
  resolve_ip: '',
  check_type: 'tls',
  manual_expires_at: '',
  frequency_minutes: '1440',
  threshold_days: '',
  enabled: true,
};

/** 校验 YYYY-MM-DD 是不是真实存在的日期 */
function isValidDate(text: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(text)) return false;
  const parsed = new Date(`${text}T00:00:00.000Z`);
  return !Number.isNaN(parsed.getTime()) && parsed.toISOString().slice(0, 10) === text;
}

const FILTERS: Array<{ key: 'all' | MonitorStatus; label: string }> = [
  { key: 'all', label: '全部' },
  { key: 'healthy', label: STATUS_LABELS.healthy },
  { key: 'expiring_soon', label: STATUS_LABELS.expiring_soon },
  { key: 'expired', label: STATUS_LABELS.expired },
  { key: 'untrusted_chain', label: STATUS_LABELS.untrusted_chain },
  { key: 'hostname_mismatch', label: STATUS_LABELS.hostname_mismatch },
  { key: 'unreachable', label: STATUS_LABELS.unreachable },
];

export default function Monitors(): React.JSX.Element {
  const navigate = useNavigate();
  const { data, loading, error, reload } = useAsync(() => api.listMonitors(), []);

  const [keyword, setKeyword] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | MonitorStatus>('all');
  const [modalOpen, setModalOpen] = useState(false);
  const [bulkOpen, setBulkOpen] = useState(false);
  const [exportOpen, setExportOpen] = useState(false);
  const [exportJson, setExportJson] = useState<string | null>(null);
  const [editing, setEditing] = useState<Monitor | null>(null);
  const [form, setForm] = useState<FormState>(emptyForm);
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [checkingId, setCheckingId] = useState<number | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const monitors = useMemo(() => data?.items ?? [], [data]);

  const visible = useMemo(() => {
    const term = keyword.trim().toLowerCase();
    return monitors.filter((monitor) => {
      if (statusFilter !== 'all' && monitor.current_status !== statusFilter) return false;
      if (!term) return true;
      return (
        monitor.name.toLowerCase().includes(term) ||
        monitor.host.toLowerCase().includes(term)
      );
    });
  }, [monitors, keyword, statusFilter]);

  const openCreate = (): void => {
    setEditing(null);
    setForm(emptyForm);
    setFormError(null);
    setModalOpen(true);
  };

  const openEdit = (monitor: Monitor): void => {
    setEditing(monitor);
    setForm({
      name: monitor.name,
      host: monitor.host,
      port: String(monitor.port),
      sni: monitor.sni ?? '',
      resolve_ip: monitor.resolve_ip ?? '',
      check_type: monitor.check_type,
      manual_expires_at: monitor.manual_expires_at
        ? monitor.manual_expires_at.slice(0, 10)
        : '',
      frequency_minutes: String(monitor.frequency_minutes),
      threshold_days: monitor.threshold_days === null ? '' : String(monitor.threshold_days),
      enabled: monitor.enabled === 1,
    });
    setFormError(null);
    setModalOpen(true);
  };

  /**
   * 打开导出抽屉。
   *
   * 导出内容在打开的瞬间生成，这样信封里的 exportedAt 就是这次导出的时间，
   * 而不是最后一次数据变更的时间。
   */
  const openExport = (): void => {
    setExportJson(formatExport(buildMonitorsExport(monitors)));
    setExportOpen(true);
  };

  const submit = async (): Promise<void> => {
    setFormError(null);
    if (!form.name.trim()) {
      setFormError('请填写监控名称');
      return;
    }
    if (!form.host.trim()) {
      setFormError(form.check_type === 'manual' ? '请填写资产标识' : '请填写域名或 IP');
      return;
    }
    const isManual = form.check_type === 'manual';
    if (isManual && !isValidDate(form.manual_expires_at.trim())) {
      setFormError('请选择有效的到期日期');
      return;
    }

    // 数值字段先做范围校验，避免把后端的英文报错直接抛到界面上
    const port = parseNumberField(form.port, RANGES.port);
    if (!port.ok) {
      setFormError(port.error);
      return;
    }
    const frequency = parseNumberField(form.frequency_minutes, RANGES.frequencyMinutes);
    if (!frequency.ok) {
      setFormError(frequency.error);
      return;
    }
    const threshold = parseOptionalNumberField(form.threshold_days, RANGES.thresholdDays);
    if (!threshold.ok) {
      setFormError(threshold.error);
      return;
    }

    const payload: MonitorPayload = {
      name: form.name.trim(),
      host: form.host.trim(),
      port: port.value,
      sni: isManual ? null : form.sni.trim() || null,
      resolve_ip: isManual ? null : form.resolve_ip.trim() || null,
      check_type: form.check_type,
      manual_expires_at: isManual ? form.manual_expires_at.trim() : null,
      frequency_minutes: frequency.value,
      threshold_days: threshold.value,
      enabled: form.enabled,
    };

    setSaving(true);
    try {
      if (editing) {
        await api.updateMonitor(editing.id, payload);
      } else {
        await api.createMonitor(payload);
      }
      setModalOpen(false);
      reload();
    } catch (cause) {
      setFormError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setSaving(false);
    }
  };

  const runCheck = async (monitor: Monitor): Promise<void> => {
    setCheckingId(monitor.id);
    setActionError(null);
    try {
      await api.checkMonitor(monitor.id);
      reload();
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setCheckingId(null);
    }
  };

  const remove = async (monitor: Monitor): Promise<void> => {
    if (!window.confirm(`确认删除监控目标「${monitor.name}」？相关历史与事件会一并移除。`)) {
      return;
    }
    setActionError(null);
    try {
      await api.deleteMonitor(monitor.id);
      reload();
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause));
    }
  };

  return (
    <>
      <div className="page-head">
        <div>
          <h1>监控目标</h1>
          <p>管理 HTTPS 证书探测与手动设置的到期提醒</p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn" onClick={reload}>
            刷新
          </button>
          <button type="button" className="btn" onClick={openExport}>
            导出
          </button>
          <button type="button" className="btn" onClick={() => setBulkOpen(true)}>
            批量导入
          </button>
          <button type="button" className="btn primary" onClick={openCreate}>
            + 添加监控
          </button>
        </div>
      </div>

      {actionError ? <div className="alert error">{actionError}</div> : null}

      <div className="toolbar">
        <input
          className="search"
          placeholder="搜索名称或域名…"
          value={keyword}
          onChange={(event) => setKeyword(event.target.value)}
        />
        <div className="segmented">
          {FILTERS.map((filter) => (
            <button
              key={filter.key}
              type="button"
              className={statusFilter === filter.key ? 'active' : ''}
              onClick={() => setStatusFilter(filter.key)}
            >
              {filter.label}
            </button>
          ))}
        </div>
      </div>

      <section className="panel">
        {loading && !data ? (
          <div className="loading">加载中…</div>
        ) : error ? (
          <div className="alert error" style={{ margin: 16 }}>
            加载失败：{error}
          </div>
        ) : visible.length === 0 ? (
          <div className="empty">
            <div className="icon">◎</div>
            <p>{monitors.length === 0 ? '还没有监控目标' : '没有符合条件的目标'}</p>
            <div className="sub">
              {monitors.length === 0
                ? '点击右上角「添加监控」录入第一个站点'
                : '试试切换筛选条件或清空搜索关键词'}
            </div>
          </div>
        ) : (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>名称 / 地址</th>
                  <th>状态</th>
                  <th>剩余</th>
                  <th>到期时间</th>
                  <th>检查周期</th>
                  <th>最后检测</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {visible.map((monitor) => (
                  <tr
                    key={monitor.id}
                    className="clickable"
                    onClick={() => navigate(`/monitors/${monitor.id}`)}
                  >
                    <td>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                        <span>{monitor.name}</span>
                        {monitor.check_type === 'manual' ? (
                          <span className="badge neutral">手动到期</span>
                        ) : null}
                        {monitor.enabled === 0 ? (
                          <span className="badge neutral">已暂停</span>
                        ) : null}
                      </div>
                      <div className="muted-2 mono">
                        {monitor.check_type === 'manual'
                          ? monitor.host
                          : `${monitor.host}:${monitor.port}${monitor.sni ? ` · SNI ${monitor.sni}` : ''}`}
                      </div>
                    </td>
                    <td>
                      <StatusBadge status={monitor.current_status} />
                    </td>
                    <td className="num">
                      {monitor.days_remaining === null ? (
                        '—'
                      ) : (
                        <span
                          style={{
                            color:
                              monitor.days_remaining < 0
                                ? 'var(--danger)'
                                : monitor.days_remaining <= 30
                                  ? 'var(--warning)'
                                  : undefined,
                          }}
                        >
                          {monitor.days_remaining} 天
                        </span>
                      )}
                    </td>
                    <td className="muted">
                      {monitor.current_expires_at
                        ? formatDateTime(monitor.current_expires_at)
                        : '—'}
                    </td>
                    <td className="muted">{formatFrequency(monitor.frequency_minutes)}</td>
                    <td className="muted">{relativeTime(monitor.last_checked_at)}</td>
                    <td onClick={(event) => event.stopPropagation()}>
                      <div style={{ display: 'flex', gap: 6 }}>
                        <button
                          type="button"
                          className="btn sm"
                          disabled={checkingId === monitor.id}
                          onClick={() => void runCheck(monitor)}
                        >
                          {checkingId === monitor.id ? '检测中…' : '立即检测'}
                        </button>
                        <button
                          type="button"
                          className="btn sm"
                          onClick={() => openEdit(monitor)}
                        >
                          编辑
                        </button>
                        <button
                          type="button"
                          className="btn sm danger"
                          onClick={() => void remove(monitor)}
                        >
                          删除
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      {modalOpen ? (
        <Modal
          title={editing ? `编辑监控：${editing.name}` : '添加监控目标'}
          onClose={() => setModalOpen(false)}
          footer={
            <>
              <button
                type="button"
                className="btn"
                onClick={() => setModalOpen(false)}
                disabled={saving}
              >
                取消
              </button>
              <button
                type="button"
                className="btn primary"
                onClick={() => void submit()}
                disabled={saving}
              >
                {saving ? '保存中…' : '保存'}
              </button>
            </>
          }
        >
          {formError ? <div className="alert error">{formError}</div> : null}

          <div className="field">
            <label htmlFor="f-check-type">监控类型</label>
            <select
              id="f-check-type"
              value={form.check_type}
              onChange={(event) =>
                setForm({ ...form, check_type: event.target.value as CheckType })
              }
            >
              <option value="tls">TLS 证书探测</option>
              <option value="manual">手动设置到期时间</option>
            </select>
            <div className="hint">手动类型适用于服务器、域名、云资源等证书以外的到期提醒</div>
          </div>

          <div className="field">
            <label htmlFor="f-name">名称</label>
            <input
              id="f-name"
              value={form.name}
              placeholder="例如：官网主站 / 生产数据库服务器"
              onChange={(event) => setForm({ ...form, name: event.target.value })}
            />
          </div>

          <div className="field-row">
            <div className="field">
              <label htmlFor="f-host">
                {form.check_type === 'manual' ? '资产标识' : '域名 / IP'}
              </label>
              <input
                id="f-host"
                value={form.host}
                placeholder={form.check_type === 'manual' ? '例如：prod-sh-01' : 'example.com'}
                onChange={(event) => setForm({ ...form, host: event.target.value })}
              />
            </div>
            {form.check_type === 'manual' ? (
              <div className="field">
                <label htmlFor="f-manual-expiry">到期日期</label>
                <input
                  id="f-manual-expiry"
                  type="date"
                  value={form.manual_expires_at}
                  onChange={(event) =>
                    setForm({ ...form, manual_expires_at: event.target.value })
                  }
                />
                <div className="hint">按到期日计算剩余天数，沿用 30/15/7/3 天预警</div>
              </div>
            ) : (
              <div className="field">
                <label htmlFor="f-port">端口</label>
                <input
                  id="f-port"
                  type="number"
                  value={form.port}
                  onChange={(event) => setForm({ ...form, port: event.target.value })}
                />
              </div>
            )}
          </div>

          {form.check_type === 'tls' ? (
            <div className="field-row">
              <div className="field">
                <label htmlFor="f-sni">SNI（可选）</label>
                <input
                  id="f-sni"
                  value={form.sni}
                  placeholder="留空则使用域名"
                  onChange={(event) => setForm({ ...form, sni: event.target.value })}
                />
              </div>
              <div className="field">
                <label htmlFor="f-ip">指定解析 IP（可选）</label>
                <input
                  id="f-ip"
                  value={form.resolve_ip}
                  placeholder="留空则走正常 DNS"
                  onChange={(event) => setForm({ ...form, resolve_ip: event.target.value })}
                />
                <div className="hint">用于内网证书或同一 IP 多站点的场景</div>
              </div>
            </div>
          ) : null}

          <div className="field-row">
            <div className="field">
              <label htmlFor="f-freq">检查周期（分钟）</label>
              <input
                id="f-freq"
                type="number"
                value={form.frequency_minutes}
                onChange={(event) =>
                  setForm({ ...form, frequency_minutes: event.target.value })
                }
              />
              <div className="hint">1440 = 每天一次；越接近过期系统会自动加密检测</div>
            </div>
            <div className="field">
              <label htmlFor="f-threshold">到期预警提前天数（可选）</label>
              <input
                id="f-threshold"
                type="number"
                value={form.threshold_days}
                placeholder="默认 30"
                onChange={(event) => setForm({ ...form, threshold_days: event.target.value })}
              />
              <div className="hint">留空使用默认 30/15/7/3 多级预警</div>
            </div>
          </div>

          <div className="checkbox-row">
            <input
              id="f-enabled"
              type="checkbox"
              checked={form.enabled}
              onChange={(event) => setForm({ ...form, enabled: event.target.checked })}
            />
            <label htmlFor="f-enabled">启用该监控（取消勾选后调度器会跳过）</label>
          </div>
        </Modal>
      ) : null}

      {bulkOpen ? (
        <BulkImportModal
          onClose={() => setBulkOpen(false)}
          onImported={reload}
        />
      ) : null}

      {exportOpen ? (
        <JsonExportDrawer
          title="导出监控目标"
          subtitle={`共 ${monitors.length} 个目标，只包含配置项，不含检测结果`}
          json={exportJson}
          fileName={exportFileName('monitors')}
          onClose={() => setExportOpen(false)}
        />
      ) : null}
    </>
  );
}
