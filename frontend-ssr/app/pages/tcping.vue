<script setup lang="ts">
// 工具说明正文随 SSR 一起产出：可索引内容不依赖客户端二次取数。
const { data: pageDoc } = await useAsyncData('tcping-page-doc', () =>
  $fetch('/api/markdown/tcping')
)
const doc = pageDoc.value

import { ogImageMeta, siteUrl } from '../../utils/seo'
import { ref, onMounted, computed } from 'vue'
import { useRoute } from 'vue-router'
import { config } from '../../config/index';
import { useNodePool } from '../composables/useNodeList';
import { useMiddlewareFetch } from '../../utils/middleware';
import { extractHost, withQuery } from '../../utils/tools';
import AdvancedOptions from '../components/AdvancedOptions.vue';

const route = useRoute()

useHead({
  title: `TCPing测试工具 | IPv4服务器端口连通性、丢包率与延迟检测 | ${config.siteName}`,
  meta: [
    { name: 'description', content: '专业的IPv4 TCPing测试工具,提供多节点TCP连通性检测服务,支持自定义端口测试,实时检测服务器丢包率、平均延迟、最大最小响应时间,帮助运维人员快速诊断服务器网络质量,确保服务稳定运行' },
    { property: 'og:title', content: 'TCPing测试工具 - IPv4服务器连通性与延迟检测' },
    { property: 'og:description', content: '多节点TCPing测试,检测服务器连通性、丢包率与响应延迟' },
    ...ogImageMeta,
    { property: 'og:type', content: 'website' },
  ],
  script: [
    {
      key: 'tcping-jsonld',
      type: 'application/ld+json',
      innerHTML: JSON.stringify({
        '@context': 'https://schema.org',
        '@type': 'WebApplication',
        name: 'IPv4 TCPing连通性测试工具',
        description: '专业的IPv4 TCPing测试工具，多节点检测服务器连通性和延迟，支持自定义端口测试，提供丢包率、平均延迟、最大最小响应时间等数据。',
        url: siteUrl('tcping'),
        applicationCategory: 'DeveloperApplication',
        operatingSystem: 'Web',
        offers: {
          '@type': 'Offer',
          price: '0',
          priceCurrency: 'CNY'
        },
        provider: {
          '@type': 'Organization',
          name: config.siteName
        }
      })
    }
  ]
});

interface TCPingStats {
  ip: string
  port: string
  sent: number
  success: number
  loss_rate: number
  max_rtt: number
  min_rtt: number
  avg_rtt: number
}

interface TCPingResponse {
  ipv4?: TCPingStats
  ipv6?: TCPingStats
}

interface ServerConfig {
  id: string
  label: string
  url: string
}

interface ServerResult {
  label: string
  loading: boolean
  error: string
  ipv4?: TCPingStats
  ipv6?: TCPingStats
}

const tmpDomain = ref('www.zakoflare.com')
const port = ref('80')
const loading = ref(false)
const serverResults = ref<ServerResult[]>([])
// 高级选项（dns4 / resolve / resolve4）：用户填了才拼进请求
const adv = ref<InstanceType<typeof AdvancedOptions> | null>(null)
// 查询序号：连续点击时旧查询的结果不允许写入新查询的结果表
let queryId = 0

// 页面内常量：优先远程 NodeList（useState 全局共享），未配置/失败回退 config
const { dualStackList, ipv4List } = useNodePool()

const allServers = [
  ...dualStackList.value.map((s: ServerConfig) => ({ ...s, type: 'DualStack' })),
  ...ipv4List.value.map((s: ServerConfig) => ({ ...s, type: 'IPv4' }))
];

const tcpingFetches = allServers.map((server) => {
  const url = computed(() => withQuery("/middleware/" + server.id + "/tcping/" + encodeURIComponent(extractHost(tmpDomain.value)) + "?port=" + encodeURIComponent(port.value) + "&version=ipv4", adv.value?.query() ?? {}));
  const { data, error: fetchError, execute } = useMiddlewareFetch<TCPingResponse>(url, {
    immediate: false,
    watch: false,
  });
  return { label: server.label, data, error: fetchError, execute };
});

function initServerResults() {
  const results: ServerResult[] = []

  // 与 allServers 顺序保持一致：DualStack → IPv4
  dualStackList.value.forEach((server: ServerConfig) => {
    results.push({
      label: server.label,
      loading: false,
      error: ''
    })
  })
  
  ipv4List.value.forEach((server: ServerConfig) => {
    results.push({
      label: server.label,
      loading: false,
      error: ''
    })
  })
  
  serverResults.value = results
}

function TCPingAll() {
  const host = extractHost(tmpDomain.value)
  if (!host) return

  loading.value = true

  const id = ++queryId

  serverResults.value.forEach((result) => {
    result.loading = true
    result.error = ''
    result.ipv4 = undefined
    result.ipv6 = undefined
  })

  const promises = tcpingFetches.map(async (fetch, index) => {
    try {
      await fetch.execute();
      if (id !== queryId) return
      const result = serverResults.value[index];
      if (result) {
        // execute() 不会抛错，失败以 error.value 为准（否则故障节点渲染成 '-'）
        if (fetch.error.value) {
          result.error = (fetch.error.value as any)?.message || '请求失败';
        } else {
          result.ipv4 = fetch.data.value?.ipv4;
          result.ipv6 = fetch.data.value?.ipv6;
        }
      }
    } catch (err) {
      console.error(err);
      const result = serverResults.value[index];
      if (result) {
        result.error = (err as any)?.message || '请求失败';
      }
    } finally {
      const result = serverResults.value[index];
      if (result && id === queryId) {
        result.loading = false;
      }
    }
  })

  Promise.all(promises).finally(function () {
    if (id === queryId) {
      loading.value = false
    }
  })
}

onMounted(() => {
  initServerResults()
  const urlParam = route.query.site as string
  if (urlParam) {
    tmpDomain.value = urlParam
    TCPingAll()
  }
})
</script>

<template>
  <div class="title">
    <header>
      <h1>IPv4 TCPing 测试</h1>
      <p>多节点 TCPing 测试，检测服务器连通性和延迟</p>
    </header>
  </div>
  <div class="content">
    <div class="one-line">
      <el-input 
        v-model="tmpDomain" 
        placeholder="请输入域名（如：example.com）"
        clearable
      />
      <el-input 
        v-model="port" 
        placeholder="端口号（默认 80）"
        clearable
        style="width: 200px;"
      />
      <el-button 
        @click="TCPingAll()" 
        type="primary" 
        :loading="loading"
      >
        开始测试
      </el-button>
    </div>

    <AdvancedOptions ref="adv" stack="ipv4" />

    <div class="result-section">
      <table class="result-table">
        <thead>
          <tr>
            <th class="table-header">服务器</th>
            <th class="table-header">解析 IP</th>
            <th class="table-header">发送包</th>
            <th class="table-header">接收包</th>
            <th class="table-header">丢包率(%)</th>
            <th class="table-header">最长时间(ms)</th>
            <th class="table-header">最短时间(ms)</th>
            <th class="table-header">平均时间(ms)</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="(server, index) in serverResults" :key="index">
            <tr v-if="server.ipv4">
              <td class="table-label">{{ server.label }}</td>
              <td class="table-value">{{ server.ipv4?.ip || '-' }}</td>
              <td class="table-value">{{ server.ipv4?.sent }}</td>
              <td class="table-value">{{ server.ipv4?.success }}</td>
              <td class="table-value">
                <span :class="(server.ipv4?.loss_rate ?? 0) > 0 ? 'loss-warning' : 'loss-ok'">
                  {{ server.ipv4?.loss_rate?.toFixed(1) ?? '-' }}
                </span>
              </td>
              <td class="table-value">{{ server.ipv4?.max_rtt?.toFixed(2) ?? '-' }}</td>
              <td class="table-value">{{ server.ipv4?.min_rtt?.toFixed(2) ?? '-' }}</td>
              <td class="table-value">{{ server.ipv4?.avg_rtt?.toFixed(2) ?? '-' }}</td>
            </tr>
            <tr v-else-if="server.loading">
              <td class="table-label">{{ server.label }}</td>
              <td class="table-value" colspan="7">加载中...</td>
            </tr>
            <tr v-else-if="server.error">
              <td class="table-label">{{ server.label }}</td>
              <td class="table-value error-text" colspan="7">{{ server.error }}</td>
            </tr>
            <tr v-else>
              <td class="table-label">{{ server.label }}</td>
              <td class="table-value" colspan="7">-</td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>

  <div v-if="doc" class="markdown">
    <div v-html="doc"></div>
  </div>
  </div>
</template>

<style scoped>
@import "../style.css";
@import "../../assets/css/tool-common.css";

/* 本页行是双输入框（420×2 + 按钮 165 + 间距 ≈ 1035px），换行点远高于通用阈值的
   615px：容器低于 1050px（≈自然换行点）时换行元素铺满整行，消除中间的夹缝区。 */
@container (max-width: 1050px) {
  .el-input,
  .el-button {
    width: 100% !important;
    margin-right: 0 !important;
  }

  .el-input {
    margin-bottom: 10px;
  }
}

.el-menu--horizontal > .el-menu-item:nth-child(1) {
  margin-right: auto;
}

.result-table .table-label {
  width: 200px;
}

.error-text {
  color: #F56C6C;
}
</style>

<style>
:root {
  --el-color-primary: #299764;
}

html.dark {
  --el-color-primary: #299764;
}

.el-icon {
  font-size: 1.3em;
}
</style>
