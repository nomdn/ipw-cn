<script setup lang="ts">
// 节点拨测结果的结构化渲染：后端 /admin/probes/dispatch 返回的 result 是按 apiType
// 各不相同的 JSON 对象，这里按类型摊成表格 / 字段列表，避免把一坨原始 JSON 塞给用户。
// 字段口径与 frontend-ssr 各工具页一致；样式沿用控制台的 shadcn 灰阶，不带工具站配色。
import { computed } from 'vue'

const props = defineProps<{
  apiType: string
  result: any
}>()

// 双栈返回体（detail / tcping / ssl）：{ ipv4: {...}, ipv6: {...} }。
const stacks = computed(() => [
  { key: 'ipv4', label: 'IPv4', data: props.result?.ipv4 },
  { key: 'ipv6', label: 'IPv6', data: props.result?.ipv6 },
].filter((s) => s.data && typeof s.data === 'object'))

function fmtTime(ms?: number | null): string {
  if (ms == null || typeof ms !== 'number' || !isFinite(ms) || ms <= 0) return '—'
  return ms < 1000 ? `${ms.toFixed(2)} ms` : `${(ms / 1000).toFixed(2)} s`
}
function fmtSpeed(v?: number | null): string {
  return v == null || typeof v !== 'number' || !isFinite(v) ? '—' : `${v.toFixed(2)} KB/s`
}
function fmtSize(v?: number | null): string {
  if (v == null || typeof v !== 'number' || !isFinite(v)) return '—'
  if (v < 1024) return `${v} B`
  if (v < 1024 * 1024) return `${(v / 1024).toFixed(2)} KB`
  return `${(v / 1024 / 1024).toFixed(2)} MB`
}
function fmtRtt(v?: number | null): string {
  return v == null || typeof v !== 'number' || !isFinite(v) || v < 0 ? '—' : `${v.toFixed(2)} ms`
}
function fmtDate(v?: string | null): string {
  if (!v) return '—'
  const d = new Date(v)
  return isNaN(d.getTime()) ? v : d.toLocaleString('zh-CN', { hour12: false })
}
function fmtVal(v: any): string {
  if (v == null || v === '') return '—'
  if (Array.isArray(v)) return v.length ? v.join('、') : '—'
  if (typeof v === 'boolean') return v ? '是' : '否'
  return String(v)
}
function statusTone(code?: number): string {
  if (!code) return 'text-muted-foreground'
  if (code >= 200 && code < 300) return 'text-foreground'
  if (code >= 300 && code < 400) return 'text-amber-600'
  return 'text-destructive'
}

// WHOIS：未注册 / 该 TLD 不公开查询时，节点会把各字段解析成空值，raw 里才是「No match for …」。
// 这里判断是否真有数据，避免把一堆「—」当成渲染成功。
const WHOIS_NO_MATCH = /no match for|no data found|no entries found|domain not found|no object found|nothing found|not found in database/i
const whoisRaw = computed(() => (props.apiType === 'whois' ? String(props.result?.raw || '') : ''))
const whoisHasData = computed(() => {
  const r = props.result
  if (props.apiType !== 'whois' || !r || typeof r !== 'object') return false
  return Boolean(
    r.registrar?.name || r.registrar?.ianaId ||
    r.registrant?.name || r.registrant?.org || r.registrant?.email ||
    (Array.isArray(r.status) && r.status.length) ||
    (Array.isArray(r.nameservers) && r.nameservers.length) ||
    r.dates?.registration || r.dates?.expiration || r.dates?.lastChanged,
  )
})
const whoisNoMatch = computed(() => !whoisHasData.value && (!whoisRaw.value || WHOIS_NO_MATCH.test(whoisRaw.value)))

// location 是多源 map[string]any，每个源一个子对象：{ lemondb: {...}, bilibili: {...} }。
// location 与 asn 都是「多源 map[string]any」：每个源要么是对象，要么是未加载的错误字符串。
// 只显示对象源，错误串归到一行汇总，避免把「error: xxx not loaded」铺满整屏。
const SOURCE_LABELS: Record<string, string> = {
  lemondb: 'LemonDB', lemondb_asn: 'LemonDB ASN', bilibili: 'Bilibili', ip2region: 'Ip2Region',
  ip2location: 'IP2Location', ip2location_asn: 'IP2Location ASN', maxmind: 'MaxMind',
  maxmind_asn: 'MaxMind ASN', geolite2_asn: 'GeoLite2 ASN', dbip: 'DB-IP', dbip_asn: 'DB-IP ASN',
  geocn: '纯真', ipinfo: 'IPInfo', whois: 'WHOIS',
}
const locationSources = computed(() => sourceView('location'))
const asnSources = computed(() => sourceView('asn'))
const asnWhois = computed(() => props.apiType === 'asn' && props.result?.whois && typeof props.result.whois === 'object' ? props.result.whois : null)

function sourceView(type: string) {
  if (props.apiType !== type || !props.result || typeof props.result !== 'object') return []
  const objects: { key: string; data: Record<string, any> }[] = []
  const errors: string[] = []
  for (const [key, v] of Object.entries(props.result)) {
    if (key === 'ip' || key === 'whois' || v == null || v === '') continue
    if (v && typeof v === 'object' && !Array.isArray(v)) objects.push({ key, data: v as Record<string, any> })
    else errors.push(`${SOURCE_LABELS[key] || key}: ${String(v)}`)
  }
  return [{ objects, errors }]
}
const LOCATION_FIELDS = [
  ['country', '国家'], ['administrative_area', '省/州'], ['city', '城市'], ['district', '区县'],
  ['isp', '运营商'], ['type', '类型'], ['as', 'AS 名'], ['country_code', '国家码'],
  ['latitude', '纬度'], ['longitude', '经度'], ['division_code', '行政区划码'],
]
const ASN_FIELDS = [['asn', 'ASN'], ['as', 'AS 名'], ['org', '组织'], ['error', '错误']]
</script>

<template>
  <div class="probe-result text-xs">
    <!-- TCPing：双栈 × 丢包 / RTT 汇总 -->
    <template v-if="apiType === 'tcping'">
      <div v-for="s in stacks" :key="s.key" class="mb-2 last:mb-0">
        <div class="mb-1 font-medium text-muted-foreground">{{ s.label }} · {{ s.data.ip || '—' }}:{{ s.data.port || '—' }}</div>
        <div class="grid grid-cols-4 gap-x-4 gap-y-1 rounded-md border bg-muted/20 px-3 py-2">
          <span>发送 <b class="font-mono font-normal">{{ s.data.sent ?? '—' }}</b></span>
          <span>接收 <b class="font-mono font-normal">{{ s.data.success ?? '—' }}</b></span>
          <span>丢包率 <b class="font-mono font-normal" :class="(s.data.loss_rate || 0) > 0 ? 'text-amber-600' : ''">{{ s.data.loss_rate != null ? `${Number(s.data.loss_rate).toFixed(1)}%` : '—' }}</b></span>
          <span>平均 <b class="font-mono font-normal">{{ fmtRtt(s.data.avg_rtt) }}</b></span>
          <span>最短 <b class="font-mono font-normal">{{ fmtRtt(s.data.min_rtt) }}</b></span>
          <span>最长 <b class="font-mono font-normal">{{ fmtRtt(s.data.max_rtt) }}</b></span>
        </div>
      </div>
    </template>

    <!-- HTTP 拨测：双栈 × 状态码 / 各阶段耗时 / 页面体积 -->
    <template v-else-if="apiType === 'detail'">
      <div v-for="s in stacks" :key="s.key" class="mb-2 last:mb-0">
        <div class="mb-1 font-medium text-muted-foreground">{{ s.label }} · 解析 {{ fmtVal(s.data.host_record) }}</div>
        <div class="grid grid-cols-2 gap-x-4 gap-y-1 rounded-md border bg-muted/20 px-3 py-2 sm:grid-cols-3">
          <span>HTTP <b class="font-mono font-normal" :class="statusTone(s.data.http_status_code)">{{ s.data.http_status_code || '—' }}</b></span>
          <span>HTTPS <b class="font-mono font-normal" :class="statusTone(s.data.https_status_code)">{{ s.data.https_status_code || '—' }}</b></span>
          <span>可达 <b class="font-normal">{{ fmtVal(s.data.is_reachable) }}</b></span>
          <span>DNS <b class="font-mono font-normal">{{ fmtTime(s.data.dns_lookup_time) }}</b></span>
          <span>TCP <b class="font-mono font-normal">{{ fmtTime(s.data.tcp_connect_time) }}</b></span>
          <span>连接 <b class="font-mono font-normal">{{ fmtTime(s.data.http_connect_time) }}</b></span>
          <span>首字节 <b class="font-mono font-normal">{{ fmtTime(s.data.first_byte_time) }}</b></span>
          <span>总耗时 <b class="font-mono font-normal">{{ fmtTime(s.data.total_time) }}</b></span>
          <span>大小 <b class="font-mono font-normal">{{ fmtSize(s.data.page_size) }}</b></span>
        </div>
      </div>
    </template>

    <!-- SSL：双栈 × 证书主体 / 颁发者 / 有效期 -->
    <template v-else-if="apiType === 'ssl'">
      <div v-for="s in stacks" :key="s.key" class="mb-2 last:mb-0">
        <div class="mb-1 flex flex-wrap items-center gap-2 font-medium text-muted-foreground">
          <span>{{ s.label }}</span>
          <span v-if="s.data.is_expired" class="text-destructive">已过期</span>
          <span v-if="s.data.is_reachable === false" class="text-destructive">不可达</span>
        </div>
        <div class="space-y-1 rounded-md border bg-muted/20 px-3 py-2">
          <div>域名 <b class="font-mono font-normal">{{ fmtVal(s.data.domain) }}</b> · CN <b class="font-mono font-normal">{{ fmtVal(s.data.subject_common_name) }}</b></div>
          <div>颁发者 <b class="font-normal">{{ fmtVal(s.data.issuer_organization) }}</b> · {{ fmtVal(s.data.issuer_common_name) }}</div>
          <div>有效期 <b class="font-mono font-normal">{{ fmtDate(s.data.cert_start_time) }}</b> → <b class="font-mono font-normal">{{ fmtDate(s.data.cert_end_time) }}</b>（剩余 {{ s.data.cert_validity_days ?? '—' }} 天）</div>
          <div v-if="s.data.san?.length">SAN <span class="break-all font-mono text-muted-foreground">{{ s.data.san.join('、') }}</span></div>
          <div class="text-muted-foreground">HTTP {{ s.data.http_version || '—' }} · 状态 <span :class="statusTone(s.data.https_status_code)">{{ s.data.https_status_code || '—' }}</span> · 耗时 {{ fmtTime(s.data.total_time) }}</div>
        </div>
      </div>
    </template>

    <!-- SpeedTest：单结果 -->
    <template v-else-if="apiType === 'speed'">
      <div class="space-y-1 rounded-md border bg-muted/20 px-3 py-2">
        <div>解析 <b class="font-mono font-normal">{{ fmtVal(result?.host_record) }}</b> · 版本 {{ fmtVal(result?.version) }} · HTTPS <b :class="statusTone(result?.https_status_code)">{{ result?.https_status_code || '—' }}</b></div>
        <div class="grid grid-cols-2 gap-x-4 gap-y-1 sm:grid-cols-3">
          <span>DNS <b class="font-mono font-normal">{{ fmtTime(result?.dns_lookup_time) }}</b></span>
          <span>TCP <b class="font-mono font-normal">{{ fmtTime(result?.tcp_connect_time) }}</b></span>
          <span>连接 <b class="font-mono font-normal">{{ fmtTime(result?.http_connect_time) }}</b></span>
          <span>首字节 <b class="font-mono font-normal">{{ fmtTime(result?.first_byte_time) }}</b></span>
          <span>总耗时 <b class="font-mono font-normal">{{ fmtTime(result?.total_time) }}</b></span>
          <span>下载 <b class="font-mono font-normal">{{ fmtSpeed(result?.download_speed) }}</b></span>
          <span>大小 <b class="font-mono font-normal">{{ fmtSize(result?.page_size) }}</b></span>
        </div>
        <div v-if="result?.message" class="text-muted-foreground">{{ result.message }}</div>
      </div>
    </template>

    <!-- DNS 查询 -->
    <template v-else-if="apiType === 'dns'">
      <div class="space-y-1 rounded-md border bg-muted/20 px-3 py-2">
        <div>域名 <b class="font-mono font-normal">{{ fmtVal(result?.domain) }}</b> · Rcode <b class="font-mono font-normal">{{ result?.rcode ?? '—' }} {{ fmtVal(result?.rcode_text) }}</b> · TTL {{ result?.ttl ?? '—' }} · 耗时 {{ fmtTime(result?.duration) }}</div>
        <div v-if="result?.record?.length">
          <div v-for="(rec, i) in result.record" :key="i" class="break-all font-mono text-muted-foreground">{{ rec }}</div>
        </div>
        <div v-else class="text-muted-foreground">无记录</div>
      </div>
    </template>

    <!-- DNSSEC -->
    <template v-else-if="apiType === 'dnssec'">
      <div class="space-y-1 rounded-md border bg-muted/20 px-3 py-2">
        <div>域名 <b class="font-mono font-normal">{{ fmtVal(result?.domain) }}</b> · 启用 <b class="font-normal">{{ fmtVal(result?.enabled) }}</b> · 验证 <b class="font-normal">{{ fmtVal(result?.valid) }}</b> · 耗时 {{ fmtTime(result?.duration) }}</div>
        <div class="text-muted-foreground">RRSIG {{ fmtVal(result?.has_rrsig) }} · DNSKEY {{ fmtVal(result?.has_dnskey) }} · DS {{ fmtVal(result?.has_ds) }} · 算法 {{ result?.algorithm ?? '—' }} · KeyTag {{ result?.key_tag ?? '—' }}</div>
        <div v-if="result?.validation" class="text-muted-foreground">{{ result.validation }}</div>
      </div>
    </template>

    <!-- WHOIS -->
    <template v-else-if="apiType === 'whois'">
      <div class="space-y-1 rounded-md border bg-muted/20 px-3 py-2">
        <div>
          域名 <b class="font-mono font-normal">{{ fmtVal(result?.domain) }}</b>
          <span v-if="result?.whoisServer"> · 服务器 {{ fmtVal(result.whoisServer) }}</span>
        </div>

        <template v-if="whoisHasData">
          <div v-if="result?.status?.length">状态 <span class="text-muted-foreground">{{ result.status.join('、') }}</span></div>
          <div v-if="result?.registrar?.name || result?.registrar?.ianaId">
            注册商 <b class="font-normal">{{ fmtVal(result?.registrar?.name) }}</b><span v-if="result?.registrar?.ianaId" class="text-muted-foreground"> · IANA ID {{ result.registrar.ianaId }}</span>
          </div>
          <div v-if="result?.registrant?.name || result?.registrant?.org || result?.registrant?.email">
            注册人 <b class="font-normal">{{ fmtVal(result?.registrant?.name) }}</b><span v-if="result?.registrant?.org" class="text-muted-foreground"> · 组织 {{ result.registrant.org }}</span><span v-if="result?.registrant?.email" class="text-muted-foreground"> · 邮箱 {{ result.registrant.email }}</span>
          </div>
          <div v-if="result?.nameservers?.length">NS <span class="break-all font-mono text-muted-foreground">{{ result.nameservers.join('、') }}</span></div>
          <div v-if="result?.dates?.registration || result?.dates?.lastChanged || result?.dates?.expiration" class="text-muted-foreground">
            注册 {{ fmtDate(result?.dates?.registration) }} · 更新 {{ fmtDate(result?.dates?.lastChanged) }} · 过期 {{ fmtDate(result?.dates?.expiration) }}
          </div>
        </template>

        <div v-else class="space-y-0.5">
          <div class="text-muted-foreground">
            {{ result?.error ? '查询失败：' + result.error
              : whoisNoMatch ? 'WHOIS 库里没有该域名的条目，通常表示未注册，或此 TLD 不提供公开查询。'
              : '返回体里没有可解析的注册信息，展开下方原始响应查看。' }}
          </div>
        </div>

        <details v-if="whoisRaw" class="text-muted-foreground">
          <summary class="cursor-pointer select-none">原始响应（{{ whoisRaw.length }} 字符）</summary>
          <pre class="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded border bg-background/60 p-2 font-mono text-[11px]">{{ whoisRaw }}</pre>
        </details>
      </div>
    </template>

    <!-- ASN：多源 map + whois 子对象 -->
    <template v-else-if="apiType === 'asn'">
      <div class="space-y-1.5">
        <div v-if="asnWhois" class="rounded-md border bg-muted/20 px-3 py-2">
          <div class="mb-1 font-medium text-muted-foreground">WHOIS</div>
          <div><b class="font-mono font-normal">{{ fmtVal(asnWhois.asNumber) }}</b> · {{ fmtVal(asnWhois.asName) }} · {{ fmtVal(asnWhois.country) }}</div>
          <div>组织 <b class="font-normal">{{ fmtVal(asnWhois.orgName) }}</b> · ID {{ fmtVal(asnWhois.orgId) }}</div>
          <div class="text-muted-foreground">注册 {{ fmtVal(asnWhois.regDate) }} · 更新 {{ fmtVal(asnWhois.updated) }} · Abuse {{ fmtVal(asnWhois.abuseName) }} / {{ fmtVal(asnWhois.abuseEmail) }}</div>
          <div v-if="asnWhois.error" class="text-destructive">{{ asnWhois.error }}</div>
        </div>
        <template v-for="group in asnSources" :key="'asn'">
          <div v-for="src in group.objects" :key="src.key" class="rounded-md border bg-muted/20 px-3 py-2">
            <div class="mb-1 font-medium text-muted-foreground">{{ SOURCE_LABELS[src.key] || src.key }}</div>
            <div class="flex flex-wrap gap-x-4 gap-y-0.5">
              <template v-for="[field, label] in ASN_FIELDS" :key="field">
                <span v-if="src.data[field] != null && src.data[field] !== ''">{{ label }} <b class="font-mono font-normal">{{ fmtVal(src.data[field]) }}</b></span>
              </template>
            </div>
          </div>
          <div v-if="group.errors.length" class="rounded-md border bg-muted/20 px-3 py-2 text-muted-foreground">{{ group.errors.join(' · ') }}</div>
        </template>
        <div v-if="!asnWhois && !asnSources.length" class="rounded-md border bg-muted/20 px-3 py-2 text-muted-foreground">无 ASN 数据</div>
      </div>
    </template>

    <!-- IP 归属地：多源 map -->
    <template v-else-if="apiType === 'location'">
      <div v-if="locationSources.length" class="space-y-1.5">
        <template v-for="group in locationSources" :key="'loc'">
          <div v-for="src in group.objects" :key="src.key" class="rounded-md border bg-muted/20 px-3 py-2">
            <div class="mb-1 font-medium text-muted-foreground">{{ SOURCE_LABELS[src.key] || src.key }}</div>
            <div class="grid grid-cols-2 gap-x-4 gap-y-0.5 sm:grid-cols-3">
              <template v-for="[field, label] in LOCATION_FIELDS" :key="field">
                <span v-if="src.data[field] != null && src.data[field] !== ''">{{ label }} <b class="font-mono font-normal">{{ fmtVal(src.data[field]) }}</b></span>
              </template>
            </div>
          </div>
          <div v-if="group.errors.length" class="rounded-md border bg-muted/20 px-3 py-2 text-muted-foreground">{{ group.errors.join(' · ') }}</div>
        </template>
      </div>
      <div v-else class="rounded-md border bg-muted/20 px-3 py-2 text-muted-foreground">无归属地数据</div>
    </template>

    <!-- 兜底：未知类型按 key-value 摊开 -->
    <template v-else>
      <div class="space-y-0.5 rounded-md border bg-muted/20 px-3 py-2">
        <div v-for="(v, k) in result" :key="String(k)" class="flex gap-2">
          <span class="shrink-0 text-muted-foreground">{{ k }}</span>
          <span class="break-all font-mono">{{ fmtVal(v) }}</span>
        </div>
      </div>
    </template>
  </div>
</template>
