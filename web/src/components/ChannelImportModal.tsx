import { useMemo, useRef, useState } from 'react';
import { api } from '../api.js';
import { ConfirmDialog } from './ConfirmDialog.js';
import { Icon } from './Icon.js';
import { Modal } from './Modal.js';
import {
  parseChannelsImport,
  type ChannelImportItem,
  type ChannelImportMode,
} from '../exporters.js';

const TYPE_LABELS: Record<ChannelImportItem['type'], string> = {
  email: '邮件',
  webhook: 'Webhook',
  wecom: '企业微信',
};

const SEVERITY_LABELS: Record<string, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
};

interface ChannelImportModalProps {
  onClose: () => void;
  /** 导入成功后回调，参数是给用户看的结论摘要 */
  onImported: (message: string) => void;
}

/**
 * 通知渠道导入弹窗。
 *
 * 支持粘贴 JSON 或直接选文件；解析结果先给个预览再确认，
 * 避免手一抖把整份渠道配置换掉。
 */
export function ChannelImportModal({
  onClose,
  onImported,
}: ChannelImportModalProps): React.JSX.Element {
  const [text, setText] = useState('');
  const [mode, setMode] = useState<ChannelImportMode>('merge');
  const [importing, setImporting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [confirmReplace, setConfirmReplace] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);

  const preview = useMemo(() => parseChannelsImport(text), [text]);

  const pickFile = async (file: File): Promise<void> => {
    setError(null);
    try {
      const content = await file.text();
      setText(content);
    } catch {
      setError('读取文件失败，请确认文件可读');
    }
  };

  const performImport = async (): Promise<void> => {
    setError(null);
    setImporting(true);
    try {
      const result = await api.importChannels({
        channels: preview.channels,
        mode,
      });
      const parts: string[] = [];
      if (result.created > 0) parts.push(`新增 ${result.created} 条`);
      if (result.updated > 0) parts.push(`覆盖 ${result.updated} 条`);
      if (result.removed > 0) parts.push(`清空 ${result.removed} 条`);
      // 结论交给外层用轻提示展示，弹窗自己关掉
      onImported(`导入完成：${parts.join('，') || '没有变化'}`);
      onClose();
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause));
    } finally {
      setImporting(false);
    }
  };

  const submit = (): void => {
    setError(null);
    if (!preview.ok) {
      setError(preview.error ?? '文件内容有问题，请修正后再导入');
      return;
    }
    if (mode === 'replace') {
      setConfirmReplace(true);
      return;
    }
    void performImport();
  };

  return (
    <Modal
      title="导入通知渠道"
      onClose={onClose}
      wide
      footer={
        <>
          <button
            type="button"
            className="btn"
            onClick={onClose}
            disabled={importing}
          >
            取消
          </button>
          <button
            type="button"
            className="btn primary"
            onClick={submit}
            disabled={importing || !preview.ok}
          >
            {importing ? '导入中…' : `导入 ${preview.channels.length} 条`}
          </button>
        </>
      }
    >
      {error ? <div className="alert error">{error}</div> : null}

      <div className="hint" style={{ marginBottom: 12 }}>
        粘贴导出的 JSON，或直接选择 JSON 文件。导入的是「通知设置」页导出的那份文件。
      </div>

      <div className="field">
        <label htmlFor="ci-text">渠道 JSON</label>
        <textarea
          id="ci-text"
          className="bulk-textarea"
          value={text}
          spellCheck={false}
          placeholder='{ "kind": "cert-monitor/channels", "channels": [ ... ] }'
          onChange={(event) => setText(event.target.value)}
        />
        <div className="import-toolbar">
          <button
            type="button"
            className="btn sm"
            onClick={() => fileInput.current?.click()}
            disabled={importing}
          >
            <Icon name="upload" size={14} />
            选择 JSON 文件
          </button>
          <button
            type="button"
            className="btn sm"
            onClick={() => setText('')}
            disabled={importing || !text}
          >
            <Icon name="trash" size={14} />
            清空
          </button>
        </div>
        <input
          ref={fileInput}
          type="file"
          accept=".json,application/json"
          style={{ display: 'none' }}
          onChange={(event) => {
            const file = event.target.files?.[0];
            if (file) void pickFile(file);
            event.target.value = '';
          }}
        />
      </div>

      <div className="field">
        <label>导入方式</label>
        <div className="radio-list">
          <label className="radio-row">
            <input
              type="radio"
              name="ci-mode"
              checked={mode === 'merge'}
              onChange={() => setMode('merge')}
            />
            <span>
              合并导入
              <em className="muted-2">同名渠道用文件里的配置覆盖，不同名的新增</em>
            </span>
          </label>
          <label className="radio-row">
            <input
              type="radio"
              name="ci-mode"
              checked={mode === 'replace'}
              onChange={() => setMode('replace')}
            />
            <span>
              覆盖全部
              <em className="muted-2">先清空当前所有渠道，再写入文件里的</em>
            </span>
          </label>
        </div>
      </div>

      {preview.error ? <div className="alert error">{preview.error}</div> : null}

      {preview.issues.length > 0 ? (
        <div className="alert error">
          <div>有 {preview.issues.length} 条无法导入：</div>
          <ul className="issue-list">
            {preview.issues.map((issue) => (
              <li key={issue.index}>
                第 {issue.index + 1} 条「{issue.name}」：{issue.reason}
              </li>
            ))}
          </ul>
        </div>
      ) : null}

      {preview.channels.length > 0 ? (
        <div className="field">
          <label>将要导入（{preview.channels.length} 条）</label>
          <div className="import-preview">
            <table>
              <thead>
                <tr>
                  <th>名称</th>
                  <th>类型</th>
                  <th>状态</th>
                  <th>最低级别</th>
                </tr>
              </thead>
              <tbody>
                {preview.channels.map((channel, index) => (
                  <tr key={`${channel.name}-${index}`}>
                    <td>{channel.name}</td>
                    <td className="muted">{TYPE_LABELS[channel.type] ?? channel.type}</td>
                    <td>
                      {channel.enabled ? (
                        <span className="badge healthy">启用</span>
                      ) : (
                        <span className="badge neutral">已停用</span>
                      )}
                    </td>
                    <td className="muted">{SEVERITY_LABELS[channel.min_severity] ?? channel.min_severity}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      ) : null}

      {confirmReplace ? (
        <ConfirmDialog
          title="覆盖导入通知渠道"
          message="覆盖导入会先清空当前所有通知渠道，再写入文件里的配置，此操作无法撤销。确定继续？"
          confirmLabel="清空并导入"
          danger
          busy={importing}
          onConfirm={() => {
            setConfirmReplace(false);
            void performImport();
          }}
          onCancel={() => setConfirmReplace(false)}
        />
      ) : null}
    </Modal>
  );
}
