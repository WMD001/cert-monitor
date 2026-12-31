import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { api, type MonitorPayload } from '../api.js';
import { BulkImportModal } from '../components/BulkImportModal.js';
import { ConfirmDialog } from '../components/ConfirmDialog.js';
import { Icon } from '../components/Icon.js';
import { JsonExportDrawer } from '../components/JsonExportDrawer.js';
import { Modal } from '../components/Modal.js';
import { StatusBadge } from '../components/StatusBadge.js';
import { useToast } from '../components/Toast.js';
import { buildMonitorsExport, exportFileName, formatExport } from '../exporters.js';
import { useAsync, useCheckJob } from '../hooks.js';
import {
  STATUS_LABELS,
  type CheckJob,
  type CheckType,
  type Monitor,
  type MonitorStatus,
} from '../types.js';
import {
  describeCheckJob,
  formatDateTime,
  formatFrequency,
  relativeTime,
  summarizeCheckJob,
} from '../utils.js';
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

interface ConfirmRequest {
  title: string;
  message: string;
  confirmLabel?: string;
  onConfirm: () => Promise<void>;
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

function errorMessage(cause: unknown): string {
  return cause instanceof Error ? cause.message : String(cause);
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
  const toast = useToast();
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
  const [selectedIds, setSelectedIds] = useState<Set<number>>(new Set());
  const [bulkBusy, setBulkBusy] = useState(false);
  const [checkJobId, setCheckJobId] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<ConfirmRequest | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);
  const selectAllRef = useRef<HTMLInputElement>(null);

  const monitors = useMemo(() => data?.items ?? [], [data]);

  const handleCheckDone = useCallback(
    (job: CheckJob): void => {
      const summary = summarizeCheckJob(job);
      const message = `批量检测完成：${describeCheckJob(job)}`;
      if (summary.unhealthy > 0 || summary.failed > 0) {
        toast.warning(message, '批量检测');
      } else {
        toast.success(message, '批量检测');
      }
      setCheckJobId(null);
      reload();
    },
    [reload, toast],
  );

  const checkJob = useCheckJob(checkJobId, handleCheckDone);
  const checkRunning = checkJobId !== null;
  const checkSummary = checkJob ? summarizeCheckJob(checkJob) : null;

  // 数据刷新后剔除已不存在的选中项，避免对已删除的 ID 发起批量操作
  useEffect(() => {
    if (!data) return;
    const valid = new Set(data.items.map((item) => item.id));
    setSelectedIds((prev) => {
      const next = new Set([...prev].filter((id) => valid.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }, [data]);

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

  const allVisibleSelected = visible.length > 0 && visible.every((m) => selectedIds.has(m.id));
  const someVisibleSelected = !allVisibleSelected && visible.some((m) => selectedIds.has(m.id));

  useEffect(() => {
    if (selectAllRef.current) {
      selectAllRef.current.indeterminate = someVisibleSelected;
    }
  }, [someVisibleSelected]);

  const toggleSelectAll = (): void => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      for (const monitor of visible) {
        if (allVisibleSelected) next.delete(monitor.id);
        else next.add(monitor.id);
      }
      return next;
    });
  };

  const toggleSelect = (id: number): void => {
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const runConfirmed = async (): Promise<void> => {
    if (!confirm) return;
    const action = confirm.onConfirm;
    setConfirmBusy(true);
    try {
      await action();
    } finally {
      setConfirmBusy(false);
      setConfirm(null);
    }
  };

  const requestBulkDelete = (): void => {
    const ids = [...selectedIds];
    if (ids.length === 0 || bulkBusy || checkRunning) return;
    setConfirm({
      title: '删除选中的监控目标',
      message: `确认删除选中的 ${ids.length} 个监控目标？相关采集历史、事件与推送记录会一并移除，且无法恢复。`,
      confirmLabel: `删除 ${ids.length} 个目标`,
      onConfirm: async () => {
        setBulkBusy(true);
        try {
          const result = await api.bulkDeleteMonitors(ids);
          setSelectedIds(new Set());
          toast.success(`已删除 ${result.deleted} 个监控目标`, '批量删除');
          reload();
        } catch (cause) {
          toast.error(errorMessage(cause), '批量删除失败');
        } finally {
          setBulkBusy(false);
        }
      },
    });
  };

  const bulkSetEnabled = async (enabled: boolean): Promise<void> => {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    setBulkBusy(true);
    try {
      const result = await api.bulkSetMonitorsEnabled(ids, enabled);
      setSelectedIds(new Set());
      toast.success(
        `已${enabled ? '启用' : '暂停'} ${result.updated} 个监控目标`,
        enabled ? '批量启用' : '批量暂停',
      );
      reload();
    } catch (cause) {
      toast.error(errorMessage(cause), enabled ? '批量启用失败' : '批量暂停失败');
    } finally {
      setBulkBusy(false);
    }
  };

  const bulkCheck = async (): Promise<void> => {
    const ids = [...selectedIds];
    if (ids.length === 0 || bulkBusy || checkRunning) return;
    setBulkBusy(true);
    try {
      const result = await api.bulkCheckMonitors(ids);
      setCheckJobId(result.job.id);
      toast.info(`已开始检测 ${ids.length} 个监控目标，完成后会提示结果`, '批量检测');
    } catch (cause) {
      toast.error(errorMessage(cause), '批量检测失败');
    } finally {
      setBulkBusy(false);
    }
  };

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
        toast.success(`已保存「${payload.name}」`, '修改监控');
      } else {
        await api.createMonitor(payload);
        toast.success(`已添加「${payload.name}」`, '新建监控');
      }
      setModalOpen(false);
      reload();
    } catch (cause) {
      setFormError(errorMessage(cause));
    } finally {
      setSaving(false);
    }
  };

  const runCheck = async (monitor: Monitor): Promise<void> => {
    setCheckingId(monitor.id);
    try {
      await api.checkMonitor(monitor.id);
      toast.success(`「${monitor.name}」检测完成`, '立即检测');
      reload();
    } catch (cause) {
      toast.error(errorMessage(cause), '检测失败');
    } finally {
      setCheckingId(null);
    }
  };

  const requestRemove = (monitor: Monitor): void => {
    setConfirm({
      title: '删除监控目标',
      message: `确认删除监控目标「${monitor.name}」？相关采集历史、事件与推送记录会一并移除，且无法恢复。`,
      confirmLabel: '删除目标',
      onConfirm: async () => {
        try {
          await api.deleteMonitor(monitor.id);
          toast.success(`已删除「${monitor.name}」`, '删除监控');
          reload();
        } catch (cause) {
          toast.error(errorMessage(cause), '删除失败');
        }
      },
    });
  };

  const bulkLocked = bulkBusy || checkRunning;

  return (
    <>
      <div className="page-head">
        <div>
          <h1>监控目标</h1>
          <p>管理 HTTPS 证书探测与手动设置的到期提醒</p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn" onClick={reload}>
            <Icon name="refresh" size={15} />
            刷新
          </button>
          <button type="button" className="btn" onClick={openExport}>
            <Icon name="download" size={15} />
            导出
          </button>
          <button type="button" className="btn" onClick={() => setBulkOpen(true)}>
            <Icon name="upload" size={15} />
            批量导入
          </button>
          <button type="button" className="btn primary" onClick={openCreate}>
            <Icon name="plus" size={15} />
            添加监控
          </button>
        </div>
      </div>

      <div className="toolbar">
        <div className="search-box">
          <Icon name="search" size={15} />
          <input
            className="search"
            placeholder="搜索名称或域名…"
            value={keyword}
            onChange={(event) => setKeyword(event.target.value)}
          />
        </div>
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

      {selectedIds.size > 0 ? (
        <div className="bulk-bar">
          <span className="count">已选 {selectedIds.size} 项</span>
          <div className="actions">
            <button
              type="button"
              className="btn sm primary"
              disabled={bulkLocked}
              onClick={() => void bulkCheck()}
            >
              <Icon name={checkRunning ? 'loader' : 'zap'} size={14} className={checkRunning ? 'spin' : undefined} />
              {checkRunning ? '批量检测中…' : '批量检测'}
            </button>
            <button
              type="button"
              className="btn sm"
              disabled={bulkLocked}
              onClick={() => void bulkSetEnabled(true)}
            >
              <Icon name="check" size={14} />
              批量启用
            </button>
            <button
              type="button"
              className="btn sm"
              disabled={bulkLocked}
              onClick={() => void bulkSetEnabled(false)}
            >
              <Icon name="pause" size={14} />
              批量暂停
            </button>
            <button
              type="button"
              className="btn sm danger"
              disabled={bulkLocked}
              onClick={requestBulkDelete}
            >
              <Icon name="trash" size={14} />
              批量删除 ({selectedIds.size})
            </button>
            <button
              type="button"
              className="btn sm ghost"
              disabled={bulkBusy}
              onClick={() => setSelectedIds(new Set())}
            >
              <Icon name="x" size={14} />
              取消选择
            </button>
          </div>
        </div>
      ) : null}

      {checkJobId ? (
        <div className="check-banner">
          <span className="check-banner-icon">
            <Icon name="loader" size={18} className="spin" />
          </span>
          <div className="check-banner-body">
            <div className="check-banner-title">正在批量检测选中的监控目标…</div>
            <div className="progress">
              <span style={{ width: `${checkSummary?.percent ?? 0}%` }} />
            </div>
          </div>
          <span className="check-banner-count">
            {checkJob ? `${checkJob.done} / ${checkJob.total}` : '准备中'}
          </span>
        </div>
      ) : null}

      <section className="panel">
        {loading && !data ? (
          <div className="loading">加载中…</div>
        ) : error ? (
          <div className="alert error" style={{ margin: 16 }}>
            加载失败：{error}
          </div>
        ) : visible.length === 0 ? (
          <div className="empty">
            <div className="icon">
              <Icon name="shield" size={30} />
            </div>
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
                  <th className="select-col">
                    <input
                      ref={selectAllRef}
                      type="checkbox"
                      aria-label="全选当前筛选结果"
                      checked={allVisibleSelected}
                      onChange={toggleSelectAll}
                    />
                  </th>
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
                    <td className="select-col" onClick={(event) => event.stopPropagation()}>
                      <input
                        type="checkbox"
                        aria-label={`选择 ${monitor.name}`}
                        checked={selectedIds.has(monitor.id)}
                        onChange={() => toggleSelect(monitor.id)}
                      />
                    </td>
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
                          <Icon name={checkingId === monitor.id ? 'loader' : 'zap'} size={13} className={checkingId === monitor.id ? 'spin' : undefined} />
                          {checkingId === monitor.id ? '检测中…' : '立即检测'}
                        </button>
                        <button
                          type="button"
                          className="btn sm"
                          onClick={() => openEdit(monitor)}
                        >
                          <Icon name="edit" size={13} />
                          编辑
                        </button>
                        <button
                          type="button"
                          className="btn sm danger"
                          onClick={() => requestRemove(monitor)}
                        >
                          <Icon name="trash" size={13} />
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
        <BulkImportModal onClose={() => setBulkOpen(false)} onImported={reload} />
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

      {confirm ? (
        <ConfirmDialog
          title={confirm.title}
          message={confirm.message}
          confirmLabel={confirm.confirmLabel}
          danger
          busy={confirmBusy}
          onConfirm={() => void runConfirmed()}
          onCancel={() => setConfirm(null)}
        />
      ) : null}
    </>
  );
}
