// 节点池顺序：拖拽调整 → 落库 sort_order → 重建转发池。
//
// 为什么顺序有意义：转发时若首选节点失败，中间件会按数组顺序继续试后面的节点，
// 所以数组顺序就是优先级；/nodes 输出与「节点池导出」也直接复用这个顺序。
// 注意三个栈（DualStack / IPv4 / IPv6）是分开的池，跨栈的前后关系不影响结果，
// 只有同一栈内的相对顺序才决定谁先被尝试。
import { ref } from 'vue'
import { api } from '../api'
import { useStats } from '../useStats'

/** 顺序提示文案：放在列表页排序区顶部。 */
export const NODE_ORDER_TIP =
  '拖动行调整顺序：同一协议栈内，排在前面的节点先被尝试，失败后自动按顺序切到下一个；第一行也是各页面默认使用的节点。跨栈拖动不影响结果。'

/** 保存完整顺序。后端要求提交全部节点，少传会直接拒绝，防止漏掉的节点插进新顺序中间。 */
export async function saveNodeOrder(ids: string[]) {
  await api('/admin/nodes/order', {
    method: 'POST',
    body: JSON.stringify({ ids }),
  })
}

/** 把 from 处的元素移动到 to 处，返回新数组（不改原数组）。越界或原地不动时返回原数组。 */
export function moveItem<T>(list: T[], from: number, to: number): T[] {
  if (from === to || from < 0 || to < 0 || from >= list.length || to >= list.length) return list
  const next = list.slice()
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item)
  return next
}

/**
 * 拖拽排序状态机：节点列表页用。
 *
 * 采用原生 HTML5 drag & drop，不引入拖拽库——这套交互就三个事件，
 * 加依赖反而要连带处理主题与包体积。拖完立即保存（乐观更新），失败回滚并提示。
 */
export function useNodeOrder() {
  const { nodes, load } = useStats()

  const dragFrom = ref(-1)
  const dragOver = ref(-1)
  const saving = ref(false)
  const error = ref('')

  function reset() {
    dragFrom.value = -1
    dragOver.value = -1
  }

  function onDragStart(index: number, e: DragEvent) {
    if (saving.value) {
      e.preventDefault()
      return
    }
    dragFrom.value = index
    if (e.dataTransfer) {
      e.dataTransfer.effectAllowed = 'move'
      // Firefox 必须先写 data 才会真的开始拖拽，值本身不用
      e.dataTransfer.setData('text/plain', String(index))
    }
  }

  function onDragOver(index: number, e: DragEvent) {
    if (dragFrom.value < 0) return
    // 不 preventDefault 就不会触发 drop，浏览器会把这里当成「不可放置」
    e.preventDefault()
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'
    dragOver.value = index
  }

  async function onDrop(index: number) {
    const from = dragFrom.value
    reset()
    if (from < 0 || from === index) return

    const before = nodes.value
    const next = moveItem(before, from, index)
    if (next === before) return

    // 先动界面再落库：拖完立刻看到结果，失败再回滚
    nodes.value = next
    saving.value = true
    error.value = ''
    try {
      await saveNodeOrder(next.map((n) => n.id))
      // 静默重拉一次，以服务端返回的 sort_order 为准（排序稳定、不会与本地副本长期漂移）
      void load(true)
    } catch (e) {
      nodes.value = before
      error.value = (e as Error)?.message || '保存节点顺序失败'
    } finally {
      saving.value = false
    }
  }

  return { nodes, dragFrom, dragOver, saving, error, onDragStart, onDragOver, onDrop, reset }
}
