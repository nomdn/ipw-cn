<script setup lang="ts">
// 工具说明正文随 SSR 一起产出：可索引内容不依赖客户端二次取数。
const { data: pageDoc } = await useAsyncData('ipv6speedtest-page-doc', () =>
  $fetch('/api/markdown/ipv6speedtest')
)
const doc = pageDoc.value

import { ogImageMeta, siteUrl } from '../../utils/seo'
import { ref, onMounted, computed, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { config } from '../../config/index';
import { useNodePool } from '../composables/useNodeList';
import { useMiddlewareFetch } from '../../utils/middleware';
import { encodeTargetPath, extractTarget, formatTime, formatSpeed, formatSize, getStatusCodeClass, withQuery } from '../../utils/tools';
import AdvancedOptions from '../components/AdvancedOptions.vue';


const route = useRoute()

useHead({
  title: `IPv6网站测速工具 | 全国多节点并发测速与网站性能分析工具 | ${config.siteName}`,
  meta: [
    { name: 'description', content: '专业的IPv6网站测速工具,提供全国多节点并发测速服务,1秒内快速返回网站响应时间、下载速度、页面大小、DNS解析时间、HTTP连接时间等详细信息,支持IPv6网站性能检测与优化,助力IPv6网站性能监控与用户体验提升' },
    { property: 'og:title', content: 'IPv6网站测速 - 全国多节点并发性能检测工具' },
    { property: 'og:description', content: '全国多节点IPv6网站测速,快速获取响应时间、下载速度等性能数据' },
    ...ogImageMeta,
    { property: 'og:type', content: 'website' },
  ],
  script: [
    {
      key: 'ipv6speedtest-jsonld',
      type: 'application/ld+json',
      innerHTML: JSON.stringify({
        '@context': 'https://schema.org',
        '@type': 'WebApplication',
        name: 'IPv6网站性能测速工具',
        description: '专业的IPv6网站测速工具，全国多节点并发测速，提供响应时间、下载速度、页面大小、DNS解析时间等详细性能指标。',
        url: siteUrl('ipv6speedtest'),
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

const tmpDomain = ref('https://www.zakoflare.com')
const loading = ref(false)
const result = ref<any[]>([])
const error = ref('')
const domain = ref('')
// 高级选项（dns6 / resolve / resolve6）：用户填了才拼进请求
const adv = ref<InstanceType<typeof AdvancedOptions> | null>(null)

/** 服务器结果接口 */
interface ServerResult {
  label: string
  loading: boolean
  error?: string | Error
  data: any
}

// 查询序号：连续点击时旧查询的结果不允许写入新查询的结果表
let queryId = 0

/** 预构建的服务器列表，页面挂载即展示，用户可提前看到测速节点 */
const serverResults = ref<ServerResult[]>([])

// 提前构建服务器列表（学 tcping.vue 策略）
// 在组件初始化时就创建好 useFetch 实例，
// 设置 immediate: false + watch: false，
// 只在用户点击"开始测试"时才调用 execute() 发起请求，
// 避免页面加载时自动发请求浪费资源。
// =============================================

/** 双栈服务器：同时支持 IPv4/IPv6 的节点 */
// 页面内常量：优先远程 NodeList（useState 全局共享），未配置/失败回退 config
const { dualStackList, ipv6List } = useNodePool()

const dualStackFetches = dualStackList.value.map((server) => {
  const url = computed(() => withQuery("/middleware/" + server.id + "/speed/v6/" + encodeTargetPath(domain.value), adv.value?.query() ?? {}));
  const { data, error: fetchError, execute } = useMiddlewareFetch(url, {
    immediate: false,
    watch: false,
  });
  return { label: server.label, data, error: fetchError, execute };
});

/** IPv6 专用服务器：仅支持 IPv6 的节点 */
const ipv6Fetches = ipv6List.value.map((server) => {
  const url = computed(() => withQuery("/middleware/" + server.id + "/speed/v6/" + encodeTargetPath(domain.value), adv.value?.query() ?? {}));
  const { data, error: fetchError, execute } = useMiddlewareFetch(url, {
    immediate: false,
    watch: false,
  });
  return { label: server.label, data, error: fetchError, execute };
});

/** 合并所有服务器 fetch 列表 */
const allFetches = [
  ...dualStackFetches.map(fetch => ({ ...fetch, type: 'DualStack' })),
  ...ipv6Fetches.map(fetch => ({ ...fetch, type: 'IPv6' }))
];

/**
 * 初始化服务器结果列表
 * 页面挂载时调用，让用户提前看到所有测速节点
 */
function initServerResults() {
  serverResults.value = allFetches.map((fetch) => ({
    label: fetch.label,
    loading: false,
    error: '',
    data: null
  }))
}

/**
 * 执行全站测速
 * 并发调用所有服务器的 execute() 方法，逐个更新对应行的结果
 */
async function SpeedTest() {
  domain.value = extractTarget(tmpDomain.value)
  loading.value = true
  error.value = ''
  await nextTick()

  const id = ++queryId

  // 重置所有行状态为加载中
  serverResults.value.forEach((row) => {
    row.loading = true
    row.error = ''
    row.data = null
  })

  // 并发请求所有服务器，每个请求完成后立即更新对应行
  const promises = allFetches.map(async (fetch, index) => {
    const row = serverResults.value[index]
    if (!row) return

    try {
      await fetch.execute();
      if (id !== queryId) return
      // execute() 不会抛错，失败以 error.value 为准（否则故障节点渲染成空白）
      if (fetch.error.value) {
        row.error = fetch.error.value?.data?.error || fetch.error.value?.message || '请求失败';
      } else {
        row.data = fetch.data.value;
      }
    } catch (err: any) {
      row.error = err?.data?.error || err?.message || '请求失败';
    } finally {
      if (id === queryId) {
        row.loading = false;
      }
    }
  });

  Promise.all(promises).finally(() => {
    if (id === queryId) {
      loading.value = false
    }
  })
}

// 页面挂载后，初始化服务器列表并检查 URL 参数
onMounted(() => {
  initServerResults()
  const urlParam = route.query.site as string
  if (urlParam) {
    tmpDomain.value = urlParam
    SpeedTest()
  }
})
</script>

<template>
  <div class="title">
    <header>
      <h1>IPv6 网站测速</h1>
      <p>全国并发测速，1s 内快速返回测速结果</p>
    </header>
  </div>
  <div class="content">
    <div class="one-line">
      <el-input 
        v-model="tmpDomain" 
        placeholder="请输入域名（如：https://zakoflare.com）"
        clearable
      />
      <el-button 
        @click="SpeedTest()" 
        type="primary" 
        :loading="loading"
      >
        开始测试
      </el-button>
    </div>

    <AdvancedOptions ref="adv" stack="ipv6" show-redirect />

    <div v-if="error" class="error-message">
      {{ error }}
    </div>

    <div class="result-section">
      <table class="result-table">
        <thead>
          <tr>
            <th class="table-header">测速服务器</th>
            <th class="table-header">解析 IP</th>
            <th class="table-header">HTTP状态码</th>
            <th class="table-header">HTTPS状态码</th>
            <th class="table-header">总时间</th>
            <th class="table-header">解析时间</th>
            <th class="table-header">HTTP连接</th>
            <th class="table-header">网页大小</th>
            <th class="table-header">下载速度</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="(row, index) in serverResults" :key="index">
            <!-- 请求失败 -->
            <tr v-if="row.error">
              <td class="table-label">{{ row.label }}</td>
              <td class="table-value" colspan="8">
                <span class="status-code status-error">{{ row.error }}</span>
              </td>
            </tr>
            <!-- 加载中 -->
            <tr v-else-if="row.loading">
              <td class="table-label">{{ row.label }}</td>
              <td class="table-value" colspan="8">测速中...</td>
            </tr>
            <!-- 有结果 -->
            <tr v-else-if="row.data">
              <td class="table-label">{{ row.label }}</td>
              <td class="table-value">{{ row.data?.host_record }}</td>
              <td class="table-value">
                  <span class="status-code" :class="getStatusCodeClass(row.data?.http_status_code)">
                      {{ row.data?.http_status_code }}
                  </span>
              </td>
              <td class="table-value">
                  <span class="status-code" :class="getStatusCodeClass(row.data?.https_status_code)">
                      {{ row.data?.https_status_code }}
                  </span>
              </td>
              <td class="table-value">{{ formatTime(row.data?.total_time) }}</td>
              <td class="table-value">{{ formatTime(row.data?.dns_lookup_time) }}</td>
              <td class="table-value">{{ formatTime(row.data?.first_byte_time) }}</td>
              <td class="table-value">{{ formatSize(row.data?.page_size) }}</td>
              <td class="table-value">{{ formatSpeed(row.data?.download_speed) }}</td>
            </tr>
            <!-- 等待测速 -->
            <tr v-else>
              <td class="table-label">{{ row.label }}</td>
              <td class="table-value" colspan="8">-</td>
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

.el-menu--horizontal > .el-menu-item:nth-child(1) {
  margin-right: auto;
}

.result-table .table-header {
  font-size: 1.05em;
}
</style>

<style>
:root {
  --el-color-primary: #299764;
}
html.dark {
  --el-color-primary: #299764;
}
.el-icon{
  font-size: 1.3em;
}
</style>
