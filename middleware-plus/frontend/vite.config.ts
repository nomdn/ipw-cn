import tailwindcss from '@tailwindcss/vite'
import vue from '@vitejs/plugin-vue'
import path from 'node:path'
import { defineConfig } from 'vite'

// 后端：HTTP 在 8091，WS（节点通道 + 仪表盘实时数据）在 8092。
const API = 'http://127.0.0.1:8091'
const WS = 'ws://127.0.0.1:8092'

// 控制台与后端合并到同一个 origin：下面这张表要和 main.go 的路由表一一对应，
// 漏掉一条，该路径在控制台 origin 上就会落到 SPA 的 index.html（表现为返回一段 HTML 而不是 JSON）。
const proxy = {
  // /admin/ws 必须排在 /admin 之前，否则会被先匹配到 HTTP 代理上（握手直接失败）。
  '/admin/ws': { target: WS, ws: true, changeOrigin: true },
  '/admin': { target: API, changeOrigin: true },
  '/setup': { target: API, changeOrigin: true },
  // 业务转发口（GET 专用）：/v1/<节点>/<api>/<目标>，两条前缀等价，都进 middlewareHandler
  '/v1': { target: API, changeOrigin: true },
  '/middleware': { target: API, changeOrigin: true },
  // 公开节点池接口。这里必须精确匹配：控制台自己的页面路由就挂在 /nodes/ 下
  // （/nodes/list、/nodes/config 等），前缀代理会把页面导航一起转给后端。
  // 键以 ^ 开头时 vite 按正则匹配整段 url（含 query），所以要带上 query 的容错。
  '^/nodes/?(?:\\?.*)?$': { target: API, changeOrigin: true },
  // 节点侧接口：拨测明细/统计上报、托管配置的公开读取（鉴权靠 URL 里的 token）
  '/report': { target: API, changeOrigin: true },
  '/remote-config': { target: API, changeOrigin: true },
}

export default defineConfig({
  plugins: [vue(), tailwindcss()],
  resolve: {
    alias: {
      '@': path.resolve(import.meta.dirname, './src'),
    },
  },
  server: { proxy },
  preview: { proxy },
})
