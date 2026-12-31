import { useEffect } from 'react';
import { NavLink, Outlet, useLocation } from 'react-router-dom';
import { api } from '../api.js';
import { useAsync } from '../hooks.js';
import { Icon, type IconName } from './Icon.js';

const navClass = ({ isActive }: { isActive: boolean }): string => (isActive ? 'active' : '');

interface NavItem {
  to: string;
  label: string;
  icon: IconName;
  end?: boolean;
}

const MONITOR_NAV: NavItem[] = [
  { to: '/', label: '总览', icon: 'dashboard', end: true },
  { to: '/monitors', label: '监控目标', icon: 'shield' },
  { to: '/events', label: '告警事件', icon: 'bell' },
];

const SYSTEM_NAV: NavItem[] = [{ to: '/settings', label: '通知设置', icon: 'settings' }];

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
          <img
            className="brand-mark"
            src={`${import.meta.env.BASE_URL}icon.svg`}
            width={36}
            height={36}
            alt="证书监控图标"
          />
          <div className="brand-text">
            <strong>证书监控</strong>
            <span>Cert Monitor</span>
          </div>
        </div>

        <nav className="nav">
          <div className="nav-label">监控</div>
          {MONITOR_NAV.map((item) => (
            <NavLink key={item.to} to={item.to} end={item.end} className={navClass}>
              <span className="nav-item">
                <Icon name={item.icon} size={16} />
                {item.label}
              </span>
              {item.to === '/events' && pending > 0 ? (
                <span className="nav-badge">{pending}</span>
              ) : null}
            </NavLink>
          ))}

          <div className="nav-label" style={{ marginTop: 14 }}>
            系统
          </div>
          {SYSTEM_NAV.map((item) => (
            <NavLink key={item.to} to={item.to} className={navClass}>
              <span className="nav-item">
                <Icon name={item.icon} size={16} />
                {item.label}
              </span>
            </NavLink>
          ))}
        </nav>

        <div className="sidebar-footer">v0.1.0 · 本机自用部署</div>
      </aside>

      <main className="main">
        <Outlet />
      </main>
    </div>
  );
}
