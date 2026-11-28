# 本地自检：照着敲就能验证

这一页把文档里的关键说法做成能直接运行的检查。分两层：代码层跑单元测试，接口层起一个最小节点用 `curl` 验证。命令都在仓库根目录执行，用 `IPDB=false` 起节点是为了跳过约 450MB 的 IP 库下载，只测接口行为。

## 一、代码层：跑单元测试

```bash
cd src
go test ./... -count=1
```

实测输出（`count=1` 表示不用缓存结果）：

```
ok    lemon-ipw        0.094s
ok    lemon-ipw/ipdb   0.092s
?     lemon-ipw/ssrf   [no test files]
?     lemon-ipw/webtest [no test files]
```

`config_switch_test.go` 覆盖了四个布尔开关（`ipdb` / `block-private-ips` / `node-ota` / `access-log`）的字面值口径：开取值 `true` / `1` / `yes` / `on` / `enable` / `enabled`，关取值 `false` / `0` / `no` / `off` / `disable` / `disabled`，忽略大小写和首尾空白。

## 二、接口层：起一个最小节点

```bash
# 编译（产物放哪都行，这里用 /tmp；Windows 换成自己的临时目录）
cd src
go build -o /tmp/lemonipw .

# 启动：关掉 IP 库，监听 18081，不开鉴权
cd /tmp
IPDB=false PORTS=18081 ./lemonipw
```

节点准备就绪的标志是日志不再滚动、`GET /` 有响应。下面所有 `curl` 另开一个终端执行。

### 2.1 健康检查不带版本

```bash
curl -s http://127.0.0.1:18081/
```

预期：

```json
{"status":"ok"}
```

只有状态，没有版本号。版本号在 `/info`：

```bash
curl -s http://127.0.0.1:18081/info
```

预期（version 为空是因为本地 `go build` 没注入构建变量，正式 Release 会带值）：

```json
{"capabilities":["probe","report","config","ota"],"version":""}
```

### 2.2 没配 access-token 时，管理接口整组关闭

```bash
curl -s -i http://127.0.0.1:18081/v1/config
```

预期 `403`，body：

```json
{"error":"配置管理接口已关闭：节点未配置 access-token，请通过 WS 通道操作"}
```

同理 `POST /v1/ota` 也是 403。这不是鉴权失败，是接口压根没开——想用 HTTP 管理节点就必须先配 `access-token`。

### 2.3 关掉 ipdb 后，IP 相关路由不注册

```bash
curl -s -o /dev/null -w "HTTP %{http_code}\n" \
  http://127.0.0.1:18081/v1/location/1.1.1.1
```

预期：`HTTP 404`。`/v1/asn/:ip` 和裸的 `/v1/location` 也一样。

### 2.4 非法解析参数直接 400，不静默忽略

```bash
curl -s -o /dev/null -w "HTTP %{http_code}\n" \
  "http://127.0.0.1:18081/v1/dns/a/example.com?dns=garbage"
curl -s -o /dev/null -w "HTTP %{http_code}\n" \
  "http://127.0.0.1:18081/v1/detail/example.com?resolve=garbage"
```

两条都预期 `HTTP 400`。参数给了却全是非法值，宁可报错也不装作没看到、按默认配置跑。

### 2.5 SSRF：私网地址被拦，返回可识别的错误

```bash
curl -s "http://127.0.0.1:18081/v1/tcping/127.0.0.1?port=80&count=1"
```

预期（`block-private-ips` 默认开）：

```json
{
  "ipv4": {
    "ip": "Error: connection to private/internal address 127.0.0.1 is not allowed",
    "port": "80", "sent": 1, "success": 0, "loss_rate": 100
  },
  "ipv6": { "...": "同样被拦" }
}
```

注意 `sent` 仍是请求次数，`success=0`、`loss_rate=100`，不是干脆不返回——调用方照样能拿到一份结构完整的结果。

## 三、单栈跳过文案

再起一个 IPv4 单栈节点，端口换成 18082：

```bash
cd /tmp
IPDB=false PORTS=18082 SINGLE_STACK=ipv4 ./lemonipw
```

```bash
curl -s "http://127.0.0.1:18082/v1/detail/example.com" | grep -o '"ipv6":{[^}]*}'
```

预期在 `ipv6` 里看到：

```
"host_record":"Skipped due to SINGLE_STACK=ipv4"
```

再验证"配置优先于请求参数"——双栈场景外，节点已经声明单栈时，请求里指定另一栈也没用：

```bash
curl -s "http://127.0.0.1:18082/v1/tcping/example.com?count=1&version=ipv6" | grep -o '"ipv6":{[^}]*}'
```

预期同样是：

```
"ip":"Skipped due to SINGLE_STACK=ipv4"
```

文案记的是 `SINGLE_STACK` 而不是 `version`，因为跳过是节点配置造成的。

## 四、测完清理

前台启动的节点按 `Ctrl+C` 结束即可。如果是后台进程，用 `ps` 找到 PID 再 `kill`：

```bash
ps aux | grep '[l]emonipw'
kill <PID>
```

## 五、哪些说法没法在本地自检

- `/api/v1/*` 那套公开 API 属于收集中心（ipw-boce）项目，源码不在这个仓库，本地起节点测不到。
- 边缘函数版本（`serverless/edgeone/cloud-functions/`）需要 EdgeOne 或 Vercel 环境，本地只能编译，跑不出完整行为。
- 数据上报要有收集中心接收端才能看效果；节点侧能确认的是报文按周期发出，看不到落库结果。
