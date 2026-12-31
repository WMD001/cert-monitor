import type { ReactNode, SVGProps } from 'react';

/**
 * 应用图标集合。
 *
 * 全部为 24x24 线性 SVG，统一使用 currentColor 描边，风格与页面深色主题一致；
 * 不依赖任何图标库，避免为几十个图标引入额外打包体积。
 */
export type IconName =
  | 'dashboard'
  | 'shield'
  | 'bell'
  | 'settings'
  | 'refresh'
  | 'download'
  | 'upload'
  | 'plus'
  | 'trash'
  | 'zap'
  | 'pause'
  | 'edit'
  | 'x'
  | 'check'
  | 'search'
  | 'copy'
  | 'chevronRight'
  | 'arrowLeft'
  | 'clock'
  | 'mail'
  | 'alertTriangle'
  | 'info'
  | 'checkCircle'
  | 'inbox'
  | 'send'
  | 'fileText'
  | 'calendar'
  | 'activity'
  | 'loader';

const PATHS: Record<IconName, ReactNode> = {
  dashboard: (
    <>
      <rect x="3" y="3" width="7" height="7" rx="1.6" />
      <rect x="14" y="3" width="7" height="7" rx="1.6" />
      <rect x="3" y="14" width="7" height="7" rx="1.6" />
      <rect x="14" y="14" width="7" height="7" rx="1.6" />
    </>
  ),
  shield: (
    <>
      <path d="M12 3 5 5.7v5.6c0 4.5 2.9 7.9 7 9.7 4.1-1.8 7-5.2 7-9.7V5.7L12 3Z" />
      <path d="m9 11.8 2.2 2.2 4-4.3" />
    </>
  ),
  bell: (
    <>
      <path d="M18 8a6 6 0 0 0-12 0c0 6-2.5 8-2.5 8h17S18 14 18 8Z" />
      <path d="M13.7 20a2 2 0 0 1-3.4 0" />
    </>
  ),
  settings: (
    <>
      <path d="M4 7h8" />
      <circle cx="15" cy="7" r="2.2" />
      <path d="M17.2 7H20" />
      <path d="M4 17h2.8" />
      <circle cx="9" cy="17" r="2.2" />
      <path d="M11.2 17H20" />
      <path d="M4 12h4" />
      <circle cx="10.5" cy="12" r="2.2" />
      <path d="M12.7 12H20" />
    </>
  ),
  refresh: (
    <>
      <path d="M20 11a8 8 0 1 0-2.4 6" />
      <path d="M20 4.5V11h-6.5" />
    </>
  ),
  download: (
    <>
      <path d="M12 4v11" />
      <path d="m7.5 10.5 4.5 4.5 4.5-4.5" />
      <path d="M4 19h16" />
    </>
  ),
  upload: (
    <>
      <path d="M12 16V5" />
      <path d="m7.5 9.5 4.5-4.5 4.5 4.5" />
      <path d="M4 19h16" />
    </>
  ),
  plus: (
    <>
      <path d="M12 5v14" />
      <path d="M5 12h14" />
    </>
  ),
  trash: (
    <>
      <path d="M4 7h16" />
      <path d="M9 7V4.8A.8.8 0 0 1 9.8 4h4.4a.8.8 0 0 1 .8.8V7" />
      <path d="m6.5 7 .8 12.2a1 1 0 0 0 1 .8h7.4a1 1 0 0 0 1-.8L17.5 7" />
      <path d="M10 11v5.5" />
      <path d="M14 11v5.5" />
    </>
  ),
  zap: <path d="M13 2 5 13.5h5.5L10 22l8-11.5h-5.5L13 2Z" />,
  pause: (
    <>
      <path d="M8.5 5v14" strokeWidth="2.6" />
      <path d="M15.5 5v14" strokeWidth="2.6" />
    </>
  ),
  edit: (
    <>
      <path d="M4 20h4.2L19.5 8.7a1.8 1.8 0 0 0 0-2.6l-1.6-1.6a1.8 1.8 0 0 0-2.6 0L4 15.8V20Z" />
      <path d="m13.8 6 4.2 4.2" />
    </>
  ),
  x: (
    <>
      <path d="M6 6l12 12" />
      <path d="M18 6 6 18" />
    </>
  ),
  check: <path d="m5 12.5 4.5 4.5L19 7" />,
  search: (
    <>
      <circle cx="11" cy="11" r="6.5" />
      <path d="m16 16 4.5 4.5" />
    </>
  ),
  copy: (
    <>
      <rect x="9" y="9" width="11" height="11" rx="2" />
      <path d="M5 15V6a2 2 0 0 1 2-2h9" />
    </>
  ),
  chevronRight: <path d="m9 5 7 7-7 7" />,
  arrowLeft: (
    <>
      <path d="M19 12H5" />
      <path d="m11 6-6 6 6 6" />
    </>
  ),
  clock: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 7.5V12l3 2" />
    </>
  ),
  mail: (
    <>
      <rect x="3" y="5" width="18" height="14" rx="2.5" />
      <path d="m4 7 8 6 8-6" />
    </>
  ),
  alertTriangle: (
    <>
      <path d="M12 3.5 2.8 19a1.2 1.2 0 0 0 1 1.8h16.4a1.2 1.2 0 0 0 1-1.8L12 3.5Z" />
      <path d="M12 9.5v4.5" />
      <circle cx="12" cy="17" r=".7" fill="currentColor" stroke="none" />
    </>
  ),
  info: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 11v5" />
      <circle cx="12" cy="7.8" r=".7" fill="currentColor" stroke="none" />
    </>
  ),
  checkCircle: (
    <>
      <circle cx="12" cy="12" r="8.5" />
      <path d="m8.2 12.3 2.6 2.6 5-5.3" />
    </>
  ),
  inbox: (
    <>
      <path d="M5.5 5h13L20 13v4.5a1.5 1.5 0 0 1-1.5 1.5h-13A1.5 1.5 0 0 1 4 17.5V13l1.5-8Z" />
      <path d="M4 13h4.2l1.4 2.6h4.8L15.8 13H20" />
    </>
  ),
  send: (
    <>
      <path d="M21 3 10.5 13.5" />
      <path d="M21 3 14.5 21l-4-7.5L3 9.5 21 3Z" />
    </>
  ),
  fileText: (
    <>
      <path d="M13 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V9l-6-6Z" />
      <path d="M13 3v6h6" />
      <path d="M9 13h6" />
      <path d="M9 17h4" />
    </>
  ),
  calendar: (
    <>
      <rect x="3.5" y="5" width="17" height="15" rx="2.5" />
      <path d="M8 3v4" />
      <path d="M16 3v4" />
      <path d="M3.5 10h17" />
    </>
  ),
  activity: <path d="M3 12h4l2.5-7 5 14L17 12h4" />,
  loader: <path d="M12 3a9 9 0 1 0 9 9" />,
};

export interface IconProps extends Omit<SVGProps<SVGSVGElement>, 'name'> {
  name: IconName;
  size?: number;
}

/** 渲染一个内联 SVG 图标。 */
export function Icon({ name, size = 16, className, ...rest }: IconProps): React.JSX.Element {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
      focusable="false"
      className={className ? `icon ${className}` : 'icon'}
      {...rest}
    >
      {PATHS[name]}
    </svg>
  );
}
