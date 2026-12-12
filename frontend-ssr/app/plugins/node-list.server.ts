// 远程节点池预取：SSR 阶段拉一次并写进 useState，随 payload 下发给客户端。
//
// 为什么不放在页面的 onMounted：各页面在 setup 里就用 dualStackList.value 等
// 快照建好了服务器列表（allServers / apiList / fetches），这些数据晚到也不会重建。
// 放在 plugin 里，页面 setup 执行时读到的就是最终结果，无需把每个页面改成响应式重建。
//
// 未配置 NodeListAPI 或所有端点拉取失败时保持 null，页面自动回退到 config 写死的节点池。
import { fetchNodeList } from '../composables/useNodeList'

export default defineNuxtPlugin(async () => {
  await fetchNodeList()
})
