import { useEffect } from 'react';
import { NavLink, Outlet, useLocation } from 'react-router-dom';
import { api } from '../api.js';
import { useAsync } from '../hooks.js';

const navClass = ({ isActive }: { isActive: boolean }): string => (isActive ? 'active' : '');

export default function Layout(): React.JSX.Element {
  const location = useLocation();
  // 角标要跟着事件确认实时变化，所以路由切换时重新拉取，并定时轮询兜底
  const { data, reload } = useAsync(() => api.dashboard(), [location.pathname]);
  const pending = data?.totals.unacknowledgedEvents ?? 0;

  useEffect(() => {
    const timer = setInterval(reload, 30_000);
    return () => clearInterval(timer);
  }, [reload]);

  return (
    <div className="app-shell">
      <aside className="sidebar">
        <div className="brand">
          <div className="brand-mark">证</div>
          <div className="brand-text">
            <strong>证书监控</strong>
            <span>Cert Monitor</span>
          </div>
        </div>

        <nav className="nav">
          <div className="nav-label">监控</div>
          <NavLink to="/" end className={navClass}>
            总览
          </NavLink>
          <NavLink to="/monitors" className={navClass}>
            监控目标
          </NavLink>
          <NavLink to="/events" className={navClass}>
            告警事件
            {pending > 0 ? <span className="nav-badge">{pending}</span> : null}
          </NavLink>

          <div className="nav-label" style={{ marginTop: 14 }}>
            系统
          </div>
          <NavLink to="/settings" className={navClass}>
            通知设置
          </NavLink>
        </nav>

        <div className="sidebar-footer">v0.1.0 · 本机自用部署</div>
      </aside>

      <main className="main">
        <Outlet />
      </main>
    </div>
  );
}
