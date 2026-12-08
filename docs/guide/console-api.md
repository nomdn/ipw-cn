# 控制台 API 参考

控制台（middleware-plus）是带 Web 界面的全功能中间件。镜像里 nginx 对外只开一个端口（默认 `8080`），页面、管理 API、业务转发、WS 全部从这一个端口进出；二进制部署时自己用 nginx 把 `console/` 和 API 合到同一域名，路径规则一样。

本页只列**控制台独有的管理接口**（登录、向导、节点池、配置、运维、自更新等）。业务探测转发（`/v1/*`、`/middleware/*`）与节点本身的接口分别见 [中间件 API](/guide/middleware-api) 和 [节点 API](/guide/node-api)。部署步骤见 [控制台部署](/guide/deploy-middleware-plus)。

## 怎么发请求

所有请求打到控制台的对外端口，nginx 按前缀分流：

| 路径前缀 | 去哪 | 说明 |
|---|---|---|
| `/admin/*` | 内部 API（8091） | 管理接口，除登录外都要 JWT |
| `/setup/*` | 内部 API（8091） | 首次启动向导，按步骤开放 |
| `/v1/*`、`/middleware/*` | 内部 API（8091） | 业务转发，见 [中间件 API](/guide/middleware-api) |
| `/report`、`/remote-config/*` | 内部 API（8091） | 节点上报、托管配置读取 |
| `/ws` | 内部 WS（8092） | 节点接入 |
| `/admin/ws` | 内部 WS（8092） | 仪表盘实时数据 |
| 其它 | 静态页面 | 控制台前端 SPA |

两步走：先登录拿 token，后续请求带上：

```bash
# 1. 登录，拿 token（不用带 Authorization）
curl -s -X POST 'http://127.0.0.1:8080/admin/login' \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"你的密码"}'

# 2. 后续所有 /admin/* 请求都带这个头
curl -s 'http://127.0.0.1:8080/admin/nodes?hours=24' \
  -H 'Authorization: Bearer <上一步返回的 token>'
```

::: tip 查询字符串调用方案
管理接口的筛选、分页、节点定位都走 query，逐个按下面的写法放进 URL：

```bash
# hours= 时间窗（默认 24），用在 nodes / usage / probes
curl -s 'http://127.0.0.1:8080/admin/nodes?hours=24' -H 'Authorization: Bearer <token>'
# node / type / limit / offset：probes 的筛选与分页
curl -s 'http://127.0.0.1:8080/admin/probes?hours=24&node=node-a&type=whois&limit=50&offset=0' -H 'Authorization: Bearer <token>'
# nodeId= 节点定位，用在 node-config / node-ops
curl -s 'http://127.0.0.1:8080/admin/node-config?nodeId=node-a' -H 'Authorization: Bearer <token>'
```

WS 仪表盘的 `token` / `hours` / `limit` 同样走 query：`ws://127.0.0.1:8080/admin/ws?token=<JWT>&hours=1&limit=10`。这些是控制台自己的参数，与业务转发的请求级参数（`dns` / `resolve*`）不是一回事。
:::

**状态码总则**

- `401`：token 缺失、格式不对、过期或签名无效，下文各接口不再重复，统一返回：

  ```json
  {"error":"unauthorized"}
  ```
- 登录失败连续 5 次会锁 15 分钟，期间直接返回 `429`，不再校验密码。
- 管理接口和上报接口不限流；只有 `/v1/*`、`/middleware/*` 业务转发走每分钟限流（默认 120）。

**返回结果实例**

- `401` 未授权：

  ```json
  {"error":"unauthorized"}
  ```
- `429` 登录失败锁定：

  ```json
  {"error":"too many failed login attempts, try again in 900 seconds"}
  ```

## 登录与账号

登录接口公开，其余要 JWT。改账号、删节点这类操作都记操作者用户名。

```bash
curl -s -X POST 'http://127.0.0.1:8080/admin/login' \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"你的密码"}'
curl -s 'http://127.0.0.1:8080/admin/me' -H 'Authorization: Bearer <token>'
curl -s 'http://127.0.0.1:8080/admin/users' -H 'Authorization: Bearer <token>'
curl -s -X POST 'http://127.0.0.1:8080/admin/users' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"username":"ops","password":"强密码"}'
curl -s -X DELETE 'http://127.0.0.1:8080/admin/users/ops' -H 'Authorization: Bearer <token>'
```

**状态码**：`200`（登录/查询/删除）/ `201`（新建账号）/ `400`（请求体错、删自己）/ `401`（账号密码错、未授权）/ `404`（账号不存在）/ `429`（登录锁定）/ `500`（签发或数据库错）。

**返回结果实例**

- `200` 登录成功：

  ```json
  {"token":"<JWT>","tokenType":"Bearer","expiresIn":86400,"username":"admin"}
  ```

  （`expiresIn` 是秒数，默认 24 小时，可用 `JWT_TTL_HOURS` 改）
- `400` 请求体不是 JSON：

  ```json
  {"error":"invalid request body"}
  ```
- `401` 账号或密码错：

  ```json
  {"error":"invalid username or password"}
  ```
- `200` 当前用户：

  ```json
  {"username":"admin"}
  ```
- `200` 账号列表（不含密码哈希）：

  ```json
  {"users":[{"username":"admin","createdAt":1730000000000}]}
  ```
- `201` 新建账号：

  ```json
  {"ok":true,"username":"ops"}
  ```
- `200` 删除账号：

  ```json
  {"ok":true}
  ```
- `400` 删自己：

  ```json
  {"error":"cannot delete yourself"}
  ```
- `404` 账号不存在：

  ```json
  {"error":"user not found"}
  ```

## 首次启动向导

首次访问 `http://IP:8080` 会进向导，依次配数据库、建管理员、加节点、配 SMTP（可跳过）。这 7 个接口都不用 JWT，但受**步骤门禁**：当前该走哪一步，就只能调哪一步的接口，提前调后面的会被拒。配置完成后整组关闭。

```bash
# 先看当前进度
curl -s 'http://127.0.0.1:8080/setup/status'
# 每一步按 status 返回的 step 来调
curl -s -X POST 'http://127.0.0.1:8080/setup/database' \
  -H 'Content-Type: application/json' -d '{"dbType":"sqlite","dataDir":"/app/data"}'
curl -s -X POST 'http://127.0.0.1:8080/setup/admin' \
  -H 'Content-Type: application/json' -d '{"username":"admin","password":"强密码"}'
curl -s 'http://127.0.0.1:8080/setup/pending-nodes'
curl -s -X POST 'http://127.0.0.1:8080/setup/node' \
  -H 'Content-Type: application/json' \
  -d '{"id":"node-a","label":"Node A","url":"http://1.2.3.4:8080","stack":"DualStack","apiToken":"节点的access-token"}'
curl -s -X POST 'http://127.0.0.1:8080/setup/smtp' \
  -H 'Content-Type: application/json' -d '{"enabled":false}'
```

**状态码**：`200`（成功）/ `400`（请求体错、连接失败、参数不合法）/ `403`（步骤门禁没过或向导已完成）/ `500`（保存配置失败）。

**返回结果实例**

- `200` 当前进度：

  ```json
  {"needed":true,"step":"admin","dbType":"sqlite","hasAdmin":false,"hasNode":false,"hasSmtp":false,"hasConfig":true,"message":"数据库已连上，创建第一个管理员账号"}
  ```

  （`step` 取值 `database` / `admin` / `node` / `smtp` / `done`）
- `200` 建库：

  ```json
  {"ok":true,"dbType":"sqlite","version":"SQLite 3.45.0","created":false,"step":"admin"}
  ```
- `200` 建管理员：

  ```json
  {"ok":true,"step":"node"}
  ```
- `200` 待接入节点（节点自己先连上来才有）：

  ```json
  {"items":[{"nodeId":"node-a","key":"<注册token>","version":"1.2.3","capabilities":["config","ota"],"remote":"10.0.0.2:60000","firstSeen":1730000000000,"lastSeen":1730000030000,"attempts":3}],"total":1}
  ```
- `200` 加节点：

  ```json
  {"ok":true,"step":"smtp"}
  ```
- `200` 跳过 SMTP：

  ```json
  {"ok":true,"step":"done"}
  ```
- `403` 向导已完成：

  ```json
  {"error":"配置已完成，向导接口已关闭；要改配置请登录后台","code":"setup_done","step":"done"}
  ```
- `403` 这一步已过：

  ```json
  {"error":"「管理员」这一步已完成，请按向导当前步骤继续","code":"setup_step_closed","step":"node"}
  ```
- `400` 节点参数不合法：

  ```json
  {"error":"节点标识必填"}
  ```

## 节点管理

增删改查节点池。`GET /admin/nodes` 返回的是带统计的列表（成功率、延迟、状态），`GET /admin/nodes/:id` 才返回含明文 token 的完整详情。

```bash
curl -s 'http://127.0.0.1:8080/admin/nodes?hours=24' -H 'Authorization: Bearer <token>'
curl -s 'http://127.0.0.1:8080/admin/nodes/node-a' -H 'Authorization: Bearer <token>'
curl -s -X POST 'http://127.0.0.1:8080/admin/nodes' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"id":"node-a","label":"Node A","url":"http://1.2.3.4:8080","stack":"DualStack","apiToken":"xxx"}'
curl -s -X PUT 'http://127.0.0.1:8080/admin/nodes/node-a' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"label":"Node A 改名","url":"http://1.2.3.4:8080","stack":"DualStack"}'
curl -s -X DELETE 'http://127.0.0.1:8080/admin/nodes/node-a' -H 'Authorization: Bearer <token>'
```

**状态码**：`200`（查询/改/删）/ `201`（新建）/ `400`（请求体错）/ `404`（节点不存在）/ `409`（id 重复）/ `503`（数据库未配置）/ `500`（数据库错）。

**返回结果实例**

- `200` 节点列表（节选）：

  ```json
  {"hours":24,"nodes":[{"id":"node-a","label":"Node A","url":"http://1.2.3.4:8080","ws":false,"stack":"DualStack","location":false,"hasApiToken":true,"hasWsKey":false,"total":120,"up":118,"down":2,"successRate":98.3,"avgMs":42,"p95Ms":110,"lastMinute":3,"status":"online","lastSeen":1730000000000,"trend":[0,0,1,2,3,4,5,6,7,8,9,10]}]}
  ```

  （`status` 取值 `online` / `offline` / `idle`，`trend` 固定 12 个元素）
- `200` 节点详情（含明文凭据，注意保密）：

  ```json
  {"id":"node-a","label":"Node A","url":"http://1.2.3.4:8080","ws":false,"stack":"DualStack","location":false,"apiToken":"<明文>","wsKey":""}
  ```
- `201` 新建成功：

  ```json
  {"ok":true,"node":{"id":"node-a","label":"Node A","url":"http://1.2.3.4:8080","ws":false,"stack":"DualStack","location":false,"hasApiToken":true,"hasWsKey":false}}
  ```
- `200` 删除成功：

  ```json
  {"ok":true,"id":"node-a"}
  ```
- `409` id 已存在：

  ```json
  {"error":"节点标识已存在：node-a"}
  ```
- `404` 节点不存在：

  ```json
  {"error":"节点不存在：node-a"}
  ```
- `503` 数据库没配：

  ```json
  {"error":"database not configured"}
  ```

## 数据查询

用量汇总和拨测明细，仪表盘的两张图就是从这两个接口取的数。

```bash
curl -s 'http://127.0.0.1:8080/admin/usage?hours=24' -H 'Authorization: Bearer <token>'
curl -s 'http://127.0.0.1:8080/admin/probes?hours=24&node=node-a&type=whois&limit=50&offset=0' \
  -H 'Authorization: Bearer <token>'
```

**状态码**：`200`。`hours` 默认 24、范围 1–720；`limit` 默认 50、范围 1–500；超出范围会收敛到边界，不报错。

**返回结果实例**

- `200` 用量汇总：

  ```json
  {"hours":24,"bucketMinutes":15,"total":1200,"up":1180,"down":20,"successRate":98.3,"avgMs":45,"byType":[{"apiType":"whois","total":200,"up":195,"down":5,"invalid":0,"avgMs":60}],"series":[{"minute":1730000000,"total":10,"errors":1,"latencySum":450}],"statusCodes":[{"code":200,"count":1180},{"code":502,"count":20}]}
  ```

  （无数据时 `byType` / `series` / `statusCodes` 是 `[]` 不是 `null`）
- `200` 拨测明细：

  ```json
  {"hours":24,"total":1,"limit":50,"offset":0,"items":[{"nodeId":"node-a","apiType":"whois","raw":"example.com","status":200,"latencyMs":52,"body":{"ok":true},"source":"http","createdAt":"2026-12-05T10:00:00Z"}]}
  ```

## 批量下发拨测

控制台「拨测 → 下发拨测」调用此接口。页面按拨测类型给专属字段（TCPing 目标/端口/次数/发起栈、DNS 域名/记录类型、HTTP 类 URL 等），由前端拼成下面 `raw` + `query` 的契约，使用者不必手写路径。本接口文档面向直接调用 API 的场景。`nodeIds` 留空表示全部节点；有 HTTP 上游地址的节点会先对根路径发一次 `HEAD` 探活（2 秒超时），拿到非 5xx 响应才发拨测请求；纯 WS 节点没有地址可探，直接经 WS 下发，结果里记 `liveness=skipped`。WS 在线优先走 WS，否则走 HTTP `/v1/<apiType>/<raw>`。

两种编排，按拨测类型自动选择：
- **并发型**（`tcping` / `speed` / `detail` / `ssl` / `dns` / `dnssec`）：每个节点的结果都有独立意义，4 路并发下发，`items` 逐节点列出，便于横向对比。
- **故障转移型**（`whois` / `location` / `asn`）：查的是同一份数据，多节点结果等价。按 `nodeIds` 顺序串行尝试，**首个 `status<400` 即止**，只回那一张卡；全失败时 `items` 为空并在 `message` 说明原因。响应带 `failover=true`、`attempted`（实际尝试数）、`message`（谁应答/为何全失败）。

一次最多 200 个节点。整批恒返回 `200`，不把个别失败混成整体报错。探活失败（`liveness=failed`）的节点没有真正跑拨测，控制台不展示其结果卡，但仍计入汇总。

`raw` 与节点 `/v1/<apiType>/<raw>` 的路径口径一致：`dns` 要写 `a/example.com`（小写记录类型），`speed` 要写 `ipv4/https://example.com/`（首段协议栈），其余类型直接写域名/IP/URL。`whois` / `dnssec` 的 `raw` 可以直接粘 URL 或带 `www.` 的地址，节点侧会先清洗成可注册域名（见 [节点 API](/guide/node-api) 的 whois 一节），不必自己截取。

```bash
curl -s -X POST 'http://127.0.0.1:8080/admin/probes/dispatch' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeIds":["node-a","node-b"],"apiType":"tcping","raw":"qq.com","query":{"port":"443","count":"4"}}'
```

- `200` 批量结果：`{"ok":true,"total":2,"succeeded":2,"failed":0,"skipped":0,"items":[{"nodeId":"node-a","label":"A","ok":true,"channel":"ws","liveness":"ok","livenessCode":200,"livenessMs":12,"status":200,"latencyMs":31,"result":{…}}]}`
  - `result` 是解析后的结构化响应体（JSON 且 ≤128KB 时），前端按拨测类型渲染成元素；非 JSON 或超长（如 whois 原始文本）退回 `body` 文本预览（前 2KB），完整明细仍以节点上报的 `report_probes` 为准
  - `liveness`：`ok` = 探活通过；`failed` = 探活超时或返回 5xx，未发拨测；`skipped` = 节点没有 HTTP 地址（纯 WS）
- `200` 故障转移结果：`{"ok":true,"total":1,"succeeded":1,"failed":0,"failover":true,"attempted":2,"message":"第 2 个尝试的节点 节点B 应答成功（共 2 个可选）","items":[{…}]}`（全失败时 `ok:false`、`failed:1`、`items:[]`、`message` 给出最后一个错误）
- `400` 参数错误：拨测类型不在支持列表、目标为空、节点数超限

## 节点配置管理

读写节点**当前生效**的配置（内存值），比登机器改 `setting.json` 方便。配置项语义见 [配置文件](/guide/config) 的「运行时配置管理」。

```bash
curl -s 'http://127.0.0.1:8080/admin/node-config?nodeId=node-a' -H 'Authorization: Bearer <token>'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-config' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeId":"node-a","config":{"report-interval-seconds":60},"persist":true,"hub":true}'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-config/refresh' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeId":"node-a"}'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-config/batch' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeIds":["node-a","node-b"],"config":{"report-interval-seconds":60},"persist":true}'
```

**状态码**：`200`（成功）/ `400`（缺 nodeId、没有要改的键、节点数超限）/ `404`（节点不存在）/ `409`（节点没通道）/ `502`（HTTP 通道失败）/ `504`（WS 指令超时）/ `500`（其它）。批量接口即使个别节点失败，HTTP 仍是 `200`，失败体现在每条 `items[].ok=false`。

**返回结果实例**

- `200` 读取配置：

  ```json
  {"nodeId":"node-a","action":"get","channel":"ws","ok":true,"config":{"port":"8091"},"secretKeys":["access-token"],"restartRequiredKeys":["port"],"remoteProtectedKeys":["access-token"],"version":"1.2.3","capabilities":["config","ota"]}
  ```

  （凭据类键以 `***` 占位，下发配置时要剔除这些键，否则会把真值覆盖掉）
- `200` 修改配置（写回托管）：

  ```json
  {"nodeId":"node-a","action":"patch","channel":"ws","ok":true,"applied":["report-interval-seconds"],"unknown":[],"restartRequired":[],"persisted":true,"hub":{"nodeId":"node-a","token":"<token>","url":"http://host:8080/remote-config/<token>","rev":3,"updatedAt":1730000000000,"keys":["report-interval-seconds"],"stripped":[],"config":{}},"hubSkipped":""}
  ```
- `200` 刷新远端：

  ```json
  {"nodeId":"node-a","action":"refresh","channel":"http","ok":true,"source":"remote","version":"1.2.3","capabilities":["config"]}
  ```
- `200` 批量（节选）：

  ```json
  {"ok":true,"total":2,"succeeded":1,"failed":1,"items":[{"nodeId":"node-a","label":"Node A","ok":true,"applied":["report-interval-seconds"]},{"nodeId":"node-b","label":"node-b","ok":false,"error":"节点不存在：node-b"}]}
  ```
- `400` 没给要改的键：

  ```json
  {"error":"没有要修改的键"}
  ```
- `409` 节点没通道：

  ```json
  {"error":"节点既没有 WS 连接也没有上游地址，无法下发配置；请先把节点接上来"}
  ```
- `504` WS 超时：

  ```json
  {"error":"<WS 指令超时错误>"}
  ```

## 托管配置

控制台把脱敏后的配置存成一份文档，节点启动时按 token 拉取。`GET /remote-config/:token` 不用 JWT——token 本身就是凭证。

```bash
curl -s 'http://127.0.0.1:8080/admin/node-config/hosted?nodeId=node-a' \
  -H 'Authorization: Bearer <token>'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-config/hub' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeId":"node-a","rotateToken":true}'
# 节点实际拉取的地址（无 JWT）
curl -s 'http://127.0.0.1:8080/remote-config/<token>'
```

**状态码**：管理接口 `200` / `400` / `500`；公开读取 `200` / `404` / `500`。

**返回结果实例**

- `200` 托管现状：

  ```json
  {"nodeId":"node-a","exists":true,"baseUrl":"http://host:8080","configured":"","autoBase":true,"hub":{"nodeId":"node-a","token":"<token>","url":"http://host:8080/remote-config/<token>","rev":3,"updatedAt":1730000000000,"keys":["port"],"stripped":[],"config":{}}}
  ```
- `200` 还没托管：

  ```json
  {"nodeId":"node-a","exists":false,"baseUrl":"http://host:8080","configured":"","autoBase":true}
  ```
- `200` 节点拉配置（**裸配置对象，没有外层包装**；带响应头 `X-Hub-Revision: 3`、`Cache-Control: no-store`）：

  ```json
  {"port":"8091","remote-config-url":"http://host:8080/remote-config/<token>"}
  ```

  （`access-token` / `node-key` / `report-token` 三个键会被整键剔除）
- `400` 地址不合法：

  ```json
  {"error":"托管地址必须以 http:// 或 https:// 开头"}
  ```
- `404` token 不存在：

  ```json
  {"error":"not found"}
  ```

## 节点运维

下发 OTA 升级和重启任务。节点拒绝或能力不支持时 **HTTP 仍是 `200`**，失败体现在 `task.stage=failed` + `task.error`——别只看状态码判断成功。

```bash
curl -s 'http://127.0.0.1:8080/admin/node-ops?nodeId=node-a' -H 'Authorization: Bearer <token>'
curl -s 'http://127.0.0.1:8080/admin/node-ops/overview' -H 'Authorization: Bearer <token>'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-ops/ota' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeId":"node-a","version":"v4.6.0","sha256":"<64位hex>"}'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-ops/restart' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeId":"node-a","reason":"手动重启"}'
curl -s -X POST 'http://127.0.0.1:8080/admin/node-ops/batch' \
  -H 'Authorization: Bearer <token>' -H 'Content-Type: application/json' \
  -d '{"nodeIds":["node-a","node-b"],"kind":"restart"}'
```

**状态码**：`200`（受理成功，含业务失败）/ `400`（参数错）/ `404`（节点不存在）/ `409`（无通道）/ `502`（请求节点失败）。

**返回结果实例**

- `200` 下 OTA 成功受理：

  ```json
  {"ok":true,"task":{"id":"<taskID>","nodeId":"node-a","kind":"ota","channel":"ws","stage":"accepted","ok":true,"fromVersion":"1.2.2","toVersion":"1.2.3","startedAt":1730000000000,"updatedAt":1730000000000,"done":false}}
  ```

  （`stage` 会依次经历 `accepted` → `downloading` → `verifying` → `installing` → `restarting` → `reconnected`）
- `200` 节点不支持 OTA（HTTP 仍 200）：

  ```json
  {"ok":false,"task":{"stage":"failed","ok":false,"error":"节点 node-a（版本 1.0.0）不支持 OTA：能力清单里没有 ota","done":true}}
  ```
- `200` 重启受理：

  ```json
  {"ok":true,"task":{"kind":"restart","stage":"restarting","ok":true,"note":"节点已受理，正在重启；等它重新连上后这里会显示结果","done":false}}
  ```
- `200` 节点状态（含版本与能力）：

  ```json
  {"nodeId":"node-a","label":"Node A","url":"http://1.2.3.4:8080","ws":false,"online":true,"status":"online","channel":"http","version":"1.2.3","capabilities":["ota","restart","config"],"supports":{"ota":true,"restart":true,"config":true},"processUptimeSeconds":86400,"connects":0,"disconnects":0,"tasks":[]}
  ```
- `200` 批量（节选）：

  ```json
  {"ok":true,"total":2,"accepted":2,"failed":0,"items":[{"nodeId":"node-a","label":"Node A","ok":true,"task":{"stage":"accepted","ok":true}},{"nodeId":"node-b","label":"node-b","ok":false,"error":"节点不存在：node-b"}]}
  ```
- `400` 参数不全：

  ```json
  {"error":"目标版本与直发地址至少填一项"}
  ```
- `400` 校验失败：

  ```json
  {"error":"sha256 必须是 64 位 hex"}
  ```
- `409` 无通道：

  ```json
  {"error":"节点既没有 WS 连接也没有上游地址，无法下发 OTA"}
  ```

## 节点池导出

把当前节点池导出成前端 `config/index.ts` 能直接用的 JSON，方便迁到自己托管的环境。

```bash
# 不传 nodeIds 导出全部
curl -s 'http://127.0.0.1:8080/admin/node-pool/export' -H 'Authorization: Bearer <token>'
curl -s 'http://127.0.0.1:8080/admin/node-pool/export?nodeIds=node-a,node-b' \
  -H 'Authorization: Bearer <token>'
```

**状态码**：`200` / `500`。

**返回结果实例**

- `200` 导出结果：

  ```json
  {"json":"{\n    \"api-base-url\": {\n        \"DualStack\": [{\"label\": \"Node A\", \"id\": \"node-a\"}],\n        \"IPv4\": [],\n        \"IPv6\": []\n    },\n    \"ip-location-api\": [],\n    \"api-keys\": {\"node-a\": \"<明文token>\"},\n    \"ws-keys\": {}\n}","nodeCount":1,"apiKeyCount":1,"wsKeyCount":0,"nodes":[{"id":"node-a","label":"Node A","stack":"DualStack","ws":false,"location":false,"hasApiKey":true,"hasWsKey":false}],"scope":"all"}
  ```

  （`json` 字段是要复制的字符串，4 空格缩进；注意这里是 `hasApiKey`，节点管理接口里是 `hasApiToken`，别混用）

## 控制台自更新

控制台自己下载新版本并重启。需要在 `setting.json` 里设 `ota=true`（或环境变量 `OTA=true`）才启用。

```bash
curl -s 'http://127.0.0.1:8080/admin/self-ota/status' -H 'Authorization: Bearer <token>'
curl -s 'http://127.0.0.1:8080/admin/self-ota/config' -H 'Authorization: Bearer <token>'
curl -s -X POST 'http://127.0.0.1:8080/admin/self-ota/update' -H 'Authorization: Bearer <token>'
```

**状态码**：`200`（成功）/ `403`（没启用）/ `409`（已有更新进行中）/ `502`（查版本失败）。

**返回结果实例**

- `200` 更新状态：

  ```json
  {"currentVersion":"v1.0.0","latestVersion":"v1.1.0","hasUpdate":true,"majorBlocked":false,"assetAvailable":true,"enabled":true,"updating":false,"lastCheckAt":1730000000000}
  ```
- `200` 配置：

  ```json
  {"enabled":true,"currentVersion":"v1.0.0","ghProxyConfigured":false}
  ```
- `200` 触发更新（异步，稍后刷新页面）：

  ```json
  {"ok":true,"message":"已开始更新，控制台将短暂重启，请稍后刷新"}
  ```
- `403` 未启用：

  ```json
  {"error":"自更新未启用：请先在 setting.json 设置 ota=true（或环境变量 OTA=true）并重启控制台"}
  ```
- `409` 进行中：

  ```json
  {"error":"已有一轮更新在进行中，请稍候"}
  ```
- `502` 查版本失败：

  ```json
  {"error":"查询最新版本失败：<原因>"}
  ```

## `GET /admin/ws`

仪表盘实时数据：WebSocket 通道，每 3 秒推一帧快照。这条在 **8092**，不在 8091；浏览器 WS 不能设头，token 走 query。

```bash
# 用 websocat 之类的工具；token 放 query，hours 默认 1（HTTP 接口默认 24，这里不同）
websocat 'ws://127.0.0.1:8080/admin/ws?token=<JWT>&hours=1&limit=10'
# 连上后客户端可发文本帧改参数
# {"type":"hours","hours":24}
# {"type":"limit","limit":50}
```

**状态码**：`101`（升级成功）/ `401`（token 无效，升级前返回 JSON）。

**返回结果实例**

- `401` 未授权：

  ```json
  {"error":"unauthorized"}
  ```
- `101` 首帧立即推送，之后每 3 秒一帧：

  ```json
  {"type":"snapshot","ts":1730000000000,"hours":1,"limit":10,"usage":{"hours":1,"bucketMinutes":1,"total":10,"up":10,"down":0,"successRate":100,"avgMs":30,"byType":[],"series":[],"statusCodes":[]},"nodes":[{"id":"node-a","label":"Node A","total":10,"up":10,"down":0,"successRate":100,"status":"online","trend":[0,0,0,0,0,0,0,0,0,1,2,3]}],"probes":[{"nodeId":"node-a","apiType":"whois","raw":"example.com","status":200,"latencyMs":30,"source":"ws","createdAt":"2026-12-05T10:00:00Z"}],"probeTotal":1}
  ```

## 节点上报与健康检查

`POST /report` 给节点上报统计用（一般不用手调）；`GET /` 是探针检查控制台是否活着。上报接口在限流之前注册，节点集中重启也不会被 429。

```bash
curl -s 'http://127.0.0.1:8080/'
curl -s -X POST 'http://127.0.0.1:8080/report' \
  -H 'Content-Type: application/json' \
  -d '{"instance":"node-a","stats":[],"probes":[]}'
```

**状态码**：`200` / `400`（请求体错或过大）/ `401`（`REPORT_TOKEN` 配了但 token 不对）。

**返回结果实例**

- `200` 健康检查：

  ```json
  {"status":"ok"}
  ```
- `200` 上报成功：

  ```json
  {"ok":true,"stats":12,"probes":3}
  ```
- `401` token 不对：

  ```json
  {"statusCode":401,"statusMessage":"invalid report token"}
  ```
- `400` 请求体错：

  ```json
  {"statusCode":400,"statusMessage":"invalid report body: <原因>"}
  ```
- `400` 条目超限（stats 或 probes 超过 5000）：

  ```json
  {"statusCode":400,"statusMessage":"report payload too large: too many stats/probes entries"}
  ```
