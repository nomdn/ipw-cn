# 中间件 API 参考

独立中间件（`middleware-go`）自己不算探测结果，只做转发：按节点 id 找到后端，按需注入 key，把节点返回的状态码和响应体原样交回。配置项见 [配置文件](/guide/config)，部署见 [中间件部署](/guide/deploy-middleware)，节点本身的接口见 [节点 API](/guide/node-api)。

## 健康检查

```
GET /  →  {"status":"ok"}
```

## 怎么发请求

```
GET /middleware/<节点id>/<接口类型>/<目标>
GET /v1/<节点id>/<接口类型>/<目标>
```

两种前缀完全等价，任选一种。例子：

```bash
curl 'http://127.0.0.1:8091/middleware/cn2-sichuan/detail/example.com'
curl 'http://127.0.0.1:8091/middleware/cn2-sichuan/tcping/1.1.1.1?port=443&count=3'
curl 'http://127.0.0.1:8091/v1/cn2-sichuan/location/1.1.1.1'
```

请求里的 query 参数会透传给节点（空值会被丢掉），比如 `port` / `count` / `version` / `dns` / `resolve*` 这些高级选项。目标可以是域名，也可以是完整 URL；带查询串时要先编码，前端的 `encodeTargetPath` 已经处理好了。

## 支持哪些接口类型

| 接口类型 | 从哪个节点池找节点 |
|----------|--------------------|
| `detail` / `ssl` / `dns` / `dnssec` / `whois` / `tcping` / `speed` | `api-base-url`（三栈平铺） |
| `location` / `asn` | `ip-location-api`（纯数组，不分栈） |

节点 id 必须在对应节点池里登记过。没找到，或者节点既没配 URL 也没启用 WS，返回 400 `Invalid backend ID`。

## Key 怎么注入

按路径里的节点 id 查 `api-keys`，查到了就加请求头：

```
Authorization: Bearer <key>
```

没配 key 就不加，直接转发——这时如果节点自己开了 `access-token`，节点会返回 401。客户端自带的请求头不会透传给节点（包括 `Origin`，避免上游 CORS 误判）。

`api-keys` 是 HTTP 转发用的；WS 注册校验用的是另一套 `ws-keys`，两者互不相干，都不会被远端配置覆盖。配置写法见 [配置文件](/guide/config)。

## 返回什么

- 节点返回什么状态码和响应体，中间件就原样返回什么，不重新包装。
- 连不上节点（网络错误或超时）：502 `{"statusCode":502,"statusMessage":"Backend unreachable"}`。
- 节点标了 `ws:true` 但 WS 通道没启用（`ws-port=0` 或端口绑定失败）：502 `Node <id> is WS-only but WS channel is disabled (ws-port=0 or bind failed)`，不会偷偷回退到 HTTP。
- WS 拨测失败：502 `WS probe failed: <原因>`。
- 路径写错：400，响应体是 `{"statusCode":400,"statusMessage":"<原因>"}`，原因可能是 `Missing slug parameter`、`Invalid slug`、`Missing parameters in slug`、`Invalid API type`。

## 限流与跨域

- 单 IP 每分钟 `rate-limit` 次，默认 120，设 `0` 关掉限流。
- `cors` 配了域名就只放行这些来源，留空则放行所有。

## WS 通道

节点可以标 `ws:true` 走 WS 通道，HTTP 转发照常保留。节点注册、消息格式、心跳和踢人规则见 [中间件部署](/guide/deploy-middleware) 的「WS 通道」一节。WS 拨测复用 `http-timeout-seconds`，默认 30 秒。
