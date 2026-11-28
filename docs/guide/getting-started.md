# 快速开始

> 这一页只讲一件事：用 install.sh 装一个后端节点，再交给 systemd 守护。想搭完整测试站（前端 + 中间件 + 节点），看 [部署指南](/guide/)。

## 尝试一下

我们的开发团队已经部署了一个功能完整的预览站：
[预览站点](https://ipw.wsmdn.top/)

## 前置准备

- 一台 Linux 服务器（需 systemd；系统级安装要 root，非 root 也能装成用户级服务）
- 服务器上可访问 GitHub（下载 release 二进制）
- 无需本地编译环境，无需准备配置文件

## 开始部署

### 交互式一键部署（推荐）

```bash
# 获取安装脚本（任选其一）
git clone https://github.com/nomdn/ipw-cn && cd ipw-cn   # 或
curl -fsSL https://raw.githubusercontent.com/nomdn/ipw-cn/main/install.sh -o install.sh

# 系统级安装（推荐，root 权限）
sudo bash install.sh

# 非 root 时用这条：脚本会问是否改用 systemd --user，确认后装成用户级服务
bash install.sh
```

> [!WARNING]
> 别用 `curl ... | sudo bash` 这种管道执行方式。脚本要交互提问，管道会把脚本内容占住 stdin，`read` 读不到你的输入，配置流程直接乱掉；网断了还可能读到半截脚本，报 `syntax error near unexpected token`。**先把脚本下载完整再执行**。

脚本按顺序做：检测架构 → 交互式输入配置 → 你确认 → 下载最新 release 二进制 → 生成 systemd 服务并启动。

**交互式配置项**（直接回车使用默认值）：

| 配置项 | 默认值 | 说明 |
|--------|--------|------|
| 安装目录 | `/opt/lemon-ipw` | 二进制与工作目录；非 root 用户级安装默认是 `~/.local/share/lemon-ipw` |
| 监听端口 | `8080` | 后端 HTTP 端口 |
| 单栈模式 | 双栈 | `SINGLE_STACK`，`ipv4` / `ipv6` / 留空 |
| access-token | 留空 | 留空 = 不启用鉴权 |
| DNS 服务器 | 留空 | 主从逗号分隔（如 `119.28.28.28:53,223.5.5.5:53`）；留空 = 启动时自动探测系统 DNS |
| DNSSEC 专用 DNS | 留空 | 留空 = 用内置的 DNSSEC 解析器列表，不沿用 dns-server、也不探测系统 DNS；境内连不上这些境外解析器时手工填可达的 DNS |
| IP 数据库 | `N`（默认关） | 输入 `y` 才开；开启后首次启动下载约 450MB |
| CORS | 留空 | 逗号分隔允许来源 |
| 远端配置地址 | 留空 | `REMOTE_CONFIG_URL` |
| 节点 id | 回车自动生成 UUID | `NODE_ID`，也可以自己填；WS 注册和 HTTP 上报共用，这题在 WS 提问之前就问 |
| WS 通道接入 | `N` | 选 `y` 后输入 WS_URL / NODE_KEY |
| 其他环境变量 | 无 | 每行一个 `K=V`，空行结束。如需可信代理在此输入 `TRUSTED_PROXIES=<IP/CIDR 逗号分隔>`（配置后归属地接口只信任这些代理转发的 X-Forwarded-For，防伪造） |

**WS 通道接入规则**（选 `y` 时）：

- `WS_URL` 留空 = 贡献节点给 LEMONIPW项目组的两条公共中间件：`wss://boce-api.api-ipw.wsmdn.top/ws,wss://middleware-1.api-ipw.wsmdn.top/ws`。自填要写完整地址（`ws://` 或 `wss://` 开头，带 `/ws` 路径，如 `wss://host:8092/ws`）；逗号分隔多个会**同时连接全部（多活）**，每一条都要在对应中间件登记 key
- `NODE_ID` 不强制自动生成：回车才生成 UUID，也可以自己填。这一项在问"是否接入 WS"之前就问了，不管开不开 WS 都会写进服务配置
- `NODE_KEY` 留空会自动生成，不是必填。但中间件 `ws-keys` 里必须有这个节点，否则注册被拒 401。安装完成后脚本会提示把 `"<NODE_ID>": "<NODE_KEY>"` 加入每条连接对应中间件的 `ws-keys`

### 验证安装

```bash
systemctl status lemon-ipw        # 服务状态（active running）
curl http://127.0.0.1:8080/       # 应返回 {"status":"ok"}
journalctl -u lemon-ipw -f        # 实时日志
```

非 root 的用户级安装，运维命令都要带 `--user`：`systemctl --user status lemon-ipw`、`journalctl --user -u lemon-ipw -f`。

### 修改配置

```bash
sudo systemctl edit --full lemon-ipw   # 编辑环境变量
sudo systemctl daemon-reload && sudo systemctl restart lemon-ipw
```

## 下一步

- 部署**独立中间件**（WS 通道 / 多节点转发）：见 [中间件部署](/guide/deploy-middleware)
- 部署**前端**（Cloudflare Workers / EdgeOne Makers 等）：见 [前端部署](/guide/deploy-frontend)
- 完整**配置说明**（后端 / 前端 / 中间件 / 远端配置）：见 [配置文件](/guide/config)
- 手动**编译部署**（源码构建三个组件）：见 [后端节点部署](/guide/deploy-node) / [中间件部署](/guide/deploy-middleware) / [前端部署](/guide/deploy-frontend)
