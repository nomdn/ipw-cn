# Changelog

本文件记录面向用户/运维的版本变更。格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本（SemVer）。

## [v4.5.0] - 2026-11-29

> 控制台节点凭据可以修改了；同时修掉配置页徽标误导与长标识撑破弹窗两个问题。

### ✨ 新功能

- **节点凭据可编辑**：「接入凭据」页每行新增「编辑」入口，节点名称、上报方式、协议栈、归属地与 API Token / WS Key 都能改。凭据回显后直接修改，留空保存即清空；节点标识保持不变

### 🐛 修复

- **配置页徽标与状态矛盾**：节点 WS 掉线后配置读取失败，但页头仍显示上一次成功时的「WS 长连接 / 版本号」徽标，看起来像「明明走 WS 却提示改走 WS」。失败时改为从运维概览拉取实时通道状态校正徽标
- **长节点标识撑破弹窗**：接入节点时标识过长会把「新增节点」弹窗与待接入下拉撑出屏幕。下拉改为截断显示，弹窗限高、表单区独立滚动

## [v4.4.1] - 2026-11-29

> 修复 Docker 镜像两个启动/接入问题，CI 加镜像冒烟测试。**建议所有容器部署用户升级。**

### 🐛 修复

- **镜像无法启动**：内置 nginx 用了 `location ~` 正则匹配，但裁剪编译没有 PCRE，容器一起来就报 `using regex ... requires PCRE library` 退出。改为前缀 location，行为不变
- **节点无法从控制台端口接入**：节点 WS 通道 `/ws` 未被 nginx 转发，握手拿到的是前端页面而非升级应答。已补 `location /ws → 8092`，节点 `ws-url` 填 `ws://服务器IP:8080/ws`

### 🧰 其他

- docker.yml 在 amd64 构建后自动起容器做冒烟测试（控制台 HTML、`/setup/status` JSON、`/v1` 畸形路径 400、`/remote-config` 404、`/ws` 非 HTML），配置类问题在 CI 就拦截

## [v4.4.0] - 2026-11-28

> 新增控制台 middleware-plus：凭据、节点池、节点配置与升级全部可视化。Docker 镜像自带前端和反代，部署完打开就能用。

### ✨ 新功能

- **控制台（middleware-plus）**：可视化管理接入凭据与节点池、拨测仪表盘；节点配置支持单节点读写 `setting.json` 与批量下发（WS 长连接优先、HTTP 管理面兜底）；远端配置由控制台托管（脱敏落库、轮换 token、随下发注入 `remote-config-url`）；节点升级支持批量 OTA、批量重启与版本 / 在线时长 / 掉线次数观测，结果以节点重连上报为准
- **节点池一键导出**：节点配置页把登记的节点（含明文 api-keys / ws-keys）导出为 middleware-go `setting.json` 片段，批量模式可按勾选节点导出
- **节点重启能力**：节点侧新增 WS `type=restart` 与 `POST /v1/restart`，`/info` 与注册报文带上报版本、进程启动时刻与运行秒数
- **构建目标**：打 `v*` 标签后 Release 附带 `middleware-plus-<系统>-<架构>` 压缩包（二进制 + 前端 + 配置示例，覆盖 linux / windows / darwin / freebsd）；Docker 镜像 `ghcr.io/nomdn/ipw-cn/lemon-ipw-middleware-plus`（amd64 / arm64 / armv7）自带控制台前端与源码编译的轻量 nginx，对外单端口，部署即用
- **部署文档**：新增 `deploy-middleware-plus`（Docker / 二进制两条路线）、中间件 API、本地自检三篇，全部部署指南重写为可照抄执行的风格

### 🐛 修复

- **畸形 URL 可打挂中间件**：转发口对 `GET /v1/foo` 这类少于三段的路径取 `slug[1]` 越界 panic，Fiber 默认不 recover，一条请求就能让进程退出（反代侧表现为 502）。middleware-plus 与 middleware-go 同源同 bug，均已补长度守卫并挂 `recover` 兜底（panic 只回 500 不再带走进程）

## [v4.3.3] - 2026-11-28

### 🛠 修复

- **SSL 检测结果渲染崩溃**：v4.3.2 改造时 `ssl.vue` 的 import 漏掉 `extractHost`，而「证书有效 / 不支持 IPv6」结论块仍有 12 处调用，检测完成后抛 `TypeError: extractHost is not a function`，结论区无法展示

## [v4.3.2] - 2026-11-16

> 拨测目标不再被截断：detail / ssl / speed 按用户输入的完整 URL（含路径与查询串）探测；whois / dns / dnssec 支持中文域名。

### 🛠 修复

- **拨测目标丢弃路径与查询串**：detail / ssl / speed 之前用 `extractHost` 只取 host，`https://example.com/bigfile.zip` 实际测的是首页，带 `?status=500` 这类参数的目标也失效。新增 `extractTarget`（只剥协议前缀）与 `encodeTargetPath`（目标整体编码进路径段，`?` 叠两层编码穿过框架的查询串切分）
- **中间件转发破坏目标查询串**：h3 按字面 `?` 切分查询串，带查询串的目标经兜底转发必然拼坏。中间件改为循环解码（≤3 层）还原目标、按最小编码（`%` / `?` / `#`）拼回下游
- **fiber 节点不解码路径参数**：带查询串目标到达节点后 `%3F` 不还原，查询串到不了真实目标。`normalizeURL` 补 `url.PathUnescape`
- **中文域名查询失败**：whois / dns / dnssec 只认 ASCII 域名，`中文.com` 原文发送必然查不到。入口统一 `toPunycode()`（`x/net/idna` Lookup profile，与浏览器地址栏一致），fiber 版 dns / dnssec handler 同步补参数解码

### ⚠️ 行为变化

- 拨测目标保留路径与查询串，测速与网站检测结论与输入一致
- tcping / ipv6tcping 不变：TCP 探测目标只有 host:port 语义
- 未升级的旧节点上，带查询串的目标仍不生效（控制参数不受影响），需节点升级后恢复

## [v4.3.1] - 2026-11-01

### 🛠 修复

- **resolveASN 优先级调整**：改回 `maxmind_asn` 打头（whois 段的 AS 以 GeoLite2-ASN 为各家共认基准），`lemondb_asn` 退居未命中补位，链路为 maxmind_asn → lemondb_asn → dbip_asn → ip2location_asn

## [v4.3.0] - 2026-11-01

> 接入自家 LemonDB 全球库（定位 + ASN 双源）、归属地可视化地图、GeoCN 镜像链修复。

### ✨ 新功能

- **接入 LemonDB 作为定位与 ASN 源**：`/v1/location` 与 `/v1/asn` 全链路新增 `lemondb` / `lemondb_asn` 输出。LemonDB（nomdn/LemonDB 月度构建）为全球打底 + 中国省市县高精度层：中国段含省/市/区县 + 运营商 + 网络类型 + GB/T 2260 区划码，v6 部分段可到区县；坐标全库统一 WGS-84，`coord_system` 字段透传
- **ASN 解析优先级重排**：`resolveASN` 改为 lemondb_asn → maxmind_asn → dbip_asn → ip2location_asn（补齐未命中兜底），whois 段与 ws 同步
- **LemonDB 自动下载**：`PullDatabase` 新增 `LEMON-LOCATION.mmdb` / `LEMON-ASN.mmdb` 任务，走 ghproxy 镜像链；启动即拉 + 每日 ETag 条件请求，节点中断后恢复可在一天内追平
- **归属地地图**：location 页新增地图（高德瓦片直连 + Leaflet + 免 key），多源打点直观对比各库定位差异与离散度；坐标按源静态标记或 `coord_system` 动态判断（LemonDB），经 `wgs84ToGcj02` 统一转 GCJ-02 与底图对齐
- **地图数据源补充**：DB-IP City、GeoCN（含区划政府驻地坐标打点）
- **ASN 页节点池**：改为「双栈 ∩ IPLocationAPI」节点交集，只展示两个接口都通的节点
- **前端 LemonDB 展示**：location 表格首行 + asn 页 LemonDB ASN 行；locate.md 补字段说明

### 🛠 修复

- **GeoCN 行政区划下载单点依赖**：jsdelivr 被墙时数据永久缺失，补镜像列表兜底
- **地图最大缩放瓦片空白**：高德栅格瓦片原生上限约 17 级，声明 `maxNativeZoom=17` 后更高缩放自动放大 17 级瓦片（轻度模糊但不再空白）
- **MaxMind/DB-IP 地图打点无效**：字段名与实际 JSON 不符（小写 `latitude`/`longitude`），修正后打点恢复
- 节点池恢复西安电信节点（cn-xian）

### ⚠️ 行为变化

- `/v1/location` 输出新增 `lemondb` 键（全源之首）；`/v1/asn` 与 ws 的 asn 分支新增 `lemondb_asn`
- ASN whois 段的解析库优先级变化（见上），lemondb 未命中的 IP 会依次落到 maxmind / dbip
- ipdb 目录新增约 70MB 的 LemonDB 两库磁盘占用（首次启动后台自动拉取，不阻塞服务）

## [v4.2.0] - 2026-10-25

> DNSSEC 从不可用变为可用、请求级解析能力同步 EO 特供、全站文档图灯箱、SEO 与部署链路整体升级。

### ✨ 新功能

- **DNSSEC 验证重写**：默认解析器内置境外 DO 友好列表（1.1.1.1 / 8.8.8.8 等，IPv4/IPv6 双栈 14 地址）；新增 DNSKEY 自验签（TLD 与无 A 记录域名可验）；DS 与 A 并行查询；解析器不支持 DNSSEC 时给出配置提示
- **SSL 检查新增 SAN 字段**：返回证书全部主体别名（DNS + IP）
- **IndexNow 接入**：key 静态文件 + 提交端点（GET 全量 / POST 增量）+ 部署后自动向 Bing/Yandex 提交 sitemap
- **文档图灯箱**：全站文档图片点击放大（el-image-viewer），支持多图切换、滚轮缩放、旋转、Esc 关闭、路由切换自动关闭
- **高级选项输入规整**：DNS 服务器填纯域名自动补全为 `https://域名/dns-query`，缺 scheme/路径/端口的写法自动补齐
- **EO 特供获得请求级解析**：`dns=` / `dns4=` / `dns6=` / `resolve=` 全套参数与主线对齐，DialContext DNS 接管 + SSRF 预检同源
- **ipdb 后台初始化**：首次启动不再被 450MB 下载阻塞，服务降级运行、库就绪一个上线一个
- **DNSSEC 原理文档**：/dnssec 页新增原理介绍、验证链图（OpenAI 风）与字段说明

### 🛠 修复

- **DNSSEC「一直用不了」**：国内公共解析器带 DO 位也不返回 RRSIG（根因，实测 6 家）；TLD/无 A 记录域没有验签路径；DS 只在失败路径查询——三项全修
- **构建 EBUSY 静默失败**：运行中的服务锁住 `.output` 导致产物不更新，`.gitignore` 同步补齐 agent 工具目录
- **内置中间件**：h3 不解码路径 `%2F`，带协议头的拨测目标经兜底转发必然拼坏——已与 fiber 语义对齐
- **/ipv6 空壳页**：改为服务端 301（消除无 h1/无 title 的低质量页）
- **sitemap**：全站显式枚举 + 权重标注
- whois 摘除自定义解析后回归系统解析器；EO 同步

### ⚡ 优化（ipdb）

- 条件下载（ETag/Last-Modified）：日更不再全量重拉 450MB
- 单文件下载超时 60s → 10 分钟（大文件慢链路不再必然失败）
- bilibili 并行查询 + 负缓存 + singleflight（/v1/location 首查 292ms → 复查 1.7ms）
- 数据库加载器原子换指针：日更重载零服务真空窗

### ⚠️ 行为变化

- `/v1/whois` 不再接受 `dns=` 参数（静默忽略）
- `/ipv6` 改为服务端 301 到 `/location`
- DNSSEC 默认走境外解析器：网络屏蔽/劫持这些 UDP 53 时需配置 `dnssec-server`
- 部署/构建前需停掉 3000/4000 端口的服务进程（EBUSY 会静默失败，本次已验证此坑）
