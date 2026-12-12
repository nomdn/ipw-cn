# Changelog

本文件记录面向用户/运维的版本变更。格式参照 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本（SemVer）。

## [v4.9.0] - 2026-12-12

> 控制台节点列表支持拖拽调整节点池顺序；前端节点池改为运行时拉取，不再写死在配置里。

### ✨ 新功能

- **节点列表拖拽排序**：`middleware-plus` 节点列表页可拖动行调整节点池顺序，顺序落库后决定 `/nodes` 返回、配置导出的数组排列，以及前端各页面的默认节点与失败切换顺序。老库启动自动补列，升级前后顺序不变；新增节点排到池尾，编辑已有节点不改位置
- **前端节点池运行时拉取**：`frontend-ssr` 新增 `NodeListAPI`，SSR 阶段并发请求中间件的 `/nodes` 并全局共享，未配置或拉取失败回退 `config`，节点池有变动不必重新部署前端

### 🐛 修复

- **`/nodes` 被控制台页面路由吞掉**：控制台前端路由挂在 `/nodes/` 下（`/nodes/list`、`/nodes/config` 等），容器 nginx 原来的前缀 `location /nodes` 会把这些页面请求一起转发给后端，直接打开或刷新会 404。已改为精确匹配 `location = /nodes`（含 `/nodes/`）
- **本地开发拿不到 `/nodes`**：Vite 开发代理漏了这条路径，请求落到 SPA fallback 返回 `index.html`，已补正则代理且只匹配 `/nodes` 本身

### ✅ 测试

- Docker 冒烟测试新增断言：`/nodes/list` 必须返回控制台 HTML，防止代理范围再次变宽

## [v4.8.1] - 2026-12-12

> 修好 middleware-plus 容器里 `/nodes` 被控制台页面吞掉的问题。

### 🐛 修复

- **middleware-plus `/nodes` 返回控制台页面**：容器内置 nginx 没给 `/nodes` 配转发，请求掉进 SPA fallback 拿到 `index.html`，前端拉不到节点池。已补 `location /nodes` 转发到中间件 8091 端口

### ✅ 测试

- Docker 冒烟测试新增 `/nodes` 必须返回节点池 JSON 的断言，防止再漏

## [v4.8.0] - 2026-12-12

> 中间件对外提供节点池列表，前端可运行时拉取不再写死；arm/v7 镜像构建问题一并修掉。

### ✨ 新功能

- **中间件节点列表接口**：`middleware-go` 与 `middleware-plus` 新增 `GET /nodes`，返回当前实际在用的节点池，格式与前端 `config/index.ts` 的节点池配置一致（三栈拨测节点 + IP 归属节点）。只读内存池、无鉴权，不输出任何 api-key / ws-key；空池返回空数组，供前端运行时拉取替代写死的配置

### 🐛 修复

- **middleware-plus arm/v7 镜像构建失败**：裁剪镜像运行阶段执行 `apk` / `adduser` 报 `exec format error`。证书、非 root 用户与家目录改在构建机原生平台准备好再拷入，运行阶段不再执行目标架构指令；二进制仍交叉编译，镜像行为不变

### 📝 文档

- 中间件 API 文档补 `GET /nodes` 的返回结构、字段含义与两版限流差异；README 预览站点改为 `nipw.cn`，精简重复的安装与项目结构说明

## [v4.7.0] - 2026-12-09

> 控制台可以选节点批量下发拨测；手机能用了；whois 与上报开关各自补上一块短板。

### ✨ 新功能

- **批量下发拨测**：控制台「拨测 → 下发拨测」可选中多个节点（缺省全部）下发同一个任务，结果按节点并排对比。有 HTTP 地址的节点先对根路径发一次 HEAD 探活，非 5xx 才真正下发；纯 WS 节点没有地址可探，直接经 WS 下发。探活失败的节点不出结果卡
- **结果按类型渲染**：节点返回体解析成结构化字段（双栈 RTT、DNS 记录、whois 注册信息、多源归属地等）后再展示，不再是原始 JSON 文本；非 JSON 或超长结果退回文本预览
- **查询型拨测走故障转移**：whois / location / asn 查的是同一份数据，按节点顺序串行尝试、首个成功即止，只回一张卡；tcping / speed / detail / ssl / dns / dnssec 仍是各节点并发、逐条对比
- **上报总开关**：节点可用 `report-enabled` 一键停掉统计与拨测明细上报，HTTP 与 WS 两条通道同时生效，入口也不再计数（热生效，无需重启）
- **控制台移动端适配**：窄屏下两级侧栏收成吸顶条 + 抽屉，各页留白与标题字号随断点收放，控制行可换行，长文本下拉框改为省略号

### 🐛 修复

- **whois 带 `www.` 查不到**：入口先清洗成可注册域名（eTLD+1）再查，`www.example.com`、子域、带协议与路径的输入都能出结果，同一域名多次查询共用一份缓存，不再为同一个域名各查一次注册局
- **WS 节点来源显示成回环**：控制台「待接入节点」的来源地址改为按 `X-Real-IP` / `X-Forwarded-For` 取真实客户端 IP，镜像内 nginx 与部署示例同步补上这两个头；`TRUSTED_PROXIES` 留空时默认只对回环与私网来源采信

### 📝 文档

- 新增批量下发拨测接口说明，补 whois 清洗口径、report-enabled、`/ws` 反向代理头

### 🔧 构建/CI

- **arm/v7 镜像构建偶发失败**：构建机不保证能执行 32 位 ARM 用户态指令，`middleware-go` 镜像运行阶段的 `apk` / `adduser` 会报 `exec format error`。这些准备工作（证书、非 root 用户、家目录）改到构建机原生平台上完成再拷进镜像，运行阶段不再执行目标架构指令；二进制仍交叉编译，镜像行为不变

## [v4.6.0] - 2026-11-29

> HTTP 拨测可看原始跳转响应；控制台补齐节点凭据删除与自更新；资产域配置更稳。

### ✨ 新功能

- **HTTP 拨测跳过重定向**：DETAIL / SSL / SPEED 的高级选项新增「跳过重定向」开关。勾选后返回目标原始 3xx 响应（含 Location），不再自动跟到终点，方便排查跳转链；默认行为不变。通过 `noredirect=1` 请求级控制，同一链接带不带该参数各自独立、不串缓存
- **控制台删除节点凭据**：设置页支持删除已保存的节点凭据，关联的连接统计与托管配置一并清理
- **控制台自更新**：设置页支持控制台自身在线更新，并修复 OTA 压缩包资产匹配

### 🔧 构建/配置

- **静态资产加速域**：`assetOrigin` 配置统一去掉尾部斜杠，避免拼接出双斜杠 URL 导致 CDN 缓存 miss 或 404；留空回退同源直连时不再输出空 `href` 的 preconnect 标签
- **控制台图标**：favicon 换成黑色 IPW 标

## [v4.5.2] - 2026-11-29

> 一批安全与稳定性修复，外加节点池调整。**建议所有部署（节点、middleware、控制台、前端）升级。**

### 🐛 修复

- **控制台 OTA 自更新失效**：下发产物名和 User-Agent 还在用 middleware-go 的，导致 middleware-plus 自己升不上去。已改为用自身产物名
- **登录接口加失败锁定**：`/admin/login` 按「IP + 用户名」限制连续失败次数，挡暴力破解（该接口原本不走通用限流）
- **SQLite 并发能力**：文件库开启 WAL + busy_timeout 并允许小连接池，不再把所有访问排成一条队
- **控制台内存与查询**：内存统计/探测数据定期清理，仪表盘快照短时缓存（多人同时看不再各扫一遍全量数据）；节点查询改走内存池，不再每次转发都查库；节点被改名/删除后清理残留记录
- **middleware-go WS 拨测**：对端连接被替换、闲置淘汰或断开时，在途拨测立即失败返回，不再干等超时；节点没配 ws-key 时启动明确告警
- **节点未设置上报 token 时告警**：启动日志提示，避免静默跑着却没人发现
- **DNS 并发数据竞争**：配置热更新与 DNS 查询并发访问服务器列表时加读写锁，消除 data race
- **前端 SSR 代理**：未知 apiType 现在返回 400（原先隐式 200 会让客户端故障转移失效）；移除热路径里打印部分 API key 的调试日志
- **归属地页地图泄漏**：SPA 导航离开时销毁 Leaflet 地图实例，不再残留监听器
- **HTML 压缩阻塞事件循环**：SSR 响应的 brotli/gzip 改用异步实现，不再每次都卡住 Node 主线程

### 🔧 构建/配置

- **节点池**：IPv4 池接入湖南移动 WS 节点，移出仅 v6 的四川与双栈的江苏；上海奉贤移动节点 ID 更新为 `74e2115a-d411-4303-9f23-bc9a7ef92782`

## [v4.5.1] - 2026-11-29

> 补完 v4.5.0 遗留的一处编辑弹窗问题，同时修好 CI 校验并补齐历史发布记录。

### 🐛 修复

- **编辑节点时标识没回填**：打开编辑弹窗后节点标识输入框是空的且不可改，保存时被「节点标识必填」拦住。现在打开即显示真实标识，可直接保存

### 📝 文档

- **CHANGELOG 补齐全部历史版本**：从只有 v4.2.0 起的 8 个版本扩展到全部 43 个 tag，每个版本按面向用户的说法重写

### 🔧 构建/CI

- **frontend-ssr 工作流校验失败**：`if` 表达式里直接引用了 `secrets`（GitHub Actions 不允许），导致 workflow 文件报 `Unrecognized named-value: 'secrets'`。改为在 shell 里判空，key 没配就跳过 IndexNow 提交

## [v4.5.0] - 2026-11-29

> 控制台节点凭据可改；配置页徽标与长标识弹窗两处问题一并修掉。

### ✨ 新功能

- **节点凭据可编辑**：「接入凭据」页每行新增「编辑」入口，名称、上报方式、协议栈、归属地与 API Token / WS Key 都能改。凭据回显后直接修改，留空保存即清空；节点标识保持不变

### 🐛 修复

- **配置页徽标与状态矛盾**：节点 WS 掉线后配置读取失败，页头仍显示上一次成功时的「WS 长连接 / 版本号」。失败时改为从运维概览拉取实时状态校正徽标
- **长节点标识撑破弹窗**：接入节点时标识过长会把弹窗和待接入下拉撑出屏幕。下拉改为截断显示，弹窗限高、表单区独立滚动

## [v4.4.1] - 2026-11-29

> 修复 Docker 镜像两个启动/接入问题，CI 加镜像冒烟测试。**建议所有容器部署用户升级。**

### 🐛 修复

- **镜像无法启动**：内置 nginx 用了 `location ~` 正则匹配，但裁剪编译没有 PCRE，容器起来即报 `using regex ... requires PCRE library` 退出。改为前缀 location
- **节点无法从控制台端口接入**：节点 WS 通道 `/ws` 未被 nginx 转发，握手拿到的是前端页面。已补 `location /ws → 8092`，节点 `ws-url` 填 `ws://服务器IP:8080/ws`

### 🔧 构建/CI

- docker.yml 在 amd64 构建后起容器做冒烟测试（控制台 HTML、`/setup/status` JSON、`/v1` 畸形路径 400、`/remote-config` 404、`/ws` 非 HTML）

## [v4.4.0] - 2026-11-28

> 新增控制台 middleware-plus：凭据、节点池、节点配置与升级全部可视化。Docker 镜像自带前端和反代，部署完打开就能用。

### ✨ 新功能

- **控制台（middleware-plus）**：可视化管理接入凭据与节点池、拨测仪表盘；节点配置支持单节点读写 `setting.json` 与批量下发（WS 长连接优先、HTTP 管理面兜底）；远端配置由控制台托管（脱敏落库、轮换 token、随下发注入 `remote-config-url`）；节点升级支持批量 OTA、批量重启与版本 / 在线时长 / 掉线次数观测，结果以节点重连上报为准
- **节点池一键导出**：把登记的节点（含明文 api-keys / ws-keys）导出为 middleware-go `setting.json` 片段，批量模式可按勾选节点导出
- **节点重启能力**：节点侧新增 WS `type=restart` 与 `POST /v1/restart`，`/info` 与注册报文带上报版本、进程启动时刻与运行秒数
- **构建目标**：打 `v*` 标签后 Release 附带 `middleware-plus-<系统>-<架构>` 压缩包（二进制 + 前端 + 配置示例，覆盖 linux / windows / darwin / freebsd）；Docker 镜像 `ghcr.io/nomdn/ipw-cn/lemon-ipw-middleware-plus`（amd64 / arm64 / armv7）自带控制台前端与源码编译的轻量 nginx，对外单端口
- **部署文档**：新增 `deploy-middleware-plus`（Docker / 二进制两条路线）、中间件 API、本地自检三篇，部署指南改为可照抄执行的步骤

### 🐛 修复

- **畸形 URL 可打挂中间件**：转发口对 `GET /v1/foo` 这类少于三段的路径取 `slug[1]` 越界 panic，Fiber 默认不 recover，一条请求就能让进程退出。middleware-plus 与 middleware-go 同源同 bug，均已补长度守卫并挂 `recover` 兜底（panic 只回 500）

## [v4.3.3] - 2026-11-28

### 🐛 修复

- **SSL 检测结果渲染崩溃**：v4.3.2 改造时 `ssl.vue` 的 import 漏掉 `extractHost`，而「证书有效 / 不支持 IPv6」结论块仍有 12 处调用，检测完成后抛 `TypeError: extractHost is not a function`，结论区无法展示

## [v4.3.2] - 2026-11-16

> 拨测目标不再被截断，whois / dns / dnssec 支持中文域名。

### ✨ 新功能

- 静态资源迁至备案加速域 `static.wsmdn.top`
- 首页正文迁至 `/ip-query`，新增移动与联通 IPv6 教程
- SEO 整改与 IPv6 检测词族建设

### 🐛 修复

- **拨测目标丢弃路径与查询串**：detail / ssl / speed 之前用 `extractHost` 只取 host，`https://example.com/bigfile.zip` 实际测的是首页。新增 `extractTarget`（只剥协议前缀）与 `encodeTargetPath`（目标整体编码进路径段）
- **中间件转发破坏目标查询串**：h3 按字面 `?` 切分查询串。中间件改为循环解码（≤3 层）还原目标、按最小编码（`%` / `?` / `#`）拼回下游
- **fiber 节点不解码路径参数**：带查询串目标到达节点后 `%3F` 不还原。`normalizeURL` 补 `url.PathUnescape`
- **中文域名查询失败**：whois / dns / dnssec 入口统一 `toPunycode()`（`x/net/idna` Lookup profile），fiber 版 dns / dnssec handler 同步补参数解码
- 裸 `/ipv6` 重定向目标回退为 `/location`

### 🔧 构建/CI

- IndexNow key 全走环境变量，仓库不再保存任何 key

## [v4.3.1] - 2026-11-01

### 🐛 修复

- **resolveASN 优先级调整**：改回 `maxmind_asn` 打头（whois 段的 AS 以 GeoLite2-ASN 为基准），`lemondb_asn` 退居未命中补位，链路为 maxmind_asn → lemondb_asn → dbip_asn → ip2location_asn

## [v4.3.0] - 2026-11-01

> 接入自家 LemonDB 全球库（定位 + ASN 双源）、归属地可视化地图、GeoCN 镜像链修复。

### ✨ 新功能

- **接入 LemonDB 作为定位与 ASN 源**：`/v1/location` 与 `/v1/asn` 全链路新增 `lemondb` / `lemondb_asn`。LemonDB（nomdn/LemonDB 月度构建）为全球打底 + 中国省市县高精度层：中国段含省/市/区县、运营商、网络类型与 GB/T 2260 区划码；坐标统一 WGS-84，`coord_system` 字段透传
- **LemonDB 自动下载**：启动即拉 + 每日 ETag 条件请求，中断后恢复可在一天内追平
- **归属地地图**：location 页新增地图（高德瓦片直连 + Leaflet + 免 key），多源打点，坐标按源静态标记或 `coord_system` 动态判断，经 `wgs84ToGcj02` 统一转 GCJ-02 与底图对齐
- **地图数据源补充**：DB-IP City、GeoCN（含区划政府驻地坐标打点）
- **ASN 页节点池**：改为「双栈 ∩ IPLocationAPI」节点交集
- 恢复西安电信节点（cn-xian）

### 🐛 修复

- **GeoCN 行政区划下载单点依赖**：jsdelivr 被墙时数据永久缺失，补镜像列表兜底
- **地图最大缩放瓦片空白**：高德栅格瓦片原生上限约 17 级，声明 `maxNativeZoom=17` 后更高缩放自动放大 17 级瓦片
- **MaxMind/DB-IP 地图打点无效**：字段名与实际 JSON 不符（小写 `latitude`/`longitude`），修正后打点恢复

### ⚠️ 行为变化

- `/v1/location` 输出新增 `lemondb` 键（全源之首）；`/v1/asn` 与 ws 的 asn 分支新增 `lemondb_asn`
- ASN whois 段的解析库优先级改为 lemondb 打头，未命中依次落到 maxmind / dbip / ip2location
- ipdb 目录新增约 70MB 的 LemonDB 两库磁盘占用（首次启动后台自动拉取，不阻塞服务）

## [v4.2.0] - 2026-10-25

> DNSSEC 从不可用变为可用、请求级解析能力同步 EO 特供、全站文档图灯箱、SEO 与部署链路整体升级。

### ✨ 新功能

- **DNSSEC 验证重写**：默认解析器内置境外 DO 友好列表（1.1.1.1 / 8.8.8.8 等，IPv4/IPv6 双栈 14 地址）；新增 DNSKEY 自验签（TLD 与无 A 记录域名可验）；DS 与 A 并行查询；解析器不支持 DNSSEC 时给出配置提示
- **SSL 检查新增 SAN 字段**：返回证书全部主体别名（DNS + IP）
- **IndexNow 接入**：key 静态文件 + 提交端点（GET 全量 / POST 增量）+ 部署后自动向 Bing/Yandex 提交 sitemap
- **文档图灯箱**：全站文档图片点击放大，支持多图切换、滚轮缩放、旋转、Esc 关闭、路由切换自动关闭
- **高级选项输入规整**：DNS 服务器填纯域名自动补全为 `https://域名/dns-query`，缺 scheme/路径/端口的写法自动补齐
- **EO 特供获得请求级解析**：`dns=` / `dns4=` / `dns6=` / `resolve=` 全套参数与主线对齐，DialContext DNS 接管 + SSRF 预检同源
- **ipdb 后台初始化**：首次启动不再被 450MB 下载阻塞，服务降级运行、库就绪一个上线一个
- **DNSSEC 原理文档**：/dnssec 页新增原理介绍、验证链图与字段说明

### 🐛 修复

- **DNSSEC「一直用不了」**：国内公共解析器带 DO 位也不返回 RRSIG（实测 6 家）；TLD/无 A 记录域没有验签路径；DS 只在失败路径查询——三项全修
- **构建 EBUSY 静默失败**：运行中的服务锁住 `.output` 导致产物不更新，`.gitignore` 同步补齐 agent 工具目录
- **内置中间件**：h3 不解码路径 `%2F`，带协议头的拨测目标经兜底转发必然拼坏——已与 fiber 语义对齐
- **/ipv6 空壳页**：改为服务端 301
- **sitemap**：全站显式枚举 + 权重标注
- whois 摘除自定义解析后回归系统解析器；EO 同步

### ⚡ 性能（ipdb）

- 条件下载（ETag/Last-Modified）：日更不再全量重拉 450MB
- 单文件下载超时 60s → 10 分钟
- bilibili 并行查询 + 负缓存 + singleflight（/v1/location 首查 292ms → 复查 1.7ms）
- 数据库加载器原子换指针：日更重载零服务真空窗

### ⚠️ 行为变化

- `/v1/whois` 不再接受 `dns=` 参数（静默忽略）
- `/ipv6` 改为服务端 301 到 `/location`
- DNSSEC 默认走境外解析器：网络屏蔽/劫持这些 UDP 53 时需配置 `dnssec-server`
- 部署/构建前需停掉 3000/4000 端口的服务进程（EBUSY 会静默失败）

## [v4.1.0] - 2026-10-17

### ✨ 新功能

- **拨测支持请求级 DNS 与强制解析**，前后端与中间件全链路透传

### 🐛 修复

- ASN 页的 `geolite2_asn` / `ip2location_asn` 值补上 `AS` 前缀

## [v4.0.2] - 2026-10-05

### ✨ 新功能

- frontend-svelte（SvelteKit 3）接管 ipw-cn Worker；该目录在本版内移除

### 🐛 修复

- **ASN WHOIS 支持多 RIR 解析**，补 ASN 库兜底与缓存键归一化
- 移动端两个 IP 块间的大空隙：min-height 只留给 IPv6 行，IP 行 margin 归零

### ⚡ 性能

- modulepreload 降级 + 探测提前 + 关 appManifest + 链接色达标，LH desktop 100
- 修文档页移动端 500，LH 升至 95/86/93；主题色改 `#299764`

### 🔧 其他

- 撤回文档内容图片宽高注入；前端还原原版 Element Plus 观感，图标改用本地 EP 图标

## [v4.0.1] - 2026-10-03

### ✨ 新功能

- 首屏性能与可访问性打磨，缓存控制交 CDN 侧
- 构建和发布流程支持并行构建与版本元数据计算

### ♻️ 重构

- 配置字面量归一成一张表，布尔与字符串彻底等价
- 四个开关统一字面值口径，新增 `access-log` 热开关

## [v4.0.0] - 2026-10-01

### ✨ 新功能

- **非 root 安装**：install.sh 询问是否降级，contribute.sh 静默降级
- **贡献节点脚本**：安装脚本支持配置 IP 数据库和中间件地址

### 🐛 修复

- ASN 页去掉重复的 AS 前缀，后端返回值已自带
- systemd 单元里路径不再加引号，并拦截含空格的安装目录

### ♻️ 重构

- 迁移到 Fiber v3、收敛配置读取，修拨测内存放大并重定缓存 TTL

## [v3.7.0] - 2026-09-25

### ✨ 新功能

- 文档导航收敛到单一组件 + 窄屏抽屉承载；首屏性能与可访问性打磨
- 拆分 `GET /info`，健康检查只回存活

### 🐛 修复

- 下线三个节点；修复 DNS 结果表列溢出；根页 IP 查询改并行
- 同步主线的 Rcode 透出与服务器地址格式校验
- 补注册局 referral 追踪，修复 .top 等域名查询超时
- 撤除 DoH 私网拦截，补地址格式校验，负响应透出 Rcode

### 📝 文档

- 域名自有化，补四篇 API 文档与 9 张配图

## [v3.6.3] - 2026-09-19

### 🐛 修复

- 下载落盘后显式补执行位，修复 preflight 阶段 permission denied

## [v3.6.2] - 2026-09-19

### 🐛 修复

- `nodeIsProbeType` 白名单补齐 location，与中心侧对齐

## [v3.6.1] - 2026-09-19

### ✨ 新功能

- DNS 留空即自动探测 / WS 预设指向收集中心 / 注册 key 自动生成

### 🐛 修复

- WS 已知帧（report / config_result / ota_result）显式丢弃，不再落 default 刷日志

### 🔧 其他

- 补百度站点验证 meta；清空 ICP 与公安备案配置并更新 siteUrl

## [v3.6.0] - 2026-09-13

### ✨ 新功能

- **节点远程运维能力落地**：运行时配置 / 能力协商 / OTA 下发 + EO 上报通道

## [v3.5.0] - 2026-09-06

### ♻️ 重构

- 上报归属收敛——节点为唯一记录者，废除前端转发双算协议

## [v3.4.0] - 2026-08-29

### ✨ 新功能

- 对接数据上报收集中心

### 🐛 修复

- 非 OTA 节点启动即退出

## [v3.3.1] - 2026-08-29

### 🐛 修复

- 恢复 setting.json 的 port 生效（env > setting.json > 默认 8080）

## [v3.3.0] - 2026-08-29

### ✨ 新功能

- **OTA 优雅交接与中间件自更新**，多架构镜像；节点 id 支持自定义（默认生成 UUID）
- 新增 OTA 自更新开关（`node-ota` / `NODE_OTA`）；major 版本变化不自动更新

### ♻️ 重构

- 下载临时文件使用远端资产名

## [v3.2.0] - 2026-08-28

### ✨ 新功能

- DNS / DNSSEC 服务器留空时自动探测系统 DNS 兜底
- IP2Location 行右侧列显示 ASN 组织信息
- 装载 IP2Location LITE ASN 与 DB11 数据库
- 增加网站不支持 IPv4 的检测结论分支

### 🐛 修复

- 修正 ip2region 管道串解析错位
- 移除重复的节点配置并调整节点顺序

### ♻️ 重构

- ipv6.vue 只保留跳转 /location，其余删除

### 📝 文档

- 修正 IP 数据库下载体积 200MB → 450MB；补 DNS 自动探测兜底说明

### 🔧 其他

- location 页 IP2Location 行去掉邮编与时区展示

## [v3.1.0] - 2026-08-27

### ♻️ 重构

- 项目结构重组：Go 后端迁入 `src/`，serverless 迁入 `serverless/`

### 📝 文档

- 更新 README 项目结构说明

## [v3.0.0] - 2026-08-26

### ✨ 新功能

- 更新中间件和节点配置

### ♻️ 重构

- 配置键统一 kebab-case、ip2region 返回 JSON、WS 多活

## [v2.1.0] - 2026-08-24

### ✨ 新功能

- CURL 查询 IP 接口

### 📝 文档

- 说明可同时连接多个中间件地址；补社区 IPW 版本链接，修正 README 链接格式

## [v2.0.0] - 2026-08-23

### ♻️ 重构

- 拆分 `apiKeys` / `wsKeys` 为独立鉴权表
- 配置大重构——节点池统一结构（APIBaseURL 三栈 + IPLocationAPI 纯数组）

### 🐛 修复

- 统一配置文件中的 `access_token` 为 `access-token`
- 修复 ipdb 配置为字符串类型的问题，补 `node-key`

### 📝 文档

- 安装脚本管道执行警告、统一 GitHub alert 语法、更新 README 安装命令与链接

### 🔧 其他

- 删除不再使用的 setting.json

## [v1.2.1] - 2026-08-22

### 🐛 修复

- WS 通道转发响应缺 Content-Type（text/plain → application/json）
- 补全 SINGLE_STACK；修正一键安装脚本；移除误上传的测试配置

### 📝 文档

- 清理 README 的过时内容

## [v1.2.0] - 2026-08-21

### ✨ 新功能

- 一键安装脚本：install.sh 交互式部署 + systemd；快速开始只保留交互式部署

### ♻️ 重构

- WS 配置去 IPW 前缀、删除 command 指令、注册被拒 30s 重试

## [v1.1.0] - 2026-08-20

### ✨ 新功能

- WS 通道、探针函数抽取 webtest、统一 viper 配置、DNS 主从 failover
- 文档站新增简介/部署方案页与 favicon；中间件不再透传 Origin

## [v1.0.0] - 2026-08-18

### ✨ 新功能

- 文档站初始化、远端配置、DNS 双通道、Release 配置文件附件

### 🐛 修复

- 关闭 nuxt-security 静态页安全头写入 `_headers`，修复 Cloudflare 部署超长行错误

## [v1.0.0-rc9.1] - 2026-08-14

### ✨ 新功能

- 独立转发中间件支持 Docker 部署、环境变量、CORS

### 🐛 修复

- 修复节点重试和 middleware 重试竞态；修复 ACTION 部署覆盖 ENV

## [v1.0.0-rc9] - 2026-08-14

### ✨ 新功能

- 添加独立转发中间件，支持多节点候选重试与配置覆盖

### 🐛 修复

- 更新模块路径为正确的 GitHub 地址；注释掉本地中间件地址以避免冲突
- 优化参数类型定义，确保后端 ID 和 API 类型正确
- zstd decoder 保持打开直到关闭

### 🔧 其他

- 删除 zstd 测试文件；优化生成截图时的提示

## [v1.0.0-rc8] - 2026-08-13

### ✨ 新功能

- 新增 middleware-go 中间件、外部中间件候选重试与响应式折叠菜单
- 添加 `NITRO_PRESET` 环境变量以支持 Cloudflare Workers 部署

### 🐛 修复

- 移除不必要的 cloudflare-module 预设；修复 Umami 两次请求与移动端样式

## [v1.0.0-rc7.1] - 2026-08-10

### ✨ 新功能

- 增强错误处理和调试信息；多个页面支持可选错误属性
- 更新样式和文档链接；优化 IPv6 提示逻辑；清理 API 密钥配置

## [v1.0.0-rc7] - 2026-08-09

### ✨ 新功能

- 重构路由中间件，ASN / DNSSEC / SSRF 接入；UDPing / Whois / DNSSEC 与前端路由、缓存同步调整
- 新增 DNSSEC 前端中间件路由

### 🐛 修复

- 更新 .gitignore 以包含 setting.json；修复配置文件中的 DNS 服务器地址
- 修复部分图标的字体兼容性

### 📝 文档

- 添加 Contributor Covenant 行为准则

## [v1.0.0-rc6.1] - 2026-08-03

### 🐛 修复

- 修复 CORS；EdgeOne 版本实现与 main.go 保持一致

## [v1.0.0-rc6] - 2026-08-02

### ✨ 新功能

- CORS 配置
- tcping / initHTTPClient 对 IP 直连跳过 DNS 与 SSRF 防护
- 新增江苏 IPLocationAPI 节点

### 🐛 修复

- 修复 Dockerfile 构建、DBIP ASN 与 GeoCN 运营商数据
- 修复 EdgeOne 兼容版本在其他平台无法运行

## [v1.0.0-rc5] - 2026-07-30

### ✨ 新功能

- 更新前端配置及页面节点信息

### 🐛 修复

- DNS 计时测量与 TCP/HTTP 连接精度
- 单等号笔误；文档过时描述；EdgeOne serverless 在其他平台的兼容性

## [v1.0.0-rc4] - 2026-07-29

### ✨ 新功能

- 添加响应式样式，优化 IP 信息展示

### 🐛 修复

- checkSSL 取到 IPv6 而非 IPv4：统一用 ResolveARecord / ResolveAAAARecord；EdgeOne 版补 initHttpClient 调用；ResolveIP 支持 IP 地址直接返回

## [v1.0.0-rc3] - 2026-07-24

### ✨ 新功能

- 窄屏响应式样式；清理 SSRF 日志；更新 setting.json

## [v1.0.0-rc2] - 2026-07-24

### 🐛 修复

- 补 URL scheme 校验，消除 CodeQL SSRF 告警

### ♻️ 重构

- SSRF 防护抽成独立包，加中英双语注释

## [v1.0.0-rc1.1] - 2026-07-24

### 🔧 构建/CI

- 调整 Release 名称与 CodeQL 工作流；依赖升级（quic-go、x/crypto、x/net、hono）

## [v1.0.0-rc1] - 2026-07-24

> 首个公开版本：SSR 前端 + Go 后端，地址查询、拨测、归属地全部上线，支持 EdgeOne / Cloudflare Workers / Docker 部署。

### ⚠️ 破坏性变更

- 删除对 Vite Vue SPA 的支持，前端统一走 SSR

### ✨ 新功能

- **SSR 前端**：IPv4/IPv6 地址查询、TCPing、DNS 查询、网站测速、SSL 检测、IPv6 网站检测、IP 归属地页面；响应式布局与暗色模式
- **Go 后端**：ipdb 多数据源并行查询与缓存，GitHub 代理下载数据库；支持单栈机器部署
- **边缘部署**：EdgeOne 版本（DoH 解析）、Cloudflare Workers 部署配置、Dockerfile
- 公告、Umami 统计、搜索引擎索引控制与 sitemap

### 🐛 修复

- SSRF DNS rebinding；Cloudflare Workers 运行问题；目标证书失效时检查无结果；DNS 结果 Record 为 nil；测速 URL 多协议头；资源引用与工作区配置错误
- 前端工具与 CSS 去重；下线美团接口
