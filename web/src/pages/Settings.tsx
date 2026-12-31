import { useEffect, useState } from 'react';
import { api } from '../api.js';
import { buildChannelConfig, emptyForm, formForType, type ChannelForm } from '../channelForm.js';
import { ChannelImportModal } from '../components/ChannelImportModal.js';
import { ConfirmDialog } from '../components/ConfirmDialog.js';
import { Icon } from '../components/Icon.js';
import { JsonExportDrawer } from '../components/JsonExportDrawer.js';
import { Modal } from '../components/Modal.js';
import { useToast } from '../components/Toast.js';
import { WECOM_DEFAULT_TEMPLATE, WECOM_PLACEHOLDERS } from '../constants.js';
import { exportFileName, formatExport } from '../exporters.js';
import { useAsync } from '../hooks.js';
import type { Severity } from '../types.js';
import { formatDateTime } from '../utils.js';

const CHANNEL_TYPE_LABELS: Record<ChannelForm['type'], string> = {
  email: '邮件',
  webhook: 'Webhook',
  wecom: '企业微信群机器人',
};

export default function Settings(): React.JSX.Element {
  const toast = useToast();
  const { data, loading, error, reload } = useAsync(() => api.listChannels(), []);
  const [modalOpen, setModalOpen] = useState(false);
  const [form, setForm] = useState<ChannelForm>(emptyForm);
  const [formError, setFormError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; message: string } | null>(null);
  const [busyId, setBusyId] = useState<number | null>(null);
  const [confirmTarget, setConfirmTarget] = useState<{ id: number; name: string } | null>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [exportOpen, setExportOpen] = useState(false);
  const [includeSecrets, setIncludeSecrets] = useState(false);
  const [exportJson, setExportJson] = useState<string | null>(null);
  const [exportError, setExportError] = useState<string | null>(null);
  const [exportLoading, setExportLoading] = useState(false);

  const channels = data?.items ?? [];

  // 表单一改动，上一次的测试结论就不再成立，避免看到过期的成功提示
  useEffect(() => {
    setTestResult(null);
  }, [form]);

  /**
   * 打开导出抽屉后按需拉取导出内容。
   *
   * 含密钥与不含密钥是两份不同的文件，所以切换开关要重新拉一次。
   * 这里刻意用 includeSecrets 单独控制：默认不吐密钥，
   * 免得随手点一下「导出」就把 SMTP 密码和机器人 key 落到磁盘上。
   */
  useEffect(() => {
    if (!exportOpen) return;
    let cancelled = false;
    setExportLoading(true);
    setExportError(null);
    api
      .exportChannels(includeSecrets)
      .then((payload) => {
        if (cancelled) return;
        setExportJson(formatExport(payload));
      })
      .catch((cause: unknown) => {
        if (cancelled) return;
        setExportJson(null);
        setExportError(cause instanceof Error ? cause.message : String(cause));
      })
      .finally(() => {
        if (!cancelled) setExportLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [exportOpen, includeSecrets]);

  /**
   * 按渠道类型整理出要提交的配置对象。
   * 校验不通过时写入表单错误并返回 null。
   * 保存与测试共用同一套规则，保证「测通了」和「保存的」是同一份配置。
   */
  const buildConfig = (): Record<string, unknown> | null => {
    const result = buildChannelConfig(form);
    if (!result.ok) {
      setFormError(result.error);
      return null;
    }
    return result.config;
  };

  const submit = async (): Promise<void> => {
    setFormError(null);
    if (!form.name.trim()) {
      setFormError('请填写渠道名称');
      return;
    }

    const config = buildConfig();
    if (!config) return;

    setSaving(true);
    try {
      await api.createChannel({
        name: form.name.trim(),
        type: form.type,
        config,
        enabled: form.enabled,
        min_severity: form.min_severity,
      });
      setModalOpen(false);
      setForm(emptyForm);
      setTestResult(null);
      reload();
    } catch (cause) {
      setFormError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setSaving(false);
    }
  };

  /** 用表单里当前填写的配置发一条测试通知，不保存、不落库 */
  const testConfig = async (): Promise<void> => {
    setFormError(null);
    setTestResult(null);

    const config = buildConfig();
    if (!config) return;

    setTesting(true);
    try {
      const result = await api.testChannelConfig({ type: form.type, config });
      setTestResult({ ok: true, message: result.message ?? '测试通知已发送' });
    } catch (cause) {
      setTestResult({
        ok: false,
        message: cause instanceof Error ? cause.message : String(cause),
      });
    } finally {
      setTesting(false);
    }
  };

  const test = async (id: number): Promise<void> => {
    setBusyId(id);
    try {
      const result = await api.testChannel(id);
      toast.success(result.message ?? '测试通知已发送', '发送测试');
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause), '发送测试失败');
    } finally {
      setBusyId(null);
    }
  };

  const confirmRemove = async (): Promise<void> => {
    if (!confirmTarget) return;
    const { id, name } = confirmTarget;
    setConfirmBusy(true);
    try {
      await api.deleteChannel(id);
      toast.success(`已删除通知渠道「${name}」`, '删除渠道');
      reload();
    } catch (cause) {
      toast.error(cause instanceof Error ? cause.message : String(cause), '删除失败');
    } finally {
      setConfirmBusy(false);
      setConfirmTarget(null);
    }
  };

  return (
    <>
      <div className="page-head">
        <div>
          <h1>通知设置</h1>
          <p>证书到期与状态异常时，通过邮件或 Webhook 推送提醒</p>
        </div>
        <div className="page-actions">
          <button type="button" className="btn" onClick={reload}>
            <Icon name="refresh" size={15} />
            刷新
          </button>
          <button type="button" className="btn" onClick={() => setImportOpen(true)}>
            <Icon name="upload" size={15} />
            导入
          </button>
          <button type="button" className="btn" onClick={() => setExportOpen(true)}>
            <Icon name="download" size={15} />
            导出
          </button>
          <button
            type="button"
            className="btn primary"
            onClick={() => {
              setForm(emptyForm);
              setFormError(null);
              setModalOpen(true);
            }}
          >
            <Icon name="plus" size={15} />
            添加渠道
          </button>
        </div>
      </div>

      {loading && !data ? (
        <div className="loading">加载中…</div>
      ) : error ? (
        <div className="alert error">加载失败：{error}</div>
      ) : channels.length === 0 ? (
        <section className="panel">
          <div className="empty">
            <div className="icon">
              <Icon name="mail" size={30} />
            </div>
            <p>还没有配置通知渠道</p>
            <div className="sub">没有渠道时事件仍会记录，但不会主动推送提醒</div>
          </div>
        </section>
      ) : (
        <div className="stat-grid">
          {channels.map((channel) => (
            <div className="stat-card" key={channel.id}>
              <div className="label">
                <span
                  className="dot"
                  style={{
                    background: channel.enabled === 1 ? 'var(--success)' : 'var(--muted-2)',
                  }}
                />
                {CHANNEL_TYPE_LABELS[channel.type] ?? channel.type}
              </div>
              <div className="value" style={{ fontSize: 17, marginTop: 8 }}>
                {channel.name}
              </div>
              <div className="hint">
                最低级别 {channel.min_severity} · {formatDateTime(channel.created_at)}
              </div>
              <div style={{ display: 'flex', gap: 6, marginTop: 12 }}>
                <button
                  type="button"
                  className="btn sm"
                  disabled={busyId === channel.id}
                  onClick={() => void test(channel.id)}
                >
                  <Icon
                    name={busyId === channel.id ? 'loader' : 'send'}
                    size={13}
                    className={busyId === channel.id ? 'spin' : undefined}
                  />
                  {busyId === channel.id ? '发送中…' : '发送测试'}
                </button>
                <button
                  type="button"
                  className="btn sm danger"
                  onClick={() => setConfirmTarget({ id: channel.id, name: channel.name })}
                >
                  <Icon name="trash" size={13} />
                  删除
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {modalOpen ? (
        <Modal
          title="添加通知渠道"
          onClose={() => setModalOpen(false)}
          wide
          footer={
            <>
              <button
                type="button"
                className="btn"
                onClick={() => void testConfig()}
                disabled={saving || testing}
                title="用当前填写的配置发送一条测试通知，不会保存"
              >
                {testing ? '测试中…' : '测试'}
              </button>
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
          {testResult ? (
            <div className={testResult.ok ? 'alert success' : 'alert error'}>
              {testResult.message}
            </div>
          ) : null}

          <div className="hint" style={{ marginBottom: 14 }}>
            填写完配置后，可以先点下方的「测试」按钮发一条测试通知，
            确认能收到再保存。测试不会写入渠道记录。
          </div>

          <div className="field">
            <label htmlFor="c-name">渠道名称</label>
            <input
              id="c-name"
              value={form.name}
              placeholder="例如：运维邮箱"
              onChange={(event) => setForm({ ...form, name: event.target.value })}
            />
          </div>

          <div className="field-row">
            <div className="field">
              <label htmlFor="c-type">渠道类型</label>
              <select
                id="c-type"
                value={form.type}
                onChange={(event) => {
                  const type = event.target.value as 'email' | 'webhook' | 'wecom';
                  // 切换类型必须清空上一类型的专属字段，
                  // 否则残留的地址/密钥会被当成当前类型的配置提交出去
                  setForm(formForType(type, form));
                }}
              >
                <option value="email">邮件（SMTP）</option>
                <option value="wecom">企业微信群机器人</option>
                <option value="webhook">Webhook</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor="c-severity">最低推送级别</label>
              <select
                id="c-severity"
                value={form.min_severity}
                onChange={(event) =>
                  setForm({ ...form, min_severity: event.target.value as Severity })
                }
              >
                <option value="info">提示（全部事件）</option>
                <option value="warning">警告</option>
                <option value="critical">严重（仅过期/不匹配/不可达）</option>
              </select>
            </div>
          </div>

          {form.type === 'email' ? (
            <>
              <div className="field-row">
                <div className="field">
                  <label htmlFor="c-host">SMTP 主机</label>
                  <input
                    id="c-host"
                    value={form.host}
                    placeholder="smtp.example.com"
                    onChange={(event) => setForm({ ...form, host: event.target.value })}
                  />
                </div>
                <div className="field">
                  <label htmlFor="c-port">端口</label>
                  <input
                    id="c-port"
                    type="number"
                    value={form.port}
                    onChange={(event) => setForm({ ...form, port: event.target.value })}
                  />
                </div>
              </div>

              <div className="field-row">
                <div className="field">
                  <label htmlFor="c-user">用户名</label>
                  <input
                    id="c-user"
                    value={form.user}
                    placeholder="可留空"
                    onChange={(event) => setForm({ ...form, user: event.target.value })}
                  />
                </div>
                <div className="field">
                  <label htmlFor="c-pass">密码 / 授权码</label>
                  <input
                    id="c-pass"
                    type="password"
                    value={form.pass}
                    placeholder="可留空"
                    onChange={(event) => setForm({ ...form, pass: event.target.value })}
                  />
                </div>
              </div>

              <div className="field-row">
                <div className="field">
                  <label htmlFor="c-from">发件人</label>
                  <input
                    id="c-from"
                    value={form.from}
                    placeholder="cert@example.com"
                    onChange={(event) => setForm({ ...form, from: event.target.value })}
                  />
                </div>
                <div className="field">
                  <label htmlFor="c-to">收件人</label>
                  <input
                    id="c-to"
                    value={form.to}
                    placeholder="多个用逗号分隔"
                    onChange={(event) => setForm({ ...form, to: event.target.value })}
                  />
                </div>
              </div>

              <div className="checkbox-row">
                <input
                  id="c-secure"
                  type="checkbox"
                  checked={form.secure}
                  onChange={(event) => setForm({ ...form, secure: event.target.checked })}
                />
                <label htmlFor="c-secure">使用 SSL/TLS 直连（465 端口通常勾选）</label>
              </div>
            </>
          ) : form.type === 'wecom' ? (
            <>
              <div className="field">
                <label htmlFor="c-key">机器人 Webhook 地址</label>
                <input
                  id="c-key"
                  type="text"
                  spellCheck={false}
                  autoComplete="off"
                  value={form.key}
                  placeholder="https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=xxxxxxxx"
                  onChange={(event) => setForm({ ...form, key: event.target.value })}
                />
                <div className="hint">
                  直接粘贴群机器人生成的完整 webhook 地址即可，系统会自动取出
                  <code>key</code> 参数；只填 key 也能用。
                </div>
              </div>

              <div className="field-row">
                <div className="field">
                  <label htmlFor="c-msgtype">消息类型</label>
                  <select
                    id="c-msgtype"
                    value={form.msgtype}
                    onChange={(event) => {
                      const msgtype = event.target.value as 'markdown' | 'text';
                      setForm({
                        ...form,
                        msgtype,
                        // 切到 Markdown 时给一份默认模板，省得手写
                        template:
                          msgtype === 'markdown' && !form.template.trim()
                            ? WECOM_DEFAULT_TEMPLATE
                            : form.template,
                      });
                    }}
                  >
                    <option value="markdown">Markdown（推荐，带排版与颜色）</option>
                    <option value="text">纯文本</option>
                  </select>
                </div>
                <div className="field">
                  <label htmlFor="c-wecom-url">自定义回调地址（可选）</label>
                  <input
                    id="c-wecom-url"
                    value={form.url}
                    placeholder="留空则用粘贴地址里的地址"
                    onChange={(event) => setForm({ ...form, url: event.target.value })}
                  />
                  <div className="hint">走企业内部代理时填写完整地址</div>
                </div>
              </div>

              {form.msgtype === 'markdown' ? (
                <div className="field">
                  <label htmlFor="c-template">消息模板（可选）</label>
                  <textarea
                    id="c-template"
                    className="bulk-textarea template-textarea"
                    value={form.template}
                    spellCheck={false}
                    onChange={(event) =>
                      setForm({ ...form, template: event.target.value })
                    }
                  />
                  <div className="hint">
                    用 <code>{'{{占位符}}'}</code> 引用字段，
                    字段为空时该行整体不显示；留空则使用默认模板。
                  </div>
                  <div className="placeholder-list">
                    {WECOM_PLACEHOLDERS.map((item) => (
                      <button
                        key={item.name}
                        type="button"
                        className="placeholder-chip"
                        title={item.desc}
                        onClick={() =>
                          setForm({
                            ...form,
                            template: `${form.template}{{${item.name}}}`,
                          })
                        }
                      >
                        {`{{${item.name}}}`}
                      </button>
                    ))}
                  </div>
                  <div style={{ marginTop: 10 }}>
                    <button
                      type="button"
                      className="btn sm"
                      onClick={() =>
                        setForm({ ...form, template: WECOM_DEFAULT_TEMPLATE })
                      }
                    >
                      恢复默认模板
                    </button>
                  </div>
                </div>
              ) : null}
            </>
          ) : (
            <>
              <div className="field">
                <label htmlFor="c-url">Webhook 地址</label>
                <input
                  id="c-url"
                  value={form.url}
                  placeholder="https://example.com/hooks/cert-monitor"
                  onChange={(event) => setForm({ ...form, url: event.target.value })}
                />
                <div className="hint">将以 JSON POST 推送事件详情</div>
              </div>

              <div className="field-row">
                <div className="field">
                  <label htmlFor="c-method">请求方法</label>
                  <select
                    id="c-method"
                    value={form.method}
                    onChange={(event) =>
                      setForm({ ...form, method: event.target.value as 'POST' | 'PUT' })
                    }
                  >
                    <option value="POST">POST</option>
                    <option value="PUT">PUT</option>
                  </select>
                </div>
                <div className="field">
                  <label htmlFor="c-secret">签名密钥（可选）</label>
                  <input
                    id="c-secret"
                    type="password"
                    value={form.secret}
                    placeholder="填写后附带 HMAC-SHA256 签名"
                    onChange={(event) => setForm({ ...form, secret: event.target.value })}
                  />
                </div>
              </div>
            </>
          )}

          <div className="checkbox-row">
            <input
              id="c-enabled"
              type="checkbox"
              checked={form.enabled}
              onChange={(event) => setForm({ ...form, enabled: event.target.checked })}
            />
            <label htmlFor="c-enabled">启用该渠道</label>
          </div>
        </Modal>
      ) : null}

      {importOpen ? (
        <ChannelImportModal
          onClose={() => setImportOpen(false)}
          onImported={(message) => {
            toast.success(message, '导入通知渠道');
            reload();
          }}
        />
      ) : null}

      {exportOpen ? (
        <JsonExportDrawer
          title="导出通知渠道"
          subtitle={`共 ${channels.length} 个渠道`}
          json={exportJson}
          fileName={exportFileName('channels')}
          loading={exportLoading}
          error={exportError}
          extra={
            <>
              <div className="checkbox-row">
                <input
                  id="c-export-secrets"
                  type="checkbox"
                  checked={includeSecrets}
                  onChange={(event) => setIncludeSecrets(event.target.checked)}
                />
                <label htmlFor="c-export-secrets">
                  包含敏感字段（SMTP 密码 / 签名密钥 / 机器人 key）
                </label>
              </div>
              {includeSecrets ? (
                <div className="alert warning" style={{ marginBottom: 0 }}>
                  导出文件里含真实密钥，别随手发到群里或提交进代码仓库。
                </div>
              ) : (
                <div className="alert info" style={{ marginBottom: 0 }}>
                  脱敏版不含密码与密钥，导回去后这些字段会是空的。换机迁移请勾选上面的开关。
                </div>
              )}
            </>
          }
          onClose={() => setExportOpen(false)}
        />
      ) : null}

      {confirmTarget ? (
        <ConfirmDialog
          title="删除通知渠道"
          message={`确认删除通知渠道「${confirmTarget.name}」？删除后该渠道将不再接收告警推送。`}
          confirmLabel="删除渠道"
          danger
          busy={confirmBusy}
          onConfirm={() => void confirmRemove()}
          onCancel={() => setConfirmTarget(null)}
        />
      ) : null}
    </>
  );
}
