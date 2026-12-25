/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** 构建时的资源根路径，跟随 BASE_PATH */
  readonly BASE_URL: string;
  /** 接口根路径，默认 /api；子路径部署时可用 VITE_API_BASE 覆盖 */
  readonly VITE_API_BASE?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
