// 统一请求封装：相对路径 + JWT Bearer 头 + JSON 错误提示。
export const TOKEN_KEY = 'admin_token'

export async function api<T = any>(path: string, options: RequestInit = {}): Promise<T> {
  const token = localStorage.getItem(TOKEN_KEY)
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(options.headers as Record<string, string> || {}),
  }
  if (token) headers.Authorization = `Bearer ${token}`
  const resp = await fetch(path, { ...options, headers })
  const data = await resp.json().catch(() => ({}))
  if (!resp.ok) {
    // 带上状态码与业务 code，调用方可据此判断是「向导已关闭」还是普通参数错误
    const err = new Error(data.error || `HTTP ${resp.status}`) as Error & { status?: number; code?: string }
    err.status = resp.status
    err.code = data.code
    throw err
  }
  return data as T
}
