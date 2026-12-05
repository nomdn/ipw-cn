# 前端内置中间件 API 参考

前端（Nuxt SSR）自带一个兜底转发路由 `server/routes/middleware/[...slug].get.ts`。页面点「检测」时请求先到这里，它按节点 id 找到下游节点，再把节点返回的状态码和响应体原样交回。**它自己不算探测结果、不计数、不上报**——统计统一由下游节点 `POST /report`。

业务接口的结构与返回字段跟节点侧完全一致，见 [节点 API](/guide/node-api)。本页只讲「经前端转发」这一层的路径写法、节点池来源和差异。部署见 [前端部署](/guide/deploy-frontend)，key 配置见 [配置文件](/guide/config) 的「前端内置中间件」一节。

## 怎么发请求

```text
GET /middleware/<节点id>/<接口类型>/<目标>[?<控制参数>]
```

只有 `/middleware/` 一个前缀，**没有** `/v1/<节点id>/...` 那种写法（那是独立中间件的能力，见 [中间件 API](/guide/middleware-api)）。节点 id 必须是 `frontend-ssr/config/index.ts` 节点池里登记过的。

`detail` 页面直接把完整 URL 拼进路径，靠服务端把 `https:` 段重组回去；`ssl` / `speed` 页面用 `encodeTargetPath()` 把目标整串编码，`?` 再叠一层成 `%253F`。手写 curl 时用编码形态最稳妥：

```bash
# 编码形态（推荐）
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https%3A%2F%2Fexample.com'
# detail 也接受未编码的完整 URL
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com'
```

::: tip 查询字符串调用方案
query 里的控制参数会全量透传给节点。每个接口支持的参数不同，逐个按「`?参数名=值`」拼在目标后：

```bash
# tcping：port / count / version
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443&count=4&version=ipv4'
# dns：dns / dns4 / dns6
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dns/a/example.com?dns=1.1.1.1:53'
# detail / ssl / speed：dns / resolve* / noredirect
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?dns=1.1.1.1:53&resolve4=example.com:1.2.3.4&noredirect=1'
```
:::

**跨域**：curl 不带 `Origin` / `Referer`，不会被拦。浏览器请求带 `Origin` 时必须是 `https://nipw.cn`，带 `Referer` 时必须是站点自身地址，否则 403。`siteUrl` 决定了允许的来源。

**通用状态码**：`200`（节点原样返回）/ `400`（路径或节点 id 错误）/ `403`（跨域被拒）/ `429`（触发限流，默认每 IP 每分钟 120 次）/ `502`（节点没配 URL 或连不上）/ 下游原状态码（节点报 4xx/5xx 时原样透传）。

**通用返回结果实例**

- `400` 路径有问题：

  ```json
  {"error":true,"url":"<请求URL>","statusCode":400,"statusMessage":"Invalid slug","message":"Invalid slug"}
  ```

  （同类还有 `Missing slug parameter`、`Missing parameters in slug`、`Invalid path`、`Invalid API type`）
- `400` 节点 id 不在池里：

  ```json
  {"error":true,"url":"<请求URL>","statusCode":400,"statusMessage":"Invalid backend ID","message":"Invalid backend ID"}
  ```
- `403` 跨域被拒：

  ```json
  {"error":true,"url":"<请求URL>","statusCode":403,"statusMessage":"Forbidden: cross-origin request","message":"Forbidden: cross-origin request"}
  ```

  （Referer 不符则是 `Forbidden: invalid referer`）
- `429` 触发限流：

  ```json
  {"error":true,"url":"<请求URL>","statusCode":429,"statusMessage":"Too Many Requests","message":"Too Many Requests"}
  ```
- `502` 节点 id 在池里但 url 为空：

  ```json
  {"error":true,"url":"<请求URL>","statusCode":502,"statusMessage":"Backend URL not configured","message":"Backend URL not configured"}
  ```
- `502` 连不上节点或超时：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

  （这条是网络错误分支，字段比 `createError` 少）

## `detail`

网站探测明细：只从 `APIBaseURL.DualStack` 池找节点，下游路径 `/v1/detail/<目标>`，15 秒超时。返回结构见 [节点 API · 网站探测明细](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https%3A%2F%2Fexample.com'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?noredirect=1'
```

::: tip 查询字符串调用方案
本接口支持 `dns` / `dns4` / `dns6` / `resolve` / `resolve4` / `resolve6` / `noredirect` 请求级参数，逐个按下面的写法放进 query：

```bash
# dns= 指定 DNS 服务器
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?dns=1.1.1.1:53'
# resolve4= 强制改写 IPv4 解析结果
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?resolve4=example.com:1.2.3.4'
# noredirect=1 保留原始 3xx
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?noredirect=1'
```
:::

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 正常探测（双栈，节选）：

  ```json
  {"ipv4":{"host_record":"93.184.216.34","http_status_code":200,"https_status_code":200,"is_reachable":true},"ipv6":{"http_status_code":200,"is_reachable":true}}
  ```
- `200` `noredirect=1` 时 `http_status_code` 是原始 3xx（如 302）：

  ```json
  {"ipv4":{"http_status_code":302,"is_reachable":true},"ipv6":{"http_status_code":302,"is_reachable":true}}
  ```
- `401` 下游节点要 key 而没配：

  ```json
  {"error":"Unauthorized"}
  ```

  （节点原样透传）
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `ssl`

SSL 证书检查：只从 `APIBaseURL.DualStack` 池找节点，下游路径 `/v1/ssl/<目标>`，15 秒超时。返回结构见 [节点 API · SSL 证书检查](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/ssl/https%3A%2F%2Fexample.com'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 检查结果（节选）：

  ```json
  {"ipv4":{"issuer":"TrustAsia TLS RSA CA","subject":"example.com","valid_from":"2026-01-01","valid_to":"2026-12-31","days_left":26,"ipv6_support":true},"ipv6":{...同结构...}}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `speed`

下载测速：从 `APIBaseURL` 三栈平铺池找节点，版本走路径段 `v4` / `v6`，下游路径 `/v1/speed/v4|v6/<目标>`，30 秒超时。返回结构见 [节点 API · 下载测速](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/speed/v4/https%3A%2F%2Fexample.com'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/speed/v6/https%3A%2F%2Fexample.com'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 测速结果（节选）：

  ```json
  {"http_status_code":200,"download_speed":56.7,"page_size":1234,"total_time":0.15}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"error":true,"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `tcping`

TCP 连通性：从 `APIBaseURL` 三栈平铺池找节点，目标只填 host，端口和次数走 query，下游路径 `/v1/tcping/<host>`，30 秒超时。`version=ipv4|ipv6` 控单栈拨测。返回结构见 [节点 API · TCP 连通性](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443&count=4&version=ipv4'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 拨测结果（节选）：

  ```json
  {"ipv4":{"host":"1.1.1.1","port":443,"packets_sent":4,"packets_received":4,"packet_loss":0,"avg_ms":21.69,"min_ms":20.1,"max_ms":23.4}}
  ```
- `400` 参数或节点 id 错误：

  ```json
  {"error":true,"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `dns`

DNS 记录查询：从 `APIBaseURL` 三栈平铺池找节点，记录类型走路径段，下游路径 `/v1/dns/<type>/<域名>`，15 秒超时。返回结构见 [节点 API · DNS 记录查询](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dns/a/example.com'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dns/ptr/8.8.8.8'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` A 记录查询：

  ```json
  {"rcode":"NOERROR","answers":[{"name":"example.com.","type":"A","ttl":300,"value":"93.184.216.34"}],"elapsed_ms":12}
  ```

  （PTR 等其它类型结构相同，`answers[].value` 随类型变化）
- `400` 节点 id 不在池里：

  ```json
  {"error":true,"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `dnssec`

DNSSEC 验证：从 `APIBaseURL` 三栈平铺池找节点，下游路径 `/v1/dnssec/<域名>`，15 秒超时。返回结构见 [节点 API · DNSSEC 验证](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dnssec/example.com'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 已启用 DNSSEC：

  ```json
  {"enabled":true,"ds_records":[{"key_tag":12345,"algorithm":8,"digest_type":2,"digest":"<hex>"}],"rcode":"NOERROR"}
  ```
- `200` 未启用：

  ```json
  {"enabled":false,"message":"未检测到 DNSSEC 记录"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `whois`

Whois 查询：只从 `APIBaseURL.DualStack` 池找节点，下游路径 `/v1/whois/<域名>`，15 秒超时。中文域名由节点转成 Punycode 后查询。返回结构见 [节点 API · Whois 查询](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/whois/example.com'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 查询成功（节选）：

  ```json
  {"domain":"example.com","registrar":"RESERVED-Internet Assigned Numbers Authority","created":"1995-08-14","expires":"2026-08-13","nameservers":["a.iana-servers.net","b.iana-servers.net"]}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `location`

IP 归属地：只从 `IPLocationAPI` 池找节点（不是 `APIBaseURL`），下游路径 `/v1/location/<ip>`，15 秒超时。返回结构见 [节点 API · IP 归属地](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/location/8.8.8.8'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 查询结果（节选）：

  ```json
  {"ip":"8.8.8.8","country":"美国","region":"加利福尼亚","city":"山景城","isp":"Google LLC","asn":"AS15169"}
  ```
- `400` 节点 id 不在 `IPLocationAPI` 池里：

  ```json
  {"error":true,"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `asn`

ASN 查询：只从 `IPLocationAPI` 池找节点，下游路径 `/v1/asn/<ip>`，15 秒超时。返回结构见 [节点 API · ASN 查询](/guide/node-api)。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/asn/8.8.8.8'
```

**状态码**：`200` / `400` / `403` / `429` / `502`（通用）+ 下游状态码。

**返回结果实例**

- `200` 查询结果（节选）：

  ```json
  {"asn":"AS15169","name":"GOOGLE","country":"US","prefixes":["8.8.8.0/24"]}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `GET /ip`

查询 IP 归属地，成功时输出 `text/plain`（不是 JSON）。IP 可放在 query 里，也可放进路径；不带 IP 时查询请求方 IP。

```bash
curl 'https://nipw.cn/ip?ip=1.2.3.4'
curl 'https://nipw.cn/ip/2001:db8::1'
```

::: tip 查询字符串调用方案
`ip` 是唯一可用的查询参数，填 IPv4 或 IPv6 地址；不填时按请求方 IP 查。

```bash
curl 'https://nipw.cn/ip?ip=2001:db8::1'
```
:::

**状态码**：`200` 成功；`400` 无法确定 IP；`403` 跨域浏览器请求；`429` 超过每 IP 每分钟限流；`500` 没配 IP 归属地后端；后端全部失败时透传其状态码。

**返回结果实例**

- `200` 多数据源逐行输出：

  ```text
  IP: 1.2.3.4
  bilibili: 中国 江苏 南京 电信
  geocn: 江苏省 南京市 江宁区 电信 宽带
  ip2region: 中国 江苏 南京 电信
  maxmind_city: 中国 江苏 南京
  maxmind_asn: AS4134 中国电信
  qqwry: 中国 江苏省 南京市 电信
  ```

- `400` 无法确定 IP：

  ```json
  {"statusCode":400,"statusMessage":"Unable to determine IP address","stack":[]}
  ```

- `403` 跨域请求：

  ```json
  {"statusCode":403,"statusMessage":"Forbidden: cross-origin request","stack":[]}
  ```

- `429` 超过限流：

  ```json
  {"statusCode":429,"statusMessage":"Too Many Requests","stack":[]}
  ```

- `500` 没配后端：

  ```json
  {"statusCode":500,"statusMessage":"No location backend configured","stack":[]}
  ```

- 后端全部失败：

  ```text
  Error 502: Backend unreachable
  ```

## 和独立中间件的差异

两套中间件都能转发业务探测，但有几处容易踩坑的不同：

| 方面 | 前端内置中间件 | 独立中间件（middleware-go） |
|---|---|---|
| 前缀 | 只有 `/middleware/` | `/middleware/` 和 `/v1/` 等价 |
| detail / ssl / whois 节点池 | 只从 `DualStack` 找 | 从 `api-base-url` 三栈平铺找 |
| location / asn 节点池 | 只从 `IPLocationAPI` 找 | 按独立中间件的配置 |
| 节点 id 在池里但没 URL | `502 Backend URL not configured` | 无 WS 时 `400 Invalid backend ID` |
| WS 通道 | 没有 | 支持 `ws:true` 节点经 WS 拨测 |
| 健康检查 `GET /` | 没有（`/` 是前端页面） | 有，返回 `{"status":"ok"}` |
| 限流 | 进程内计数，多实例各算各的 | Go 服务统一配置 |

完整差异和各字段含义见 [中间件 API](/guide/middleware-api)。
