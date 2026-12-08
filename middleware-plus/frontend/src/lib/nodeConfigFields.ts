// 节点 setting.json 的字段目录：单节点编辑与批量下发共用同一份定义。
// 分组顺序即节点 setting.json 的阅读顺序；远端配置单独一组（见 REMOTE_FIELDS）。

export type Kind = 'text' | 'number' | 'bool' | 'list' | 'size' | 'secret'
export type Field = { key: string; label: string; kind: Kind; hint?: string }
export type Group = { key: string; title: string; desc: string; fields: Field[] }

export const GROUPS: Group[] = [
  {
    key: 'basic',
    title: '基础与接入',
    desc: '监听端口、跨域与代理来源。端口和 CORS 在启动时构建，改完需重启节点。',
    fields: [
      { key: 'port', label: '监听端口', kind: 'text', hint: '节点 HTTP 服务端口' },
      { key: 'cors', label: 'CORS 允许来源', kind: 'text', hint: '逗号分隔，留空即允许所有来源' },
      { key: 'trusted-proxies', label: '可信代理', kind: 'text', hint: '逗号分隔的 IP/CIDR，仅这些来源的 X-Forwarded-For 被信任' },
      { key: 'gh-proxy', label: 'GitHub 代理', kind: 'text', hint: 'OTA 下载加速前缀，可留空' },
      { key: 'single-stack', label: '单栈模式', kind: 'text', hint: 'ipv4 / ipv6，留空为双栈' },
    ],
  },
  {
    key: 'resolve',
    title: '查询与解析',
    desc: 'DNS 服务器与私网地址拦截，改完即生效。',
    fields: [
      { key: 'dns-server', label: 'DNS 服务器', kind: 'text', hint: '留空用系统默认' },
      { key: 'dnssec-server', label: 'DNSSEC 服务器', kind: 'text', hint: '留空用系统默认' },
      { key: 'ipdb', label: '本地 IP 库', kind: 'bool', hint: '开启后 location / asn 用本地 ipdb，改动需重启' },
      { key: 'block-private-ips', label: '拦截私网地址', kind: 'bool', hint: '开启后拒绝探测内网 / 回环地址（SSRF 防护）' },
    ],
  },
  {
    key: 'report',
    title: '统计上报',
    desc: '节点把拨测明细与统计推给中间件；走 WS 时地址可留空，关闭总开关则两条通道都不上报。',
    fields: [
      { key: 'report-enabled', label: '启用上报', kind: 'bool', hint: '缺省开；关闭后 HTTP 与 WS 都不再上报，热生效' },
      { key: 'report-url', label: '上报地址', kind: 'text', hint: 'HTTP 上报目标，如 http://中间件:8091/report' },
      { key: 'report-token', label: '上报 Token', kind: 'secret', hint: '受远端保护，远端配置永远不会覆盖它' },
      { key: 'report-interval-seconds', label: '上报间隔', kind: 'number', hint: '秒；上报 ticker 在启动时创建，改动需重启' },
    ],
  },
  {
    key: 'ws',
    title: 'WS 与节点身份',
    desc: '这条连接就是配置指令的通道；改 ws-url 会热切换连接，改 node-id / node-key 需重启。',
    fields: [
      { key: 'ws-url', label: 'WS 地址', kind: 'text', hint: '如 ws://中间件:8092/ws，支持多条（逗号分隔）' },
      { key: 'node-id', label: '节点标识', kind: 'text', hint: '必须与中间件里登记的标识一致' },
      { key: 'node-key', label: 'WS Key', kind: 'secret', hint: '中间件注册校验用的 key' },
    ],
  },
  {
    key: 'ops',
    title: '运维与资源',
    desc: 'OTA、访问日志与资源上限，除 access-token 外都是热生效。',
    fields: [
      { key: 'node-ota', label: '允许 OTA', kind: 'bool', hint: '关闭后节点拒绝远程升级指令' },
      { key: 'access-log', label: '访问日志', kind: 'bool', hint: '逐请求打印访问日志' },
      { key: 'max-response-body', label: '响应体上限', kind: 'size', hint: '如 32MB；留空表示不限' },
      { key: 'memory-limit', label: '内存上限', kind: 'size', hint: '如 256MB；0 表示按 cgroup 自动探测' },
      { key: 'access-token', label: '管理面 Token', kind: 'secret', hint: '未配置时节点会关闭 HTTP 配置管理面（只能用 WS）' },
    ],
  },
]

export const REMOTE_FIELDS: Field[] = [
  { key: 'remote-config-url', label: '远端配置地址', kind: 'text', hint: '节点刷新时会从这里拉 JSON 覆盖本地配置' },
  { key: 'remote-ignore-config', label: '本地优先的键', kind: 'list', hint: '逗号分隔；这些键不会被远端覆盖' },
]

export const FIELDS: Field[] = GROUPS.flatMap((g) => g.fields)
export const FIELD_MAP: Record<string, Field> = Object.fromEntries(
  [...FIELDS, ...REMOTE_FIELDS].map((f) => [f.key, f]),
)

/** 字节数转人读单位；单节点模式回显 size 字段用。 */
export function humanBytes(n: number): string {
  if (!n) return '0'
  const units = ['B', 'KB', 'MB', 'GB']
  let i = 0
  let v = n
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${Number(v.toFixed(v >= 10 || i === 0 ? 0 : 1))} ${units[i]}`
}
