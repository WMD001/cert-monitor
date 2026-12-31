import { useEffect, useState } from 'react';
import { api, type BulkCreateResult, type BulkParseResult } from '../api.js';
import { useCheckJob } from '../hooks.js';
import { STATUS_LABELS } from '../types.js';
import { describeCheckJob, summarizeCheckJob } from '../utils.js';
import { parseNumberField, parseOptionalNumberField, RANGES } from '../validation.js';
import { Icon } from './Icon.js';
import { Modal } from './Modal.js';

interface BulkImportModalProps {
  onClose: () => void;
  onImported: () => void;
}

interface BulkOptions {
  /** 数值项用字符串存，输入框才清得空 */
  port: string;
  frequency_minutes: string;
  threshold_days: string;
  enabled: boolean;
  skip_existing: boolean;
}

const PLACEHOLDER = `example.com
example.org:8443
https://api.example.net/
官网=www.example.cn
# 以井号开头的行会被忽略`;

export function BulkImportModal({ onClose, onImported }: BulkImportModalProps): React.JSX.Element {
  const [text, setText] = useState('');
  const [options, setOptions] = useState<BulkOptions>({
    port: '443',
    frequency_minutes: '1440',
    threshold_days: '',
    enabled: true,
    skip_existing: true,
  });
  const [preview, setPreview] = useState<BulkParseResult | null>(null);
  const [previewing, setPreviewing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [importing, setImporting] = useState(false);
  const [result, setResult] = useState<BulkCreateResult | null>(null);

  // 导入成功后后端会自动发起一次检测，这里轮询任务进度并展示结论
  const checkJob = useCheckJob(result?.checkJobId ?? null, () => onImported());
  const checkSummary = checkJob ? summarizeCheckJob(checkJob) : null;
  const checkFinished = Boolean(checkJob && !checkJob.running);
  const checkHasIssues = Boolean(checkSummary && (checkSummary.unhealthy > 0 || checkSummary.failed > 0));

  // 解析预览由后端执行，前后端共用同一套规则，避免两边解析结果不一致
  useEffect(() => {
    if (!text.trim()) {
      setPreview(null);
      setPreviewing(false);
      return;
    }

    // 端口填错时不做预览，直接提示，避免把 0 之类的非法端口发给后端
    const port = parseNumberField(options.port, RANGES.port);
    if (!port.ok) {
      setPreview(null);
      setPreviewing(false);
      setError(port.error);
      return;
    }

    let cancelled = false;
    setPreviewing(true);
    const timer = setTimeout(() => {
      api
        .bulkPreview(text, port.value)
        .then((data) => {
          if (cancelled) return;
          setPreview(data);
          setError(null);
        })
        .catch((cause: unknown) => {
          if (cancelled) return;
          setError(cause instanceof Error ? cause.message : String(cause));
        })
        .finally(() => {
          if (!cancelled) setPreviewing(false);
        });
    }, 300);

    return () => {
      cancelled = true;
      clearTimeout(timer);
    };
  }, [text, options.port]);

  const submit = async (): Promise<void> => {
    setImporting(true);
    setError(null);

    // 提交前把数值项校验一遍，错误提示用中文
    const port = parseNumberField(options.port, RANGES.port);
    if (!port.ok) {
      setError(port.error);
      setImporting(false);
      return;
    }
    const frequency = parseNumberField(options.frequency_minutes, RANGES.frequencyMinutes);
    if (!frequency.ok) {
      setError(frequency.error);
      setImporting(false);
      return;
    }
    const threshold = parseOptionalNumberField(options.threshold_days, RANGES.thresholdDays);
    if (!threshold.ok) {
      setError(threshold.error);
      setImporting(false);
      return;
    }

    try {
      const data = await api.bulkCreate({
        text,
        port: port.value,
        frequency_minutes: frequency.value,
        threshold_days: threshold.value,
        enabled: options.enabled,
        skip_existing: options.skip_existing,
      });
      setResult(data);
      onImported();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setImporting(false);
    }
  };

  const importable = preview?.targets.length ?? 0;

  return (
    <Modal
      title="批量导入监控目标"
      onClose={onClose}
      wide
      footer={
        result ? (
          <button type="button" className="btn primary" onClick={onClose}>
            完成
          </button>
        ) : (
          <>
            <button type="button" className="btn" onClick={onClose} disabled={importing}>
              取消
            </button>
            <button
              type="button"
              className="btn primary"
              onClick={() => void submit()}
              disabled={importing || previewing || importable === 0}
            >
              {importing ? '导入中…' : `导入 ${importable} 个`}
            </button>
          </>
        )
      }
    >
      {error ? <div className="alert error">{error}</div> : null}

      {result ? (
        <>
          <div className="alert success">
            导入完成：新增 {result.created.length} 个
            {result.skipped.length > 0 ? `，跳过已存在 ${result.skipped.length} 个` : ''}
            {result.invalid.length > 0 ? `，无效 ${result.invalid.length} 个` : ''}
          </div>
          {result.checkJobId ? (
            <div className={`check-result${checkFinished ? (checkHasIssues ? ' warning' : ' ok') : ''}`}>
              <div className="check-result-head">
                {checkFinished ? (
                  <Icon name={checkHasIssues ? 'alertTriangle' : 'checkCircle'} size={17} />
                ) : (
                  <Icon name="loader" size={17} className="spin" />
                )}
                <span>
                  {checkFinished && checkJob
                    ? `检测完成：${describeCheckJob(checkJob)}`
                    : '正在后台检测新导入的目标…'}
                </span>
              </div>
              <div className="progress">
                <span style={{ width: `${checkSummary?.percent ?? 0}%` }} />
              </div>
              <div className="check-result-meta">
                <span>
                  进度 {checkJob ? `${checkJob.done} / ${checkJob.total}` : `0 / ${result.created.length}`}
                </span>
                {checkSummary && checkFinished ? (
                  <>
                    <span className="ok">正常 {checkSummary.healthy}</span>
                    <span className={checkSummary.unhealthy > 0 ? 'bad' : ''}>
                      需关注 {checkSummary.unhealthy}
                    </span>
                    {checkSummary.failed > 0 ? <span className="bad">失败 {checkSummary.failed}</span> : null}
                  </>
                ) : null}
              </div>
              {checkFinished && checkJob && checkHasIssues ? (
                <ul className="parse-list">
                  {checkJob.items
                    .filter((item) => item.error || (item.status && item.status !== 'healthy'))
                    .slice(0, 8)
                    .map((item) => (
                      <li key={item.monitorId}>
                        <code>{item.name}</code> —{' '}
                        {item.error ?? (item.status ? STATUS_LABELS[item.status] : '未知状态')}
                      </li>
                    ))}
                </ul>
              ) : null}
            </div>
          ) : null}
          {result.created.length > 0 ? (
            <div className="parse-panel">
              <div className="parse-stats">
                <span>新增目标</span>
              </div>
              <ul className="parse-list ok-list">
                {result.created.map((item) => (
                  <li key={item.id}>
                    <code>{item.name}</code> · {item.host}:{item.port}
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
          {result.skipped.length > 0 ? (
            <div className="parse-panel" style={{ marginTop: 10 }}>
              <div className="parse-stats">
                <span>已存在而跳过</span>
              </div>
              <ul className="parse-list">
                {result.skipped.map((item) => (
                  <li key={`${item.host}:${item.port}`}>
                    <code className="muted-code">{item.host}:{item.port}</code>
                  </li>
                ))}
              </ul>
            </div>
          ) : null}
        </>
      ) : (
        <>
          <div className="field">
            <label htmlFor="bulk-text">域名 / 网址列表</label>
            <textarea
              id="bulk-text"
              className="bulk-textarea"
              value={text}
              spellCheck={false}
              placeholder={PLACEHOLDER}
              onChange={(event) => setText(event.target.value)}
            />
            <div className="hint">
              每行一个域名或网址，也可用逗号、中文逗号、空格或分号分隔；支持
              <code>域名:端口</code> 与 <code>名称=域名</code>；以 <code>#</code> 或 <code>//</code>{' '}
              开头的行会被忽略。
            </div>
            <div className="hint" style={{ marginTop: 4 }}>
              可直接粘贴 <code>https://example.com/</code> 这样的完整网址：协议、路径与结尾斜杠会被忽略，
              端口以「默认端口」为准（条目里写了端口的以条目为准）。
            </div>
          </div>

          <div className="field-row">
            <div className="field">
              <label htmlFor="bulk-port">默认端口</label>
              <input
                id="bulk-port"
                type="number"
                value={options.port}
                onChange={(event) =>
                  setOptions({ ...options, port: event.target.value })
                }
              />
              <div className="hint">条目里写了端口的以条目为准</div>
            </div>
            <div className="field">
              <label htmlFor="bulk-freq">检查周期（分钟）</label>
              <input
                id="bulk-freq"
                type="number"
                value={options.frequency_minutes}
                onChange={(event) =>
                  setOptions({ ...options, frequency_minutes: event.target.value })
                }
              />
              <div className="hint">1440 = 每天一次</div>
            </div>
          </div>

          <div className="field-row">
            <div className="field">
              <label htmlFor="bulk-threshold">到期预警提前天数（可选）</label>
              <input
                id="bulk-threshold"
                type="number"
                value={options.threshold_days}
                placeholder="默认 30"
                onChange={(event) =>
                  setOptions({ ...options, threshold_days: event.target.value })
                }
              />
              <div className="hint">留空使用默认多级预警</div>
            </div>
            <div className="field">
              <label>其它选项</label>
              <div className="checkbox-row" style={{ marginBottom: 8 }}>
                <input
                  id="bulk-skip"
                  type="checkbox"
                  checked={options.skip_existing}
                  onChange={(event) =>
                    setOptions({ ...options, skip_existing: event.target.checked })
                  }
                />
                <label htmlFor="bulk-skip">跳过已存在的相同域名与端口</label>
              </div>
              <div className="checkbox-row">
                <input
                  id="bulk-enabled"
                  type="checkbox"
                  checked={options.enabled}
                  onChange={(event) =>
                    setOptions({ ...options, enabled: event.target.checked })
                  }
                />
                <label htmlFor="bulk-enabled">导入后立即启用</label>
              </div>
            </div>
          </div>

          {previewing ? (
            <div className="parse-panel">
              <span className="muted-2">解析中…</span>
            </div>
          ) : preview ? (
            <div className="parse-panel">
              <div className="parse-stats">
                <span>共 {preview.total} 条</span>
                <span className="ok">可导入 {preview.targets.length}</span>
                {preview.duplicates.length > 0 ? (
                  <span>重复忽略 {preview.duplicates.length}</span>
                ) : null}
                {preview.invalid.length > 0 ? (
                  <span className="bad">无效 {preview.invalid.length}</span>
                ) : null}
              </div>

              {preview.invalid.length > 0 ? (
                <ul className="parse-list">
                  {preview.invalid.map((item, index) => (
                    <li key={`${item.input}-${index}`}>
                      <code>{item.input}</code> — {item.reason}
                    </li>
                  ))}
                </ul>
              ) : null}

              {preview.duplicates.length > 0 ? (
                <div className="muted-2" style={{ marginTop: 8 }}>
                  重复已忽略：
                  {preview.duplicates.slice(0, 8).join('、')}
                  {preview.duplicates.length > 8 ? ' 等' : ''}
                </div>
              ) : null}

              {preview.truncated ? (
                <div className="alert error" style={{ marginTop: 10, marginBottom: 0 }}>
                  条目数超过单次上限 500，超出部分未导入
                </div>
              ) : null}
            </div>
          ) : null}
        </>
      )}
    </Modal>
  );
}
