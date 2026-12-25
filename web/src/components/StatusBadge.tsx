import { STATUS_LABELS, type MonitorStatus, type Severity } from '../types.js';

export function StatusBadge({ status }: { status: MonitorStatus | null }): React.JSX.Element {
  if (!status) return <span className="badge unchecked">未检测</span>;
  return <span className={`badge ${status}`}>{STATUS_LABELS[status]}</span>;
}

const SEVERITY_TEXT: Record<Severity, string> = {
  info: '提示',
  warning: '警告',
  critical: '严重',
};

export function SeverityBadge({ severity }: { severity: Severity | null }): React.JSX.Element | null {
  if (!severity) return null;
  return <span className={`badge ${severity}`}>{SEVERITY_TEXT[severity]}</span>;
}
