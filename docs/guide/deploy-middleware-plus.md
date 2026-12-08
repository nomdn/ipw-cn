# 控制台（middleware-plus）部署

middleware-plus 是带控制台的全功能中间件：管理凭据与节点池、看仪表盘、改节点配置、下发 OTA 与拨测。镜像里自带前端页面和反向代理，**部署完打开就能用**。

## Docker 部署（推荐）

一条命令，一个容器搞定全部：

```bash
docker run -d --name middleware-plus \
  -p 8080:8080 \
  -v middleware-plus-data:/app/data \
  ghcr.io/nomdn/ipw-cn/lemon-ipw-middleware-plus:latest
```

打开 `http://服务器IP:8080`，首次访问会进初始化向导，创建管理员账号、选数据库（默认 SQLite）就完成了。

支持 amd64 / arm64 / armv7。

### 端口与数据

容器**只暴露一个端口**（默认 8080），所有东西都从这里进出：

| 走这条端口的是什么 | 容器内实际位置 |
|---|---|
| 控制台页面（静态文件） | 镜像内 `/app/console`，内置 nginx 伺服 |
| `/admin/*`、`/setup` | 中间件 API（8091） |
| `/ws` 节点接入、`/admin/ws` 仪表盘实时数据 | 中间件 WS（8092），nginx 已带 Upgrade 头 |
| `/v1/*`、`/middleware/*` 业务转发 | 中间件 API（8091） |
| `/report` 节点上报、`/remote-config/*` 托管配置 | 中间件 API（8091） |

所以节点的 `ws-url` 直接填 `ws://服务器IP:8080/ws`（注意是 `/ws`，`/admin/ws` 是控制台仪表盘专用的 JWT 通道），不用碰 8091/8092。

数据持久化只挂 `/app/data`（SQLite 库文件）。用 MySQL/PG 的话配 `DB_TYPE` / `DB_DSN` 环境变量，这个卷就不用了。

### 常用环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `CONSOLE_PORT` | `8080` | nginx 对外监听端口；改了记得同步 `-p` |
| `TRUSTED_PROXIES` | `127.0.0.1` | 信任的反代来源；容器内 nginx 是 127.0.0.1，默认值就是对的 |
| `HUB_BASE_URL` | 空 | 节点托管配置的对外地址。有端口映射或反代时**必须显式配**（如 `https://console.example.com`），否则节点拿到的托管地址连不上 |
| `PORT` / `WS_PORT` | `8091` / `8092` | 容器内 API/WS 端口，nginx 按这两个写死，一般不要动 |
| `DB_TYPE` / `DB_DSN` | sqlite | 换 MySQL / PostgreSQL 时用 |
| `RATE_LIMIT` | `120` | 每分钟限流（按真实客户端 IP 分桶） |

完整变量见 `setting.json.example` 和部署后的控制台设置页。

## 前面套一层 HTTPS

容器里的 nginx 没编 SSL，公网加 https 在外面再放一层反代（Caddy 最省事）：

```caddy
console.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

nginx 的话 WebSocket 那条要带升级头：

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
}
```

外层反代的 IP 要加进 `TRUSTED_PROXIES`，否则限流按外层反代 IP 统一分桶。

## 二进制部署（Release 压缩包）

打 `v*` 标签的 Release 附带 `middleware-plus-<系统>-<架构>.tar.gz`，包内：

```
middleware-plus          # 二进制（Windows 版带 .exe）
console/                 # 控制台前端静态文件
setting.json.example     # 配置示例
```

**二进制本身不伺服前端页面**，API 起来后还需要把 `console/` 托管出来。步骤：

```bash
tar -xzf middleware-plus-linux-amd64.tar.gz -C /opt/middleware-plus
cd /opt/middleware-plus
cp setting.json.example setting.json
./middleware-plus        # API 在 8091，WS 在 8092
```

设成 systemd 服务（`/etc/systemd/system/middleware-plus.service`）：

```ini
[Unit]
Description=middleware-plus
After=network.target

[Service]
WorkingDirectory=/opt/middleware-plus
ExecStart=/opt/middleware-plus/middleware-plus
Restart=always
User=nobody

[Install]
WantedBy=multi-user.target
```

然后用 nginx 把前端和 API 合到同一个域名（`console/` 就是解压出来的那个目录）：

```nginx
server {
    listen 80;
    server_name console.example.com;

    # 节点接入通道：节点的 ws-url 填 ws://console.example.com/ws
    location /ws {
        proxy_pass http://127.0.0.1:8092;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_read_timeout 3600s;
    }

    # 控制台仪表盘实时数据
    location /admin/ws {
        proxy_pass http://127.0.0.1:8092;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_read_timeout 3600s;
    }

    location ~ ^/(admin|setup|v1|middleware|report|remote-config)(/|$) {
        proxy_pass http://127.0.0.1:8091;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
    }

    location / {
        root /opt/middleware-plus/console;
        try_files $uri $uri/ /index.html;
    }
}
```

四个容易漏的点：

- `/ws`（节点接入）和 `/admin/ws`（控制台仪表盘）是**两条不同的 WS 通道**，都在 8092 上，都要转 8092 并带 `Upgrade` 头；漏了 `/ws` 的话节点握手会拿到 HTML 而不是升级应答。`/ws` 还要带上 `X-Real-IP` / `X-Forwarded-For`——控制台「待接入节点」的来源地址取自这两个头，不传的话所有节点都显示成 `127.0.0.1`
- `/v1`、`/middleware`、`/report`、`/remote-config` 也要转发，漏了这些路径的请求会落到前端页面（返回 HTML 而不是 JSON），排查起来很费劲
- 反代来源加进 `TRUSTED_PROXIES`（如 `127.0.0.1`），限流才按真实客户端 IP 分桶；`TRUSTED_PROXIES` 留空时，中间件默认只对**回环与私网**来源采信这两个头
- `HUB_BASE_URL` 配成对外域名，节点托管配置功能才能用

## 两个部署方式的取舍

| | Docker | 二进制 |
|---|---|---|
| 前端页面 | 镜像自带，零配置 | 自己托管 `console/` |
| 反向代理 | 内置 nginx | 自己装 |
| 升级 | 换镜像 tag 重启 | 重新下载压缩包替换二进制 |
| 适合 | 直接上线 | 已有自己的部署体系、要改镜像里的东西 |
