# 节点 API 与协议参考

后端节点（`src/`）对外暴露的全部接口与协议。配置项说明见 [配置文件](/guide/config)，部署方式见 [后端节点部署](/guide/deploy-node)。

> 本文描述 `src/` 主节点。边缘函数版本（`serverless/edgeone/cloud-functions/`）是**精简形态**：只有 7 条 `/v1/*` 探测端点（detail / ssl / tcping / dns / whois / dnssec / speed）和 `GET /`（仅返回 `{"status":"ok"}`），没有 IP 归属地 / ASN 接口，也没有 WS 通道、管理接口与 OTA；但同样支持 HTTP 数据上报，见下文「数据上报协议」。

## 鉴权总则

| 通道 | 鉴权方式 | 未配置凭据时 |
|------|----------|--------------|
| 业务探测 `/v1/*` | `access-token` 非空时校验 `Authorization: Bearer <access-token>`，不符返回 `401` | 不启用鉴权，公开可访问 |
| 健康检查 `/`、节点信息 `/info` | 无 | — |
| 管理接口 `/v1/config`、`/v1/ota`、`/v1/restart`（HTTP） | 同业务接口，复用 `tokenCheck` | **整组关闭**，一律返回 `403`（节点未配 `access-token` 时业务接口本身也无鉴权，暴露配置读写等于公网可改配置） |
| WS 通道 | 中间件 `ws-keys` 校验注册报文 | WS **常开**：节点是客户端，指令只来自已通过中间件校验的连接，与节点是否配 `access-token` 无关 |

> 结论：**HTTP 管理面是"有凭据才开"的**；只想用 WS 通道管理节点时，节点无需配置 `access-token`。

下文 curl 实例统一带 `-H 'Authorization: Bearer <access-token>'` 演示鉴权；节点未配 `access-token` 时删掉这一行即可。端口按部署实际填写，示例用 `8080`。

## `GET /`

健康检查：只回答"进程是否活着"，给负载均衡、OTA 就绪探测（`otaWaitChildReady`）与运维 `curl` 用。**不回报版本**：它是免鉴权的对外端点，回版本号等于向公网公开节点版本。

```bash
curl 'http://127.0.0.1:8080/'
```

**状态码**：`200`

**返回结果实例**

- `200` 进程存活：

  ```json
  {"status":"ok"}
  ```

## `GET /info`

节点信息：回报节点身份，供收集中心对纯 HTTP 节点（无 WS 连接）探活后取回，用于节点状态页展示版本。

```bash
curl 'http://127.0.0.1:8080/info'
```

**状态码**：`200`；老版本节点与边缘函数版没有该端点，返回 `404 Not Found`（纯文本，非 JSON）。

**返回结果实例**

- `200` 成功：

  ```json
  {
    "version": "v1.4.0",
    "capabilities": ["probe", "report", "config", "ota", "restart"],
    "uptimeSeconds": 12345,
    "startedAt": 1764900000
  }
  ```

  `uptimeSeconds` 是进程已运行秒数，`startedAt` 是启动时刻的 unix 秒（两者供节点升级页展示、跨机器核对重启时间）。

## 业务探测接口总览

全部挂在 `/v1` 组下，共用 CORS + 可选 `tokenCheck` + 统计中间件（`nodeReportMiddleware`，见「数据上报协议」）。管理接口 `/v1/config`、`/v1/ota`、`/v1/restart` 不挂统计中间件。

- **条件注册**：`/v1/location/*`、`/v1/asn/:ip` 仅在 `ipdb` 未关闭时注册——IP 库未加载时这些接口无意义。
- **单栈模式**：`single-stack` 配为 `ipv4` / `ipv6` 时只跑对应栈，另一栈直接返回 `Skipped due to SINGLE_STACK=...`，不发起无意义的探测与超时。
- **SSRF 防护**：`detail` / `ssl` 对解析到内网/私有地址的目标直接返回伪造结果，出站客户端同时拒绝连接私有 IP、禁止跨跳重定向。`tcping` 是裸 TCP、不经过出站客户端，故在 `webtest.ResolveHostWith` 内单独把关：**字面 IP**、**DNS 解析结果**、**`resolve*` 改写后的目标**三者只要落在私网/回环/链路本地/组播网段一律拒绝，该栈返回 `Error: connection to private/internal address <IP> is not allowed`（`sent` 仍为请求次数、`success=0`、`loss_rate=100`）；关闭开关时三者一并放行。

## `GET /v1/detail/*url`

网站探测明细：目标 URL 走路径传入（自动补全协议），返回 DNS/TCP/HTTP 各阶段耗时、状态码、页面体积、下载速度与可达性，双栈分别返回。

```bash
curl 'http://127.0.0.1:8080/v1/detail/https://example.com' \
  -H 'Authorization: Bearer <access-token>'
# 目标自带查询串时先编码 ?（%3F），例如：
curl 'http://127.0.0.1:8080/v1/detail/https://example.com/path%3Fa%3D1'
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

**状态码**：`200`（探测结果无论成败都走 200，错误塞在各栈对象内部）/ `400`（参数错误）/ `401`（鉴权失败）。

**返回结果实例**

- `200` 正常探测（双栈，两栈字段完全相同）：

  ```json
  {
    "ipv4": {
      "host_record": "93.184.216.34",
      "http_status_code": 200,
      "https_status_code": 200,
      "dns_lookup_time": 0.01,
      "tcp_connect_time": 0.02,
      "http_connect_time": 0.03,
      "first_byte_time": 0.04,
      "total_time": 0.15,
      "page_size": 1234,
      "download_speed": 56.7,
      "is_reachable": true
    },
    "ipv6": {
      "host_record": "2606:2800::1",
      "http_status_code": 200,
      "https_status_code": 200,
      "dns_lookup_time": 0.01,
      "tcp_connect_time": 0.02,
      "http_connect_time": 0.03,
      "first_byte_time": 0.04,
      "total_time": 0.16,
      "page_size": 1234,
      "download_speed": 55.2,
      "is_reachable": true
    }
  }
  ```

- `200` 单栈探测失败（HTTP 仍 200，错误写在该栈 `host_record`）：

  ```json
  {"ipv4":{"host_record":"Error: dial tcp: ...","http_status_code":0,"https_status_code":0,"dns_lookup_time":0,"tcp_connect_time":0,"http_connect_time":0,"first_byte_time":0,"total_time":0,"page_size":0,"download_speed":0,"is_reachable":false},"ipv6":{...另一栈正常或同样失败...}}
  ```
- `200` 单栈跳过（`SINGLE_STACK=ipv4`）：

  ```json
  {"ipv4":{...真实探测...},"ipv6":{"host_record":"Skipped due to SINGLE_STACK=ipv4","http_status_code":0,"https_status_code":0,"dns_lookup_time":0,"tcp_connect_time":0,"http_connect_time":0,"first_byte_time":0,"total_time":0,"page_size":0,"download_speed":0,"is_reachable":false}}
  ```
- `200` SSRF 短路（目标解析到私网，两栈均为伪造的正常结果）：

  ```json
  {"ipv4":{"host_record":"example.com","http_status_code":200,"https_status_code":200,"dns_lookup_time":0.5,"tcp_connect_time":1,"http_connect_time":1.5,"first_byte_time":2,"total_time":100,"page_size":52428,"download_speed":512,"is_reachable":true},"ipv6":{...同 ipv4...}}
  ```
- `400` 路径参数为空：

  ```json
  {"error":"URL parameter is required"}
  ```
- `400` 请求级解析参数全非法：

  ```json
  {"error":"dns must be a comma-separated list of ip:port or DoH URLs"}
  ```

  或 `{"error":"resolve must be a comma-separated list of host:ip or host:cname"}`
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```

## `GET /v1/ssl/*url`

SSL 证书检查：返回剩余有效天数、颁发者/主体、SAN、TLS 版本、是否过期，双栈分别返回。

```bash
curl 'http://127.0.0.1:8080/v1/ssl/https://example.com' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（证书与探测结论都走 200）/ `400`（参数错误）/ `401`（鉴权失败）。

**返回结果实例**

- `200` 正常（双栈，两栈字段完全相同）：

  ```json
  {
    "ipv4": {
      "cert_validity_days": 60,
      "cert_start_time": "2026-01-01T00:00:00Z",
      "cert_end_time": "2026-03-02T00:00:00Z",
      "http_version": "HTTP/2.0",
      "host_record": "93.184.216.34",
      "https_status_code": 200,
      "total_time": 0.2,
      "download_speed": 12.3,
      "domain": "example.com",
      "issuer_organization": ["Internet Security Research Group"],
      "issuer_common_name": "R3",
      "subject_common_name": "example.com",
      "san": ["example.com", "www.example.com", "93.184.216.34"],
      "is_expired": false,
      "is_reachable": true
    },
    "ipv6": { "...同 ipv4 的 15 个字段...": "..." }
  }
  ```

- `200` 单栈探测失败（HTTP 仍 200，切片字段为 `null`）：

  ```json
  {"ipv4":{"cert_validity_days":0,"cert_start_time":"0001-01-01T00:00:00Z","cert_end_time":"0001-01-01T00:00:00Z","http_version":"","host_record":"Error: <err>","https_status_code":0,"total_time":0,"download_speed":0,"domain":"","issuer_organization":null,"issuer_common_name":"","subject_common_name":"","san":null,"is_expired":true,"is_reachable":false},"ipv6":{...}}
  ```
- `200` 单栈跳过：

  ```json
  {"ipv4":{...真实探测...},"ipv6":{"host_record":"Skipped due to SINGLE_STACK=ipv4","cert_validity_days":0,"cert_start_time":"0001-01-01T00:00:00Z","cert_end_time":"0001-01-01T00:00:00Z","http_version":"","https_status_code":0,"total_time":0,"download_speed":0,"domain":"","issuer_organization":null,"issuer_common_name":"","subject_common_name":"","san":null,"is_expired":true,"is_reachable":false}}
  ```
- `200` SSRF 短路（两栈均为伪造的无效证书）：

  ```json
  {"ipv4":{"cert_validity_days":0,"cert_start_time":"0001-01-01T00:00:00Z","cert_end_time":"0001-01-01T00:00:00Z","http_version":"","host_record":"<hostname>","https_status_code":0,"total_time":0,"download_speed":0,"domain":"<hostname>","issuer_organization":[],"issuer_common_name":"Invalid Certificate","subject_common_name":"<hostname>","san":[],"is_expired":true,"is_reachable":false},"ipv6":{...同 ipv4...}}
  ```
- `400` 路径参数为空：

  ```json
  {"error":"URL parameter is required"}
  ```
- `400` 请求级解析参数全非法：

  ```json
  {"error":"<解析错误>"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```

## `GET /v1/speed/:version/*url`

下载测速：`version` 取 `v4` / `v6`，单栈返回一份测速结果。

```bash
curl 'http://127.0.0.1:8080/v1/speed/v4/https://example.com' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（成功 / 探测出错转成结果对象）/ `400`（version 非法、单栈冲突、参数错误）/ `401`（鉴权失败）。

**返回结果实例**

- `200` 正常：

  ```json
  {
    "version": "v4",
    "host_record": "93.184.216.34",
    "http_status_code": 200,
    "https_status_code": 200,
    "dns_lookup_time": 0.01,
    "tcp_connect_time": 0.02,
    "http_connect_time": 0.03,
    "first_byte_time": 0.04,
    "total_time": 0.5,
    "page_size": 1048576,
    "download_speed": 2048.5,
    "message": "OK",
    "headers": "HTTP/2 200 ...",
    "is_reachable": true
  }
  ```

- `200` 探测出错但转成结果对象（仅设 `host_record`）：

  ```json
  {"version":"","host_record":"Error: <err>","http_status_code":0,"https_status_code":0,"dns_lookup_time":0,"tcp_connect_time":0,"http_connect_time":0,"first_byte_time":0,"total_time":0,"page_size":0,"download_speed":0,"message":"","headers":"","is_reachable":false}
  ```
- `400` 单栈冲突（`SINGLE_STACK=ipv4` 却请求 `v6`，返回完整结构、HTTP 400）：

  ```json
  {"version":"v6","host_record":"Skipped due to SINGLE_STACK=ipv4","http_status_code":0,"https_status_code":0,"dns_lookup_time":0,"tcp_connect_time":0,"http_connect_time":0,"first_byte_time":0,"total_time":0,"page_size":0,"download_speed":0,"message":"","headers":"","is_reachable":false}
  ```
- `400` version 非 `v4`/`v6`：

  ```json
  {"error":"Invalid version"}
  ```
- `400` 路径参数为空：

  ```json
  {"error":"URL parameter is required"}
  ```
- `400` 请求级解析参数全非法：

  ```json
  {"error":"<解析错误>"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```

## `GET /v1/tcping/:ip`

TCP 连通性：目标是纯 host（不带路径），返回 TCP 连通性与 RTT 统计，双栈分别返回。

```bash
curl 'http://127.0.0.1:8080/v1/tcping/1.1.1.1?port=443&count=4' \
  -H 'Authorization: Bearer <access-token>'
```

::: tip 查询字符串调用方案
本接口支持 `port`（1–65535）、`count`（1–20）、`version`（`ipv4` / `ipv6`）、以及 `dns*` / `resolve*` 请求级参数，逐个按下面的写法放进 query：

```bash
# port= 指定端口
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443'
# count= 指定次数
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?count=4'
# version= 指定单栈
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?version=ipv4'
# dns= / resolve= 按次覆盖解析
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?dns=1.1.1.1:53'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?resolve4=1.1.1.1:1.2.3.4'
```
:::

**状态码**：`200`（连通性结论都走 200）/ `400`（参数错误）/ `401`（鉴权失败）。

**返回结果实例**

- `200` 正常（双栈，两栈字段相同）：

  ```json
  {
    "ipv4": {
      "ip": "1.1.1.1",
      "port": "443",
      "sent": 4,
      "success": 4,
      "loss_rate": 0,
      "max_rtt": 15.2,
      "min_rtt": 8.1,
      "avg_rtt": 11.3,
      "results": [
        { "ip": "1.1.1.1", "port": "443", "success": true, "rtt": 10.5, "error": "", "timestamp": "2026-12-05T10:00:00.123456789Z" }
      ]
    },
    "ipv6": { "...同 ipv4 的 9 个字段...": "..." }
  }
  ```

  `results` 实际含 `count` 条（上例省略为 1 条），每条字段为 `ip` / `port` / `success` / `rtt` / `error` / `timestamp`。

- `200` SSRF 拦截（私网/回环目标，受 `block-private-ips` 开关控制）：

  ```json
  {"ipv4":{"ip":"Error: connection to private/internal address 127.0.0.1 is not allowed","port":"80","sent":4,"success":0,"loss_rate":100,"max_rtt":-1,"min_rtt":-1,"avg_rtt":-1,"results":null},"ipv6":{...}}
  ```
- `200` 单栈跳过（`ip` 写跳过原因，计数全 0）：

  ```json
  {"ip":"Skipped due to SINGLE_STACK=ipv4","port":"","sent":0,"success":0,"loss_rate":0,"max_rtt":0,"min_rtt":0,"avg_rtt":0,"results":null}
  ```

  （参数造成时写 `Skipped due to version=ipv4`）
- `400` host 为空：

  ```json
  {"error":"IP or hostname parameter is required"}
  ```
- `400` port 非法（非数字或不在 1..65535）：

  ```json
  {"error":"Invalid port number"}
  ```
- `400` count 非法（非整数或不在 1..20）：

  ```json
  {"error":"count must be an integer between 1 and 20"}
  ```
- `400` version 非 ipv4/ipv6：

  ```json
  {"error":"version must be ipv4 or ipv6"}
  ```
- `400` 请求级解析参数全非法：

  ```json
  {"error":"<解析错误>"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```

## `GET /v1/dns/:type/*domain`

DNS 记录查询：`type` ∈ `a` / `aaaa` / `cname` / `mx` / `ns` / `ptr` / `srv` / `txt` / `caa`。`dns-server` 支持主从 failover 与 DoH。中文域名先转 Punycode 再查。

```bash
curl 'http://127.0.0.1:8080/v1/dns/a/example.com' \
  -H 'Authorization: Bearer <access-token>'
curl 'http://127.0.0.1:8080/v1/dns/ptr/8.8.8.8' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（含 NXDOMAIN 等负响应，`rcode` 非 0 也回 200）/ `400`（参数错误）/ `401`（鉴权失败）/ `500`（传输层失败）。

**返回结果实例**

- `200` 查询成功：

  ```json
  {
    "domain": "example.com",
    "record": ["93.184.216.34"],
    "ttl": 300,
    "duration": 12.34,
    "rcode": 0,
    "rcode_text": "NOERROR"
  }
  ```

- `200` NXDOMAIN（负响应仍为 200）：

  ```json
  {"domain":"example.com","record":[],"ttl":0,"duration":9.8,"rcode":3,"rcode_text":"NXDOMAIN"}
  ```
- `400` 域名无法解析成 URL：

  ```json
  {"error":"Invalid domain"}
  ```
- `400` record type 非法：

  ```json
  {"error":"Invalid record type"}
  ```
- `400` `dns*` 参数全非法：

  ```json
  {"error":"<解析错误>"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `500` 传输层失败（超时/服务器不可达/DoH 异常）：

  ```json
  {"error":"<err.Error()>"}
  ```

## `GET /v1/dnssec/:domain`

DNSSEC 验证：查 DNSKEY、RRSIG 验签、DS 存在性检查。`dnssec-server` 留空时走内置 DNSSEC 友好解析器，不沿用 `dns-server`。

```bash
curl 'http://127.0.0.1:8080/v1/dnssec/example.com' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（验证结论都走 200，含未签名）/ `400`（参数错误）/ `401`（鉴权失败）/ `500`（解析失败）。

**返回结果实例**

- `200` 验证通过：

  ```json
  {
    "domain": "example.com",
    "enabled": true,
    "valid": true,
    "has_rrsig": true,
    "has_dnskey": true,
    "has_ds": true,
    "algorithm": 8,
    "key_tag": 12345,
    "signer_name": "example.com.",
    "validation": "DNSSEC 验证通过 (算法: 8, KeyTag: 12345)",
    "duration": 45.6
  }
  ```

- `200` 未检测到 DNSSEC 记录（结论放在 `validation`，HTTP 仍 200）：

  ```json
  {"domain":"example.com","enabled":false,"valid":false,"has_rrsig":false,"has_dnskey":false,"has_ds":false,"algorithm":0,"key_tag":0,"signer_name":"","validation":"未检测到 DNSSEC 记录","duration":30.1}
  ```
- `400` domain 为空：

  ```json
  {"error":"Domain parameter is required"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `500` 解析失败：

  ```json
  {"error":"<err.Error()>"}
  ```

## `GET /v1/whois/:domain`

Whois 查询：返回域名注册信息。

**入口先清洗成「可注册域名」再查**（HTTP 与 WS 同一入口 `webtest.NormalizeWhoisDomain`）：去掉协议头、路径/查询/锚点、端口、`userinfo@`、尾部点，统一小写，再按公共后缀表取 eTLD+1（`a.b.example.com` / `www.example.com` → `example.com`，`static.example.com.cn` → `example.com.cn`）。原因是 WHOIS 库只按注册域名收录，带 `www.` 或子域发过去，注册局会直接回 `No match for "..."`，解析结果是一片空字段——看着像「没注册」，其实是查错了对象。后缀不在 ICANN 公共后缀表里（内网域、单标签主机名）时只剥 `www.`，不做猜测性截断。中文域名在清洗后转 Punycode 再查；响应里的 `domain` 是清洗后的域名（大写）。

```bash
curl 'http://127.0.0.1:8080/v1/whois/example.com' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（查询成功）/ `400`（参数错误）/ `401`（鉴权失败）/ `500`（查询失败）。

查询不到记录时仍返回 `200`：各字段为空、`raw` 里是注册局的 `No match for "..."` 原文，调用方据此判断「未注册」，不要只看状态码。

**返回结果实例**

- `200` 查询成功：

  ```json
  {
    "domain": "EXAMPLE.COM",
    "status": ["clientDeleteProhibited", "clientTransferProhibited"],
    "registrar": { "name": "RESERVED-Internet Assigned Numbers Authority", "ianaId": "376" },
    "registrant": { "name": "", "org": "", "phone": "", "email": "", "province": "", "contactUri": "" },
    "technical": { "name": "", "org": "", "phone": "", "email": "", "province": "", "contactUri": "" },
    "abuseContact": { "name": "", "org": "", "phone": "", "email": "", "province": "", "contactUri": "" },
    "dates": { "registration": "1995-08-14", "expiration": "2026-08-13", "lastChanged": "2025-08-14" },
    "nameservers": ["A.IANA-SERVERS.NET", "B.IANA-SERVERS.NET"],
    "whoisServer": "whois.verisign-grs.com",
    "raw": "<原始 WHOIS 文本>",
    "error": ""
  }
  ```

- `400` domain 为空：

  ```json
  {"error":"Domain parameter is required"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `500` 查询失败：

  ```json
  {"error":"<err.Error()>"}
  ```

## `GET /v1/location/:ip`

IP 归属地：多源 IP 归属地聚合。仅 `ipdb` 开启时注册。单个数据源失败不影响整体，失败源的键直接是字符串 `"error: <err>"` / `"not loaded"` / `"unknown database"`。

```bash
curl 'http://127.0.0.1:8080/v1/location/8.8.8.8' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（成功，各源独立报错也走 200）/ `401`（鉴权失败）/ `404`（IPDB 关闭，路由未注册，纯文本 `Not Found`）。

**返回结果实例**

- `200` 查询成功（共 12 源，此处节选 3 个；各源对象字段见下）：

  ```json
  {
    "ip": "8.8.8.8",
    "lemondb": {
      "country": "美国", "country_code": "US", "administrative_area": "加利福尼亚州",
      "city": "Mountain View", "isp": "Google LLC", "type": "公司",
      "latitude": 37.386, "longitude": -122.0838, "coord_system": "wgs84"
    },
    "lemondb_asn": { "asn": "AS15169", "org": "Google LLC" },
    "maxmind_city": {
      "country": "United States", "country_code": "US", "administrative_area": "California",
      "city": "Mountain View", "latitude": 37.386, "longitude": -122.0838
    }
  }
  ```

- `200` 某源不可用：

  ```json
  {"ip":"8.8.8.8","lemondb":"not loaded","maxmind_city":"error: <err>"}
  ```

  （`not loaded` 表示库未加载，`unknown database` 表示未知库名）
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `404` IPDB 关闭：

  ```text
  Not Found
  ```

  （纯文本）

## `GET /v1/location`

访问者归属地：不带 IP 时取请求方 IP；配置 `trusted-proxies` 后只信任这些代理转发的 `X-Forwarded-For`。返回结构与 `GET /v1/location/:ip` 相同，`ip` 为探测到的请求方 IP。

```bash
curl 'http://127.0.0.1:8080/v1/location' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（成功）/ `401`（鉴权失败）/ `404`（IPDB 关闭，纯文本 `Not Found`）。

**返回结果实例**

- `200` 成功（结构与 `GET /v1/location/:ip` 一致，节选）：

  ```json
  {"ip":"203.0.113.1","lemondb":{"country":"中国","country_code":"CN","city":"北京","isp":"..."},"maxmind_asn":{"asn":"AS4808","org":"..."}}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `404` IPDB 关闭：

  ```text
  Not Found
  ```

  （纯文本）

## `GET /v1/asn/:ip`

ASN 查询：四套 ASN 库 + ASN Whois 解析。仅 `ipdb` 开启时注册。注意 `maxmind_asn` 源在响应里的键名是 `geolite2_asn`。

```bash
curl 'http://127.0.0.1:8080/v1/asn/8.8.8.8' \
  -H 'Authorization: Bearer <access-token>'
```

**状态码**：`200`（成功，含源级失败）/ `400`（参数错误）/ `401`（鉴权失败）/ `404`（IPDB 关闭，纯文本 `Not Found`）。

**返回结果实例**

- `200` 查询成功：

  ```json
  {
    "ip": "8.8.8.8",
    "ip2location_asn": { "asn": "15169", "as": "Google LLC" },
    "lemondb_asn": { "asn": "AS15169", "org": "Google LLC" },
    "geolite2_asn": { "asn": "AS15169", "org": "Google LLC" },
    "dbip_asn": { "asn": "AS15169", "org": "Google LLC" },
    "whois": {
      "asNumber": "AS15169", "asName": "GOOGLE", "orgName": "Google LLC", "orgId": "GOGL",
      "country": "US", "regDate": "2000-03-30", "updated": "2024-01-01",
      "abuseName": "Google Abuse", "abuseEmail": "network-abuse@google.com",
      "abusePhone": "+1-650-253-0000", "raw": "<原始 WHOIS 文本>", "error": ""
    }
  }
  ```

- `200` 某源失败时该键为错误对象；源全未命中时 `whois` 键整个不出现：

  ```json
  {"ip":"1.2.3.4","lemondb_asn":{"error":"lemondb_asn not loaded"},"geolite2_asn":{"error":"geolite2_asn not loaded"}}
  ```
- `400` ip 为空（路由 `:ip` 实际不会命中空值）：

  ```json
  {"error":"IP parameter is required"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `404` IPDB 关闭：

  ```text
  Not Found
  ```

  （纯文本）

## 请求级参数

除路径参数与常规 query 外，`/v1/tcping/:ip` 与所有走 DNS 的探测接口还接受一组**请求级参数**，用于按次覆盖解析行为。参数统一由 `webtest.ParseReqResolve` 解析，HTTP 拨测经 context、`tcping` 经形参透传到解析层；HTTP 与 WS 两条通道语义一致。

| 参数 | 取值 | 作用接口 | 说明 |
|------|------|----------|------|
| `dns` | 逗号分隔的 `ip:port` 或 `http(s)://` DoH URL | `detail` / `ssl` / `speed` / `tcping` / `dns` | 本次探测改用指定 DNS 服务器，取代配置的 `dns-server` |
| `dns4` | 同上 | 同上 | 只覆盖 IPv4 族解析，**优先于 `dns`** |
| `dns6` | 同上 | 同上 | 只覆盖 IPv6 族解析，**优先于 `dns`** |
| `resolve` | 逗号分隔的 `域名:目标`，目标为 IP 或域名 | `detail` / `ssl` / `speed` / `tcping` | 强制改写某域名的解析结果（两栈通用） |
| `resolve4` | 同上 | 同上 | 只影响 IPv4 侧；非空时 IPv4 侧**只用这张表**（与 `dns4` 同口径） |
| `resolve6` | 同上 | 同上 | 只影响 IPv6 侧；非空时 IPv6 侧**只用这张表** |
| `noredirect` | `1` / `true` / `yes` / `on` | `detail` / `ssl` / `speed` | 请求级跳过重定向，返回原始 3xx（含 `Location`）；默认跟随 |
| `version` | `ipv4` / `ipv6`（兼容 `v4` / `v6`，大小写与首尾空格不敏感） | `tcping` | 请求级指定单栈 |

`dns*` 与 `resolve*` 是两类正交的覆盖：前者「换服务器去问」，后者「直接改答案」，可同时使用。

```bash
curl 'http://127.0.0.1:8080/v1/detail/https://example.com?dns=1.1.1.1:53&resolve4=example.com:1.2.3.4' \
  -H 'Authorization: Bearer <access-token>'
curl 'http://127.0.0.1:8080/v1/ssl/https://example.com?noredirect=1' \
  -H 'Authorization: Bearer <access-token>'
```

::: tip 每个查询参数的调用方案
下表每个参数都按「`?参数名=值`」拼在目标后面，多个用 `&` 连接。经 `cn-jiangsu` 节点转发的真实写法：

```bash
# dns / dns4 / dns6：换 DNS 服务器
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?dns=1.1.1.1:53'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?dns4=1.1.1.1:53&dns6=[2400:3200::1]:53'
# resolve / resolve4 / resolve6：强制改写解析结果
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?resolve=www.example.com:origin.internal'
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/detail/https://example.com?resolve4=example.com:1.2.3.4&resolve6=example.com:[::1]'
# noredirect：保留原始 3xx
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/ssl/https://example.com?noredirect=1'
# version：tcping 指定单栈
curl 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/tcping/1.1.1.1?port=443&count=4&version=ipv4'
```
:::

**`resolve*` 的目标可以是 IP，也可以是域名**：

- 目标是 **IP**（`resolve4=example.com:1.2.3.4`，IPv6 可写 `[::1]` 或裸地址）→ 拨号阶段不再查 DNS，直接对该 IP 做私网校验后连接；
- 目标是 **域名**（`resolve=www.example.com:origin.internal`）→ 把它当作新的 host 继续走解析，解析服务器仍取 `dns*`/配置，且**不再查映射表**（因此不会绕成环）。

行为要点：

- **取值与配置侧同一套校验**（`NormalizeServers`）：合法项为 `ip:port`（UDP）或 DoH URL，非法项被丢弃；**参数存在但所有项都非法时返回 `400`**，不静默忽略。`resolve*` 同理：每组必须形如 `域名:目标`，非法项丢弃、全非法返回 `400`。
- **`version` 不越权单栈配置**：节点 `single-stack` 非空时一律以配置为准；仅当配置为空（双栈机）时 `version` 才生效。跳过文案借此区分来源：配置造成记 `SINGLE_STACK`，参数造成记 `version`。
- **作用止于「域名 → IP」这一步**：`dns*` / `resolve*` 都不改变探测目标与端口；`dns` 接口只取 `dns*`、忽略 `resolve*`；`dnssec` / `location` / `asn` / `whois` 四类接口两组参数都不接受。
- **SSRF 预检同源**：开启 `block-private-ips` 时，预检校验的是拨号真正会连的地址（即 `resolve*` 改写后的目标）。`tcping` 的同一判断落在 `ResolveHostWith` 进入拨号之前。
- **带覆盖时结果单独缓存**：不同服务器、不同映射、`noredirect` 开关各占一条，不会互相串味。

## `/v1/config`

运行时配置：读写节点**当前生效**的配置（内存值），与收集中心的「托管配置」是两回事——后者是节点启动时拉的远端配置，见 [配置文件](/guide/config) 的「运行时配置管理」一节。管理面接口未配 `access-token` 时整组关闭。

```bash
# 读当前配置
curl 'http://127.0.0.1:8080/v1/config' \
  -H 'Authorization: Bearer <access-token>'
# 改内存值（persist=1 同时写回 setting.json）
curl -X PATCH 'http://127.0.0.1:8080/v1/config?persist=1' \
  -H 'Authorization: Bearer <access-token>' -H 'Content-Type: application/json' \
  -d '{"dns-server":"1.1.1.1:53"}'
# 重新拉取并应用远端配置
curl -X POST 'http://127.0.0.1:8080/v1/config/refresh' \
  -H 'Authorization: Bearer <access-token>'
```

::: tip 查询字符串
`PATCH /v1/config` 的 `persist=1` 是 query，表示改内存值的同时写回 `setting.json`；不带则只改内存、重启后回到旧值。

```bash
curl -X PATCH 'https://middleware-1.api-ipw.wsmdn.top/middleware/cn-jiangsu/config?persist=1' \
  -H 'Authorization: Bearer <access-token>' -H 'Content-Type: application/json' \
  -d '{"dns-server":"1.1.1.1:53"}'
```
:::

**状态码**：`200`（成功）/ `400`（请求体或前置条件错误）/ `401`（鉴权失败）/ `403`（未配 `access-token`，接口关闭）/ `500`（写回失败）/ `502`（拉取远端失败）。

**返回结果实例**

- `200` GET 成功（21 个键，此处节选；敏感键回显 `***`）：

  ```json
  {
    "config": {
      "port": "8080", "single-stack": "", "dns-server": "119.28.28.28:53",
      "ipdb": true, "block-private-ips": true, "ws-url": "", "node-id": "node-1",
      "node-ota": true, "report-interval-seconds": 15,
      "access-token": "***", "node-key": "***", "report-token": "***"
    },
    "secretKeys": ["access-token", "node-key", "report-token"],
    "restartRequiredKeys": ["access-token", "cors", "ipdb", "node-id", "node-key", "port", "report-interval-seconds", "trusted-proxies"],
    "remoteProtectedKeys": ["access-token", "report-token"]
  }
  ```

- `200` PATCH 成功：

  ```json
  {"applied":["dns-server"],"unknown":[],"restartRequired":[],"persisted":true,"config":{...更新后的 21 键快照...}}
  ```
- `200` refresh 成功：

  ```json
  {"source":"<url>","applied":["dns-server"],"unknown":[],"restartRequired":["port"],"config":{...21 键快照...},"protectedIgnored":["access-token"],"remoteProtectedKeys":["access-token","report-token"]}
  ```
- `400` 请求体非 JSON 对象：

  ```json
  {"error":"请求体须为 JSON 对象：<err>"}
  ```
- `400` 请求体为空：

  ```json
  {"error":"请求体为空"}
  ```
- `400` 未配 `remote-config-url` 却调用 refresh：

  ```json
  {"error":"remote-config-url 未配置，无法刷新"}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `403` 未配 `access-token`：

  ```json
  {"error":"配置管理接口已关闭：节点未配置 access-token，请通过 WS 通道操作"}
  ```
- `500` `persist=1` 写回失败：

  ```json
  {"error":"写回 setting.json 失败：<err>","applied":["dns-server"]}
  ```
- `502` 拉取远端失败：

  ```json
  {"error":"拉取远端配置失败：<err>","source":"<REMOTE_CONFIG_URL>"}
  ```

行为要点：

- **凭据遮蔽**：`access-token` / `node-key` / `report-token` 在 GET 快照里回显 `***`，下发时原样提交会把真值覆盖成三个星号，因此调用方必须**剔除这些键**（收集中心控制台已自动剔除）。
- **`access-token` / `report-token` 不随远端配置覆盖**：这两项硬编码在保护名单 `configRemoteProtectedKeys` 里，`remote-config-url`（含收集中心托管配置）下发时会被跳过，并在 `refresh` 应答的 `protectedIgnored` 与节点日志里列出被跳过的键。**只约束远端下发**，本地 `PATCH` 照常可改。
- **未持久化的改动会被重启顶掉**：节点侧优先级是 远端 > 环境变量 > `setting.json`，只 PATCH 内存时重启即回到旧值。需要长期生效应 `refresh`（改远端配置）或把改动合并进托管配置——受保护凭据例外，只能落到本地 ENV / `setting.json`。
- **`restartRequired` 只如实回报**：`port` / `cors` / `ipdb` / `report-interval-seconds` / `trusted-proxies` / `node-id` / `node-key` / `access-token` 这些启动期固定的键，改动后节点**不会自行重启**，只在应答里列出键名，重启时机交给运维。
- **`ws-url` 例外，热生效**：WS 客户端控制器按新地址"多退少补"，无需重启。`node-ota` 同样即时生效。

## `POST /v1/ota`

OTA 升级：收集中心 HTTP 回退通道（WS 在线时优先走 WS `ota` 消息）。`version` 与 `url` 二选一。

```bash
curl -X POST 'http://127.0.0.1:8080/v1/ota' \
  -H 'Authorization: Bearer <access-token>' -H 'Content-Type: application/json' \
  -d '{"requestId":"req-1","version":"v1.5.0","assetBase":"https://github.com/nomdn/ipw-cn/releases/download","sha256":"<64位hex>"}'
```

**状态码**：`202`（已受理）/ `400`（请求体或参数错误）/ `401`（鉴权失败）/ `403`（接口关闭或节点禁用 OTA）。

**返回结果实例**

- `202` 已受理（异步执行，HTTP 无进度通道）：

  ```json
  {"ok":true,"started":true}
  ```
- `400` body 解析失败：

  ```json
  {"error":"invalid payload: <err>"}
  ```
- `400` 参数校验失败：

  ```json
  {"error":"url 与 version 至少填一项"}
  ```

  / `{"error":"url 必须是 http(s) 地址"}` / `{"error":"sha256 必须是 64 位 hex"}` / `{"error":"sha256 必须是合法 hex"}`
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `403` 未配 `access-token`：

  ```json
  {"error":"OTA 接口已关闭：节点未配置 access-token，请通过 WS 通道下发"}
  ```
- `403` 节点禁用 OTA：

  ```json
  {"error":"节点已禁用 OTA（node-ota=false）"}
  ```

响应仅为**受理回执**（下载可能数分钟）。执行阶段见 [后端节点部署](/guide/deploy-node) 的「OTA 升级」一节。

## `POST /v1/restart`

重启：只重启进程、不换二进制的 HTTP 回退通道（WS 在线时优先走 WS `restart` 消息）。延时 300ms 后重启，调用方会观察到连接断开。

```bash
curl -X POST 'http://127.0.0.1:8080/v1/restart' \
  -H 'Authorization: Bearer <access-token>' -H 'Content-Type: application/json' \
  -d '{"requestId":"req-2","reason":"手动重启"}'
```

**状态码**：`202`（已受理）/ `401`（鉴权失败）/ `403`（接口关闭）/ `500`（无法定位可执行文件）。

**返回结果实例**

- `202` 已受理：

  ```json
  {"ok":true,"started":true}
  ```
- `401` 鉴权失败：

  ```json
  {"error":"Unauthorized"}
  ```
- `403` 未配 `access-token`：

  ```json
  {"error":"重启接口已关闭：节点未配置 access-token，请通过 WS 通道下发"}
  ```
- `500` 无法定位可执行文件：

  ```json
  {"error":"cannot locate executable: <err>"}
  ```

## `POST /report`

数据上报协议：统计与拨测明细**由节点自己上报**，收集中心不在转发路径上采集——节点是唯一记录者，不存在双算。节点是请求发起方，此节列出它发出的请求与收集中心的应答。

**总开关**：`report-enabled` / `REPORT_ENABLED` 缺省开；显式关闭后两条通道都不发送，入口也不再计数与缓冲明细（热生效，可通过 `/v1/config` 或 WS config 指令切换）。`report-url` 留空只表示没有 HTTP 兜底，不影响 WS 通道上报。

| 通道 | 条件 | 形式 |
|------|------|------|
| WS `report` 消息 | 已连接中间件 | 向所有在线中间件广播 |
| HTTP `POST <report-url>/report` | WS 未启用或全部掉线 | 携带 `Authorization: Bearer <report-token>` |

模拟节点上报
```bash
curl -X POST 'http://127.0.0.1:8080/report' \
  -H 'Authorization: Bearer <report-token>' -H 'Content-Type: application/json' \
  -d '{
    "instance": "node-1",
    "stats": [
      {"minute":29821676,"nodeId":"node-1","apiType":"tcping","total":1,"errors":0,"latencySumMs":12,"latencyMaxMs":12}
    ],
    "probes": [
      {"nodeId":"node-1","apiType":"tcping","raw":"qq.com","query":"port=80&count=4","status":200,"latencyMs":33,"source":"http","body":"{...}","createdAt":1764900000}
    ]
  }'
```

**状态码**（收集中心应答）：`200`（接收成功）/ `400`（body 非法或过大）/ `401`（report token 错误）。节点侧只判断 2xx，不解析响应 body。

**返回结果实例**（收集中心应答）

- `200` 接收成功：

  ```json
  {"ok":true,"stats":1,"probes":3}
  ```
- `400` body 非法 JSON：

  ```json
  {"statusCode":400,"statusMessage":"invalid report body: <err>"}
  ```
- `400` stats/probes 超过 5000 条：

  ```json
  {"statusCode":400,"statusMessage":"report payload too large: too many stats/probes entries"}
  ```
- `401` report token 错误：

  ```json
  {"statusCode":401,"statusMessage":"invalid report token"}
  ```

节点侧请求体字段（真实发送形态）：

- `instance`：节点 id。
- `stats[]`：`minute` / `nodeId` / `apiType` / `total` / `errors` / `latencySumMs` / `latencyMaxMs`；`stats` 是**增量**，收集器按 `(分钟 × 节点 × apiType)` 累加。
- `probes[]`：`requestId`（可选）/ `nodeId` / `apiType` / `raw` / `query`（可选）/ `status` / `latencyMs` / `error`（可选）/ `source`（可选）/ `body`（可选）/ `createdAt`（可选）；无数据时 `probes` 键整个不出现。

上报要点：

- 上报周期由 `report-interval-seconds` 控制（缺省 15s）。上报为 at-most-once（失败丢弃并记日志，不重试——重试会双算）。
- 单次报文最多带 500 条 probes；超出或队列（缓冲 2048）打满时丢弃并计数。
- **只上报第一方观测**：收集中心主动调度下发的拨测会带 `X-Scheduler-Probe` 头，节点见到这个头就跳过计数和上报，避免重复记账。
- `minute` 是 unix 分钟桶，节点按 UTC 时钟计算（`time.Now().UTC().Unix()/60`）。
- **部署形态差异**：`serverless/edgeone/` 版本不维持长连接（无 WS 客户端），只走 HTTP `POST /report` 一条通道。

## WebSocket 协议

WS 为双向消息协议，节点作为 **WS 客户端**连接收集中心（或独立中间件）的 `/ws` 端点：`ws(s)://<中间件>:<ws-port>/ws`。`ws-url` 支持逗号分隔多个地址，**同时连接全部（多活）**，由 per-URL 连接控制器统一收敛。WS 不涉及 HTTP 状态码，连通与鉴权结果通过 `register_ok` / `register_error` 消息回报。

**连接实例**

```text
ws://127.0.0.1:8091/ws
```

**消息信封**

```json
{ "type": "...", "nodeId": "...", "ts": 1710000000, "data": { } }
```

**消息类型（节点 → 中间件）**

| type | data 字段 | 作用 |
|------|-----------|------|
| `register` | `nodeId` / `key`（配了 ws-keys 时必填）/ `version` / `capabilities[]` | 注册接入，建立身份 |
| `ping` | — | 心跳，每 10s |
| `pong` | — | 应答中间件 ping |
| `probe_result` | `requestId` / `status` / `body` | 拨测结果回传 |
| `report` | 统计 + 拨测明细（同 `/report` body） | 周期数据上报 |
| `config_result` | `requestId` / `action` / `ok` / `error` / 配置快照 / `applied` / `unknown` / `restartRequired` / `persisted` | 配置指令应答 |
| `ota_result` | `requestId` / `ok` / `stage` / `error` | OTA 进度与失败原因 |
| `restart_result` | `requestId` / `ok` / `error` | 重启指令受理回执 |

**消息类型（中间件 → 节点）**

| type | data 字段 | 作用 |
|------|-----------|------|
| `register_ok` | `heartbeatSeconds` | 注册通过，告知心跳周期 |
| `register_error` | `code` / `command` | 注册被拒（如 key 不匹配），30s 后重试 |
| `probe` | `requestId` / `apiType` / `raw` / `query` / `scheduler` | 下发拨测 |
| `config` | `requestId` / `action` / `config` / `persist` | 下发配置指令 |
| `ota` | `requestId` / `url` 或 `version`+`assetBase` / `sha256` | 下发升级任务 |
| `restart` | `requestId` / `reason` | 下发重启指令 |
| `ping` | — | 中间件心跳（节点回 `pong`） |
| `status` | 统计字段 | 中间件状态，节点仅记录日志 |

**心跳与重连**

- 节点每 **10s** 发 `ping`；发送连续失败 **3 次**判定通道不可用，主动断开并在 **3s** 后重连。
- 注册被拒（key 错误等）时 **30s** 后重试。
- 中间件侧每 20s 发 `ping` + `status`，空闲 **75s** 未收到任何报文即剔除该节点并记离线事件。

**OTA 进度阶段**

节点经 `ota_result` 依次回报：`accepted` → `downloading` → `verifying` → `installing` → `restarting`；任一阶段失败即终止并带 `error`。重启后连接必然断开，"最终结果"由收集中心以**重连注册上报的新版本号**判定。

## 缓存时间

- `detail` / `ssl` / `speed` / `tcping` / `whois` / ASN Whois：成功 30 秒，失败 5 秒。
- Bilibili 归属地（在线 API）：成功 24 小时，失败 1 分钟。
