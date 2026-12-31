import { useEffect, type ReactNode } from 'react';
import { Icon } from './Icon.js';

interface DrawerProps {
  title: string;
  onClose: () => void;
  children: ReactNode;
  footer?: ReactNode;
  /** 标题下方的补充说明 */
  subtitle?: ReactNode;
}

/**
 * 侧边抽屉。
 *
 * 与居中的 Modal 相对：抽屉从右侧滑出，适合放「内容较长、需要一直参照页面」
 * 的东西，比如整份 JSON。
 */
export function Drawer({ title, subtitle, onClose, children, footer }: DrawerProps): React.JSX.Element {
  useEffect(() => {
    const handler = (event: KeyboardEvent): void => {
      if (event.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', handler);
    return () => window.removeEventListener('keydown', handler);
  }, [onClose]);

  return (
    <div className="drawer-backdrop" onClick={onClose}>
      <aside
        className="drawer"
        onClick={(event) => event.stopPropagation()}
        role="dialog"
        aria-modal="true"
        aria-label={title}
      >
        <div className="drawer-head">
          <div className="drawer-head-text">
            <h3>{title}</h3>
            {subtitle ? <div className="drawer-sub">{subtitle}</div> : null}
          </div>
          <button type="button" className="btn ghost icon" onClick={onClose} aria-label="关闭">
            <Icon name="x" size={16} />
          </button>
        </div>
        <div className="drawer-body">{children}</div>
        {footer ? <div className="drawer-foot">{footer}</div> : null}
      </aside>
    </div>
  );
}
