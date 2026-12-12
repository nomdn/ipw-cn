# 中间件 API 参考

独立中间件（`middleware-go`）自己不算探测结果，只做转发：按节点 id 找到后端，把节点返回的状态码和响应体原样交回。配置项见 [配置文件](/guide/config)，部署见 [中间件部署](/guide/deploy-middleware)，节点本身的接口与返回结构见 [节点 API](/guide/node-api)。

## 怎么发请求

```text
GET /middleware/<节点id>/<接口类型>/<目标>
GET /v1/<节点id>/<接口类型>/<目标>
```

两种前缀完全等价，任选一种。节点 id 必须在对应节点池里登记过（见各接口块的说明）。没找到，或者节点既没配 URL 也没启用 WS，返回 400 `Invalid backend ID`。所有接口共用以下错误返回，后文各接口块不再重复：

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/example.com'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443&count=3'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/location/1.1.1.1'
```

::: tip 查询字符串调用方案
query 参数会原样透传给节点（空值会被丢掉）。每个接口支持的参数不同，逐个按「`?参数名=值`」拼在目标后：

```bash
# tcping：port / count / version
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443&count=3&version=ipv4'
# dns：dns / dns4 / dns6
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dns/a/example.com?dns=1.1.1.1:53'
# detail / ssl / speed：dns / resolve* / noredirect
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?dns=1.1.1.1:53&resolve4=example.com:1.2.3.4&noredirect=1'
```

各接口支持哪些 query 见 [节点 API · 请求级参数](/guide/node-api#请求级参数)。
:::

**通用状态码**：`200`（节点原样返回）/ `400`（路径或节点 id 错误）/ `403`（跨域被拒）/ `429`（触发限流）/ `502`（连不上节点或 WS 通道问题）。

**通用返回结果实例**

- `400` 路径写错：

  ```json
  {"statusCode":400,"statusMessage":"Missing slug parameter"}
  ```

  （其它原因：`Invalid slug`、`Missing parameters in slug`、`Invalid API type`、`Invalid path`、`Invalid backend ID`）
- `400` 跨域请求（前端 SSR 内置中间件）：

  ```text
  Forbidden: cross-origin request
  ```

  （纯文本）
- `403` 跨域请求（独立中间件 CORS 配置），由 CORS 中间件直接拦截，返回体不固定
- `429` 超过单 IP 每分钟限流：

  ```json
  {"statusCode":429,"statusMessage":"Too Many Requests"}
  ```
- `502` 连不上节点（网络错误或超时）：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```
- `502` 节点标了 `ws:true` 但 WS 通道没启用：

  ```text
  Node <id> is WS-only but WS channel is disabled (ws-port=0 or bind failed)
  ```

  （纯文本，不会偷偷回退 HTTP）
- `502` WS 拨测失败：

  ```text
  WS probe failed: <原因>
  ```

  （纯文本）

## `GET /`

健康检查：无鉴权、不限流，回答"中间件是否活着"。

```bash
curl 'http://127.0.0.1:8091/'
```

**状态码**：`200`

**返回结果实例**

- `200` 进程存活：

  ```json
  {"status":"ok"}
  ```

## `GET /nodes`

节点列表：返回本中间件当前实际在用的节点池，格式与前端 `config/index.ts` 的配置完全一致，供前端运行时拉取节点（替代写死在配置里的节点池）。两个版本（`middleware-go` / `middleware-plus`）都有这个接口，返回结构相同。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/nodes'
```

无鉴权、不含任何凭据（api-keys / ws-keys / ws 标记都不输出），只读内存池。跨域放行同 [限流与跨域](#限流与跨域)。限流方面两个版本有差异：`middleware-plus` 与 `/` 一样不受限流；`middleware-go` 与转发口同受 `rate-limit` 约束（默认 120/min，节点列表是内存直读，开销可忽略）。

**状态码**：`200`（始终成功；空池返回空数组而非报错）

**返回结果实例**

```json
{
  "APIBaseURL": {
    "IPv6": [],
    "IPv4": [
      { "label": "新加坡 腾讯云", "id": "sg-1", "url": "https://sg-1.api-ipw.wsmdn.top/" }
    ],
    "DualStack": [
      { "label": "美国 凤凰城 OCI", "id": "america-phoenix-oci", "url": "https://america-phoenix-oci.api-ipw.wsmdn.top/" },
      { "label": "中国 江苏 移动", "id": "cn-jiangsu", "url": "https://cn-jiangsu.api-ipw.wsmdn.top/" }
    ]
  },
  "IPLocationAPI": [
    { "label": "美国 凤凰城 OCI", "id": "america-phoenix-oci", "url": "https://america-phoenix-oci.api-ipw.wsmdn.top/" }
  ]
}
```

字段说明：`APIBaseURL` 的 `IPv6` / `IPv4` / `DualStack` 三栈对应拨测节点池（whois / ssl / detail / dns / dnssec / tcping / speed），`IPLocationAPI` 对应 IP 归属查询（location / asn）。每条只含 `label` / `id` / `url` 三项，顺序即中间件转发时的优先级。

## `detail`

网站探测明细：从 `api-base-url`（三栈平铺）找节点。目标走路径传入，可带完整 URL 与编码后的查询串。返回结构见 [节点 API](/guide/node-api) 的「网站探测明细」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com'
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

**状态码**：`200`（节点原样返回）/ `400` / `502`（通用错误）。

**返回结果实例**

- `200` 正常探测（双栈，节选）：

  ```json
  {"ipv4":{"host_record":"93.184.216.34","http_status_code":200,"https_status_code":200,"dns_lookup_time":0.01,"tcp_connect_time":0.02,"http_connect_time":0.03,"first_byte_time":0.04,"total_time":0.15,"page_size":1234,"download_speed":56.7,"is_reachable":true},"ipv6":{...同结构...}}
  ```
- `200` `noredirect=1`（目标返回原始 3xx，见节点 API 的 `http_status_code`）：

  ```json
  {"ipv4":{"http_status_code":302,"is_reachable":true},"ipv6":{"http_status_code":302,"is_reachable":true}}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `ssl`

SSL 证书检查：从 `api-base-url`（三栈平铺）找节点。返回结构见 [节点 API](/guide/node-api) 的「SSL 证书检查」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/ssl/https://example.com'
```

**状态码**：`200`（节点原样返回）/ `400` / `502`（通用错误）。

**返回结果实例**

- `200` 正常（双栈，节选）：

  ```json
  {"ipv4":{"cert_validity_days":60,"cert_start_time":"2026-01-01T00:00:00Z","cert_end_time":"2026-03-02T00:00:00Z","http_version":"HTTP/2.0","host_record":"93.184.216.34","https_status_code":200,"total_time":0.2,"download_speed":12.3,"domain":"example.com","issuer_organization":["Internet Security Research Group"],"issuer_common_name":"R3","subject_common_name":"example.com","san":["example.com","www.example.com"],"is_expired":false,"is_reachable":true},"ipv6":{...同结构...}}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `speed`

下载测速：从节点池找节点，`version` 走 `v4` / `v6` 路径段。返回结构见 [节点 API](/guide/node-api) 的「下载测速」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/speed/v4/https://example.com'
```

**状态码**：`200`（节点原样返回）/ `400` / `502`（通用错误）。

**返回结果实例**

- `200` 正常：

  ```json
  {"version":"v4","host_record":"93.184.216.34","http_status_code":200,"https_status_code":200,"dns_lookup_time":0.01,"tcp_connect_time":0.02,"http_connect_time":0.03,"first_byte_time":0.04,"total_time":0.5,"page_size":1048576,"download_speed":2048.5,"message":"OK","headers":"HTTP/2 200 ...","is_reachable":true}
  ```
- `400` version 非法（节点返回）：

  ```json
  {"error":"Invalid version"}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `tcping`

TCP 连通性：目标是纯 host，`port` / `count` / `version` 走 query。返回结构见 [节点 API](/guide/node-api) 的「TCP 连通性」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443&count=4'
```

**状态码**：`200`（节点原样返回）/ `400` / `502`（通用错误）。

**返回结果实例**

- `200` 正常（双栈，节选）：

  ```json
  {"ipv4":{"ip":"1.1.1.1","port":"443","sent":4,"success":4,"loss_rate":0,"max_rtt":15.2,"min_rtt":8.1,"avg_rtt":11.3,"results":[{"ip":"1.1.1.1","port":"443","success":true,"rtt":10.5,"error":"","timestamp":"2026-12-05T10:00:00Z"}]},"ipv6":{...同结构...}}
  ```
- `400` port 非法（节点返回）：

  ```json
  {"error":"Invalid port number"}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `dns`

DNS 记录查询：`type` 走路径段（`a` / `aaaa` / `cname` / `mx` / `ns` / `ptr` / `srv` / `txt` / `caa`）。返回结构见 [节点 API](/guide/node-api) 的「DNS 记录查询」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dns/a/example.com'
```

**状态码**：`200`（节点原样返回，含 NXDOMAIN）/ `400` / `500`（节点查询失败）/ `502`（通用错误）。

**返回结果实例**

- `200` 查询成功：

  ```json
  {"domain":"example.com","record":["93.184.216.34"],"ttl":300,"duration":12.34,"rcode":0,"rcode_text":"NOERROR"}
  ```
- `200` NXDOMAIN：

  ```json
  {"domain":"example.com","record":[],"ttl":0,"duration":9.8,"rcode":3,"rcode_text":"NXDOMAIN"}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `500` 节点传输层失败：

  ```json
  {"error":"<err.Error()>"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `dnssec`

DNSSEC 验证：返回结构见 [节点 API](/guide/node-api) 的「DNSSEC 验证」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/dnssec/example.com'
```

**状态码**：`200`（节点原样返回，含未签名）/ `400` / `500`（节点解析失败）/ `502`（通用错误）。

**返回结果实例**

- `200` 验证通过：

  ```json
  {"domain":"example.com","enabled":true,"valid":true,"has_rrsig":true,"has_dnskey":true,"has_ds":true,"algorithm":8,"key_tag":12345,"signer_name":"example.com.","validation":"DNSSEC 验证通过 (算法: 8, KeyTag: 12345)","duration":45.6}
  ```
- `200` 未检测到 DNSSEC 记录：

  ```json
  {"domain":"example.com","enabled":false,"valid":false,"has_rrsig":false,"has_dnskey":false,"has_ds":false,"algorithm":0,"key_tag":0,"signer_name":"","validation":"未检测到 DNSSEC 记录","duration":30.1}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `500` 节点解析失败：

  ```json
  {"error":"<err.Error()>"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `whois`

Whois 查询：返回结构见 [节点 API](/guide/node-api) 的「Whois 查询」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/whois/example.com'
```

**状态码**：`200`（节点原样返回）/ `400` / `500`（节点查询失败）/ `502`（通用错误）。

**返回结果实例**

- `200` 查询成功（节选）：

  ```json
  {"domain":"EXAMPLE.COM","status":["clientDeleteProhibited"],"registrar":{"name":"...","ianaId":"376"},"registrant":{"name":"","org":"","phone":"","email":"","province":"","contactUri":""},"dates":{"registration":"1995-08-14","expiration":"2026-08-13","lastChanged":"2025-08-14"},"nameservers":["A.IANA-SERVERS.NET"],"whoisServer":"whois.verisign-grs.com","raw":"<原始 WHOIS 文本>","error":""}
  ```
- `400` 节点 id 不在池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `500` 节点查询失败：

  ```json
  {"error":"<err.Error()>"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `location`

IP 归属地：从 `ip-location-api`（纯数组，不分栈）找节点。不带 IP 时取请求方 IP。返回结构见 [节点 API](/guide/node-api) 的「IP 归属地」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/location/8.8.8.8'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/location'
```

**状态码**：`200`（节点原样返回）/ `400` / `502`（通用错误）。

**返回结果实例**

- `200` 查询成功（节选）：

  ```json
  {"ip":"8.8.8.8","lemondb":{"country":"美国","country_code":"US","city":"Mountain View","isp":"Google LLC"},"lemondb_asn":{"asn":"AS15169","org":"Google LLC"}}
  ```
- `400` 节点 id 不在 `ip-location-api` 池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## `asn`

ASN 查询：从 `ip-location-api`（纯数组，不分栈）找节点。返回结构见 [节点 API](/guide/node-api) 的「ASN 查询」。

```bash
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/asn/8.8.8.8'
```

**状态码**：`200`（节点原样返回）/ `400` / `502`（通用错误）。

**返回结果实例**

- `200` 查询成功（节选）：

  ```json
  {"ip":"8.8.8.8","ip2location_asn":{"asn":"15169","as":"Google LLC"},"lemondb_asn":{"asn":"AS15169","org":"Google LLC"},"geolite2_asn":{"asn":"AS15169","org":"Google LLC"},"whois":{"asNumber":"AS15169","asName":"GOOGLE","orgName":"Google LLC","country":"US","error":""}}
  ```
- `400` 节点 id 不在 `ip-location-api` 池里：

  ```json
  {"statusCode":400,"statusMessage":"Invalid backend ID"}
  ```
- `502` 连不上节点：

  ```json
  {"statusCode":502,"statusMessage":"Backend unreachable"}
  ```

## 限流与跨域

- 单 IP 每分钟 `rate-limit` 次，默认 120，设 `0` 关掉限流；超限返回 `429 {"statusCode":429,"statusMessage":"Too Many Requests"}`。
- `cors` 配了域名就只放行这些来源，留空则放行所有。

## WS 通道

节点可以标 `ws:true` 走 WS 通道，HTTP 转发照常保留。节点注册、消息格式、心跳和踢人规则见 [中间件部署](/guide/deploy-middleware) 的「WS 通道」一节，消息类型见 [节点 API](/guide/node-api) 的「WebSocket 协议」。WS 拨测复用 `http-timeout-seconds`，默认 30 秒。
