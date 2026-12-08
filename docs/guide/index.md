# 部署指南

## 三块组件，按需组合

Lemon IPW 是前后端分离的，分成**后端节点**、**独立中间件**、**前端**三块。三块可以分开部署，按需组合：

| 组件 | 干什么 | 怎么部署 |
|------|--------|----------|
| [后端节点](/guide/deploy-node) | 提供全部检测 API | EdgeOne / Vercel / Docker / 二进制 |
| [独立中间件](/guide/deploy-middleware) | 转发请求、注入 Key | Docker / 二进制 |
| [控制台（middleware-plus）](/guide/deploy-middleware-plus) | 可视化管理凭据、节点池、节点配置与升级，并向节点批量下发拨测 | Docker / 二进制 |
| [前端](/guide/deploy-frontend) | 展示数据、发接口请求 | EdgeOne / Vercel / Cloudflare Workers / 直接运行 |

前端调接口走两条路：直接打 `/v1/*` 到后端，或者走 `/middleware/*` 由中间件转发。前端按节点列表挨个试，某个节点连不上就自动换下一个。

## CI/CD

仓库里有几条 GitHub Actions 流水线，触发方式各不相同：

| 工作流 | 什么时候触发 | 部署到哪里 |
|--------|------|----------|
| `frontend-ssr.yml` | push 到 `main`（改了 `frontend-ssr/` 时），或手动 | 前端 → Cloudflare Workers |
| `edgeone-backend.yml` | push 到 `main`，且改了 `serverless/edgeone/` | `serverless/edgeone/` → EdgeOne Pages |
| `build_and_release.yml` | 打 `v*` 标签 | 后端 + 中间件 + 控制台多平台构建，发布 Release（控制台为含前端的压缩包） |
| `docker.yml` | 打 `v*` 标签 | 多架构镜像推到 GHCR（含控制台全家桶镜像，自带前端和反代） |
