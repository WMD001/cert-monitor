import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

/**
 * 挂在子路径下时用 BASE_PATH 指定，例如 BASE_PATH=/cert-monitor/
 *
 * 不设置的话产物里的资源路径是绝对路径 /assets/xxx.js，
 * 反代把站点挂在 /cert-monitor/ 下时，这些请求会落到 SPA 兜底路由，
 * 返回的 HTML 被当成 JS 解析，整页白屏。
 */
const base = process.env.BASE_PATH ?? '/';

export default defineConfig({
  base,
  plugins: [react()],
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:3000',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
  },
});
