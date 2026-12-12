import { computed } from 'vue'
import { config } from '../../config/index'

// 节点池单条：与中间件 /nodes 返回、前端 config 节点池格式三者一致
export interface ApiNode {
  label: string
  id: string
  url: string
}

// 节点池：结构对齐 /nodes 的返回（APIBaseURL 三栈 + IPLocationAPI）
export interface NodePool {
  APIBaseURL: {
    IPv6: ApiNode[]
    IPv4: ApiNode[]
    DualStack: ApiNode[]
  }
  IPLocationAPI: ApiNode[]
}

// 全局共享的节点池。null = 未配置 NodeListAPI 或拉取失败，此时各页面回退到 config 里写死的节点池。
// 用 useState 而非普通模块变量：SSR 拿到的数据能随 payload 下发给客户端，水合时不重复请求。
export function useNodeList() {
  return useState<NodePool | null>('ipw-node-list', () => null)
}

// 页面消费入口：返回 DualStack / IPv4 / IPv6 三个 ref 常量。
// 优先取全局共享的远程节点池；未配置或拉取失败时回退到 config 里写死的节点池。
// 返回 computed 而非快照：远程数据晚到时页面也会自动更新。
export function useNodePool() {
  const pool = useNodeList()
  return {
    dualStackList: computed(() => pool.value?.APIBaseURL.DualStack ?? config.APIBaseURL.DualStack),
    ipv4List: computed(() => pool.value?.APIBaseURL.IPv4 ?? config.APIBaseURL.IPv4),
    ipv6List: computed(() => pool.value?.APIBaseURL.IPv6 ?? config.APIBaseURL.IPv6),
    ipLocationList: computed(() => pool.value?.IPLocationAPI ?? config.IPLocationAPI),
  }
}

// 唯一的远程拉取入口：由 SSR plugin（app/plugins/node-list.server.ts）调用一次。
// 未配置 NodeListAPI 直接跳过；某个中间件失败就试下一个；全失败则保持 null（页面用 config 兜底）。
export async function fetchNodeList() {
  const pool = useNodeList()
  if (pool.value) return // 已有数据（如客户端水合后从 payload 恢复），不再请求
  const endpoints = config.NodeListAPI
  if (!Array.isArray(endpoints) || endpoints.length === 0) return

  // 端点即完整接口地址（config.NodeListAPI），原样请求，不在代码里拼路径。
  // 并发拉取：某个端点挂起时不等它跑满超时，谁先返回有效数据就用谁。
  // 串行重试会让 SSR 首屏在端点全挂时累计等待 N×超时。
  const results = await Promise.allSettled(
    endpoints.map((url) => $fetch<NodePool>(url, { timeout: 1500 }))
  )
  for (const r of results) {
    if (r.status === 'fulfilled' && r.value?.APIBaseURL && Array.isArray(r.value.APIBaseURL.DualStack)) {
      pool.value = r.value
      return
    }
  }
  // 全失败：保持 null，页面回退 config
}
