import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import { vitePluginForArco } from "@arco-plugins/vite-react";
import { defineConfig } from "vite";
import { fileURLToPath } from "node:url";

const ROOT = fileURLToPath(new URL(".", import.meta.url));

/**
 * 前端只负责页面渲染，所有数据来自 Go 后端。
 * - 开发：/api 代理到 GO_API_ORIGIN（默认 http://127.0.0.1:3001）
 * - 生产：`vite build` 产物由 Go 用 go:embed 托管，天然同源
 */
const API_TARGET = (process.env.GO_API_ORIGIN ?? "http://127.0.0.1:3001").replace(/\/$/, "");

export default defineConfig({
  plugins: [react(), tailwindcss(), vitePluginForArco({ style: "css" })],
  resolve: {
    alias: { "@": ROOT },
  },
  server: {
    port: Number(process.env.WEB_PORT) || 3000,
    strictPort: false,
    proxy: {
      "/api": {
        target: API_TARGET,
        changeOrigin: false,
      },
    },
  },
  build: {
    // 产物直接给 Go 的 go:embed 用，部署时只需一个二进制
    outDir: "backend/web/dist",
    emptyOutDir: true,
    chunkSizeWarningLimit: 1200,
    rollupOptions: {
      output: {
        // 把框架与 UI 库合并成稳定的大块，避免被拆成几十个小请求；
        // 业务页面仍按路由懒加载。
        manualChunks(id: string) {
          // Quill 只有后台「公告」编辑弹窗才用得到，单独成块后
          // 只有懒加载到该路由时才会下载，访客端不受影响。
          if (
            id.includes("node_modules/quill") ||
            id.includes("node_modules/parchment")
          ) {
            return "vendor-quill";
          }
          // 核心框架单独分包，长效缓存且体积小（~50KB gzip）
          if (
            id.includes("node_modules/react/") ||
            id.includes("node_modules/react-dom/") ||
            id.includes("node_modules/scheduler/") ||
            id.includes("node_modules/react-router")
          ) {
            return "vendor-react";
          }
          // 其余依赖（如 @arco-design/web-react、qrcode、dayjs、dompurify）交由 Rollup
          // 按路由自动拆包，避免后台的 Table/Form/DatePicker/Tree 等重型组件被塞进首页首屏。
          return undefined;
        },
      },
    },
  },
});
