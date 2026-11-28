// 节点运维数据：单节点页与批量页共用同一套类型、格式化与接口封装。
import { api } from '../api'

export type OpsTask = {
  id: string
  nodeId: string
  kind: 'ota' | 'restart'
  channel: 'ws' | 'http'
  stage: string
  ok: boolean
  error?: string
  note?: string
  fromVersion?: string
  toVersion?: string
  startedAt: number
  updatedAt: number
  done: boolean
}

export type OpsInfo = {
  nodeId: string
  label: string
  url: string
  ws: boolean
  online: boolean
  status: 'online' | 'offline' | 'idle'
  channel: 'ws' | 'http' | ''
  version: string
  versionAt?: number
  capabilities: string[]
  supports: Record<string, boolean>
  connectedAt?: number
  connectionUptimeSeconds: number
  processUptimeSeconds: number
  processStartedAt?: number
  lastSeen?: number
  connects: number
  disconnects: number
  firstConnectedAt?: number
  lastConnectedAt?: number
  lastDisconnectedAt?: number
  tasks: OpsTask[]
}

/**
 * 批量页的唯一数据源。nodeIds 为空表示全部节点；
 * light=true 跳过服务端对离线 HTTP 节点的 /info 抓取，轮询时用。
 */
export async function fetchNodeOpsOverview(opts: { nodeIds?: string[]; light?: boolean } = {}): Promise<OpsInfo[]> {
  const p = new URLSearchParams()
  if (opts.nodeIds?.length) p.set('nodeIds', opts.nodeIds.join(','))
  if (opts.light) p.set('light', '1')
  const qs = p.toString()
  const r = await api<{ nodes: OpsInfo[]; count: number }>(`/admin/node-ops/overview${qs ? `?${qs}` : ''}`)
  return r.nodes ?? []
}

export const NODE_STATUS: Record<string, { label: string; dot: string }> = {
  online: { label: '在线', dot: 'bg-[var(--status-2xx)]' },
  offline: { label: '离线', dot: 'bg-[var(--status-5xx)]' },
  idle: { label: '无观测', dot: 'bg-muted-foreground/40' },
}

export const STAGE_LABEL: Record<string, string> = {
  sending: '下发中',
  accepted: '已受理',
  dispatched: '已下发',
  downloading: '下载中',
  verifying: '校验中',
  installing: '安装中',
  restarting: '重启中',
  reconnected: '已重连',
  failed: '失败',
}

export function stageLabel(t: OpsTask | null | undefined): string {
  if (!t) return '—'
  return STAGE_LABEL[t.stage] ?? t.stage ?? '—'
}

export function statusOf(s?: string) {
  return NODE_STATUS[s ?? 'idle'] ?? NODE_STATUS.idle
}

export function fmtDuration(sec: number): string {
  if (!sec || sec < 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${d} 天 ${h} 小时`
  if (h > 0) return `${h} 小时 ${m} 分`
  if (m > 0) return `${m} 分 ${sec % 60} 秒`
  return `${sec} 秒`
}

export function fmtTime(ms?: number): string {
  if (!ms) return '—'
  const d = new Date(ms)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

export function ago(ms?: number): string {
  if (!ms) return '—'
  const diff = Math.max(0, Date.now() - ms) / 1000
  if (diff < 60) return `${Math.floor(diff)} 秒前`
  if (diff < 3600) return `${Math.floor(diff / 60)} 分钟前`
  if (diff < 86400) return `${Math.floor(diff / 3600)} 小时前`
  return `${Math.floor(diff / 86400)} 天前`
}
