import { useState, type ReactNode } from 'react';
import { Drawer } from './Drawer.js';
import { Icon } from './Icon.js';
import { copyText, downloadTextFile } from '../utils.js';

interface JsonExportDrawerProps {
  title: string;
  subtitle?: ReactNode;
  /** 要展示的 JSON 文本 */
  json: string | null;
  /** 下载时的文件名 */
  fileName: string;
  loading?: boolean;
  error?: string | null;
  /** 抽屉顶部的额外控件，例如「包含敏感字段」开关 */
  extra?: ReactNode;
  onClose: () => void;
}

/**
 * JSON 展示抽屉：左边看内容，右边能直接复制或下载成文件。
 */
export function JsonExportDrawer({
  title,
  subtitle,
  json,
  fileName,
  loading = false,
  error = null,
  extra,
  onClose,
}: JsonExportDrawerProps): React.JSX.Element {
  const [copied, setCopied] = useState(false);
  const [copyFailed, setCopyFailed] = useState(false);

  const handleCopy = async (): Promise<void> => {
    const ok = await copyText(json ?? '');
    setCopied(ok);
    setCopyFailed(!ok);
    if (ok) {
      window.setTimeout(() => setCopied(false), 2000);
    }
  };

  const handleDownload = (): void => {
    downloadTextFile(fileName, json ?? '');
  };

  return (
    <Drawer
      title={title}
      subtitle={subtitle}
      onClose={onClose}
      footer={
        <>
          <button
            type="button"
            className="btn"
            onClick={() => void handleCopy()}
            disabled={loading || !json}
          >
            <Icon name={copied ? 'check' : 'copy'} size={14} />
            {copied ? '已复制' : '复制 JSON'}
          </button>
          <button
            type="button"
            className="btn primary"
            onClick={handleDownload}
            disabled={loading || !json}
          >
            <Icon name="download" size={14} />
            下载 JSON 文件
          </button>
        </>
      }
    >
      {extra ? <div className="drawer-extra">{extra}</div> : null}

      {copyFailed ? (
        <div className="alert error">
          浏览器拒绝了剪贴板访问，请改用「下载 JSON 文件」，或手动选中下面的内容复制。
        </div>
      ) : null}

      {error ? <div className="alert error">{error}</div> : null}

      {loading ? (
        <div className="loading">生成中…</div>
      ) : json ? (
        <>
          <div className="hint" style={{ marginBottom: 10 }}>
            文件名：<span className="mono">{fileName}</span>
          </div>
          <pre className="json-view">{json}</pre>
        </>
      ) : (
        <div className="empty">
          <div className="icon">
            <Icon name="fileText" size={30} />
          </div>
          <p>没有可导出的内容</p>
        </div>
      )}
    </Drawer>
  );
}
