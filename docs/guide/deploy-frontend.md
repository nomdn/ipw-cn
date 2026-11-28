# 前端部署

前端在 `frontend-ssr/`，负责页面展示和调接口，用 Nuxt 4 SSR 构建。

## 先知道几件事

| 项 | 说明 |
|----|------|
| 技术栈 | Nuxt 4 + Vue 3 + Element Plus + VueUse |
| 运行时 | Node.js；仓库根 `.node-version` 写的是 24，前端 CI 里固定用 22；包管理器 pnpm 10 |
| 构建命令 | `pnpm build` |
| 构建产物 | `.output/server/index.mjs`（服务端） + `.output/public/`（静态资源） |

本地跑起来：

```bash
cd frontend-ssr
pnpm install
pnpm dev
```

## 配置

所有配置集中在 `frontend-ssr/config/index.ts`，完整字段见 [配置文件](/guide/config) 的「前端」一节。常用的几个：

| 配置项 | 管什么 |
|--------|--------|
| `siteUrl` | 站点对外地址 |
| `siteName` | 站点名称（页面标题 / 描述 / 页脚品牌） |
| `APIBaseURL` | 拨测节点池，分 `DualStack` / `IPv4` / `IPv6` 三栈 |
| `IPLocationAPI` | IP 归属地 / ASN 节点池，不分栈 |
| `Middleware` | 外部独立中间件地址列表，按顺序试，失败换下一个 |
| `EnableInternalMiddleware` | 要不要用内置中间件兜底，默认 `true` |
| `rateLimitPerMinute` | 内置中间件单 IP 限流次数，默认 `120` 次/分钟，`0` 表示不限 |
| `v4OnlyAPI` / `v6OnlyAPI` / `DualStackAPI` | 出站 IP 检测接口，浏览器直连要用带 CORS 的 wsmdn.top 那几个 |
| `umamiHost` 等 | Umami 统计 |
| `ICP` / `GongAn` | 页脚备案号 |
| `noindex` | 要不要禁止搜索引擎收录 |

密钥别写进 `config/index.ts` 提交到仓库，用环境变量或部署平台的配置覆盖。

## 四种部署方式

### EdgeOne（一键）

腾讯云 EdgeOne 原生支持 Nuxt，点按钮就能从仓库部署，构建命令都预置好了：

[![使用 EdgeOne Makers 部署](https://cdnstatic.tencentcs.com/edgeone/pages/deploy.svg)](https://console.cloud.tencent.com/edgeone/makers/new?repository-url=https%3A%2F%2Fgithub.com%2Fnomdn%2Fipw-cn&root-directory=frontend-ssr&install-command=pnpm%20install&build-command=pnpm%20run%20build&output-directory=.output)

### Vercel（一键）

点按钮导入，仓库根目录已经预置成 `frontend-ssr`：

[![Deploy with Vercel](https://vercel.com/button)](https://vercel.com/new/clone?repository-url=https%3A%2F%2Fgithub.com%2Fnomdn%2Fipw-cn&root-directory=frontend-ssr&install-command=pnpm%20install&build-command=pnpm%20run%20build&output-directory=.output)

### Cloudflare Workers（命令行）

```bash
cd frontend-ssr
pnpm build
pnpm deploy   # 等于 pnpm build && wrangler deploy
```

先配认证，二选一：

```bash
# CI 里用环境变量
export CLOUDFLARE_API_TOKEN=your_api_token
export CLOUDFLARE_ACCOUNT_ID=your_account_id

# 本地交互登录
npx wrangler login
```

Cloudflare 的部署按钮不支持子目录，而前端在 `frontend-ssr/` 里，所以没有一键按钮，只能用上面的命令或下面的 CI。

### 自己用 Node 跑

产物是 JS 脚本加静态资源，不是二进制，直接跑就行：

```bash
cd frontend-ssr
pnpm build
node .output/server/index.mjs   # 默认监听 3000 端口
```

生产环境用 systemd / pm2 之类的守护进程保活。

## CI/CD

`.github/workflows/frontend-ssr.yml`：push 到 `main` 且改了 `frontend-ssr/**` 就自动部署，也能在 Actions 页面手动跑。

步骤：checkout → Node 22 + pnpm 10 → `pnpm install` → `pnpm run deploy --keep-vars`。需要 `CLOUDFLARE_API_TOKEN`、`CLOUDFLARE_ACCOUNT_ID` 两个 Secrets，并设置 `NITRO_PRESET: cloudflare_module`。

## 缓存

缓存头两边都设了：

- 应用侧：`frontend-ssr/public/_headers` 给 `/_nuxt/*` 设 `public, max-age=31536000, immutable`，`/docimg/*` 设一周，`/*` 设一天；`nuxt.config.ts` 的 `nitro.publicAssets` 把 `public/` 资源 `maxAge` 设为 0
- Vercel 上 `vercel.json` 也设了对应的 `Cache-Control`

改缓存策略要一起改，别只动 CDN。

## 常见问题

- **部署后接口 403 / 跨域**：后端 `cors` 没配允许域名（独立中间件在 `middleware-go/setting.json` 的 `cors`，逗号分隔）。服务端转发不带 `Origin`，只有浏览器直连才受 CORS 限制
- **出站 IP 检测接口被浏览器拦**：这些接口要带 CORS，详见 [配置文件](/guide/config) 的「出站 IP 检测接口」一节
