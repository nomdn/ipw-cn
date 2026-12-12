<script setup lang="ts">
// 工具说明正文随 SSR 一起产出：可索引内容不依赖客户端二次取数。
const { data: pageDoc } = await useAsyncData('asn-page-doc', () =>
  $fetch('/api/markdown/asn')
)
const doc = pageDoc.value

import { ogImageMeta, siteUrl } from '../../utils/seo'
import { useMiddlewareFetch } from '../../utils/middleware';
import { ref, onMounted, computed, watch, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { config } from '../../config/index'
import { useNodePool } from '../composables/useNodeList'
import { isIPv6 } from 'is-ip'

const route = useRoute()

useHead({
  title: `ASN查询 | IP自治系统号、归属运营商与路由分析查询工具 | ${config.siteName}`,
  meta: [
    { name: 'description', content: '专业的ASN自治系统查询工具,支持IP地址ASN号查询,提供Maxmind GEOLite2、DB-IP、IP2Location 多数据源对比,同时集成WHOIS解析获取ASN详细信息,包括组织名称、国家、注册日期等,助力网络运维和路由分析' },
    { property: 'og:title', content: 'ASN自治系统查询工具 - IP ASN号与组织信息查询' },
    { property: 'og:description', content: '多数据源ASN查询,支持Maxmind GEOLite2、DB-IP、IP2Location，集成WHOIS解析获取ASN详细信息' },
    ...ogImageMeta,
    { property: 'og:type', content: 'website' },
  ],
  script: [
    {
      key: 'asn-jsonld',
      type: 'application/ld+json',
      innerHTML: JSON.stringify({
        '@context': 'https://schema.org',
        '@type': 'WebApplication',
        name: 'ASN自治系统查询工具',
        description: '专业的ASN自治系统查询工具，支持IP地址ASN号查询，提供Maxmind GEOLite2、DB-IP、IP2Location 多数据源对比，集成WHOIS解析。',
        url: siteUrl('asn'),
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
})

interface ASNResult {
  ip: string
  lemondb_asn?: { asn: string; org: string }
  geolite2_asn?: { asn: string; org: string }
  dbip_asn?: { asn: string; org: string }
  ip2location_asn?: { asn: string; as: string }
  whois?: any
}

const tmpIP = ref('1.1.1.1')
const loading = ref(false)
const result = ref<ASNResult | null>(null)
const error = ref('')
const userIP = ref('')

// ASN 页节点池：DualStack ∩ IPLocationAPI 的交集（按 id 取两个池都有的节点）。
// 交集保证：节点在 IPLocationAPI 里（中间件 asn 分支按它解析转发），
// 同时也是双栈池在册的全功能节点；任一池单独加节点都不会进本页。
// 优先远程 NodeList（useState 全局共享），未配置/失败回退 config
const { dualStackList, ipLocationList } = useNodePool()
const apiList = ipLocationList.value.filter((loc) =>
  dualStackList.value.some((d) => d.id === loc.id)
)
const currentApiIndex = ref(0)
const backendID = computed(() => apiList[currentApiIndex.value]?.id || '')


const { data: asnData, error: asnError, execute: executeASN } = useMiddlewareFetch<ASNResult>(() => '/middleware/' + backendID.value + '/asn/' + encodeURIComponent(tmpIP.value), {
  key: 'asn-fetch',
  immediate: false,
  watch: false,
  deep: false,
  server: false,
  lazy: true,
})

watch(asnData, (newData) => {
  if (newData) {
    result.value = newData
    loading.value = false
    error.value = ''
  }
})

watch(asnError, async (newError) => {
  if (newError) {
    console.log(newError)
    if (currentApiIndex.value < apiList.length - 1) {
      const nextIndex = currentApiIndex.value + 1
      error.value = `${(newError as any).message || '请求失败'}，正在重试 ${apiList[nextIndex]?.label || ''}...`
      currentApiIndex.value = nextIndex
      await nextTick()
      executeASN()
    } else {
      error.value = '请求失败，请检查IP或网络'
      loading.value = false
    }
  }
})

async function queryASN() {
  currentApiIndex.value = 0
  loading.value = true
  error.value = ''
  result.value = null
  tmpIP.value = tmpIP.value.trim()
  if (!tmpIP.value) {
    error.value = '请输入IP地址'
    loading.value = false
    return
  }
  await nextTick()
  executeASN()
}

onMounted(() => {
  getUserIP()
  const ipParam = route.query.ip as string
  if (ipParam) {
    tmpIP.value = ipParam
    queryASN()
  }
})

async function getUserIP() {
  try {
    userIP.value = await $fetch<string>(config.DualStackAPI)
  } catch {
    // 获取失败保持为空，避免未处理的 Promise 拒绝
  }
  return userIP.value
}

function getStatusClass(status: string): string {
  if (status.includes('prohibited') || status.includes('lock')) return 'status-warning'
  return 'status-success'
}
</script>

<template>
  <div class="title">
    <header>
      <h1>ASN 自治系统查询</h1>
      <p>查询 IP 地址所属的自治系统号（ASN）和组织信息</p>
    </header>
  </div>
  <div class="content">
    <div class="one-line">
      <el-input
        v-model="tmpIP"
        placeholder="请输入IP地址（如：1.1.1.1）"
        clearable
      />
      <el-button
        @click="queryASN()"
        type="primary"
        :loading="loading"
      >
        查询
      </el-button>
    </div>

    <div v-if="error" class="error-message">
      {{ error }}
    </div>

    <div v-if="result" class="result-section">
      <table class="result-table">
        <thead>
          <tr>
            <th class="table-header">项目</th>
            <th class="table-header">信息</th>
          </tr>
        </thead>
        <tbody>
          <tr>
            <td class="table-label">IP 地址</td>
            <td class="table-value">{{ result.ip }}</td>
          </tr>
          <tr v-if="result.lemondb_asn?.asn">
            <td class="table-label">LemonDB ASN</td>
            <td class="table-value">
              {{ result.lemondb_asn.asn }}
              <span v-if="result.lemondb_asn.org" style="color: #999; font-size: 0.9em;">{{ result.lemondb_asn.org }}</span>
            </td>
          </tr>
          <tr v-if="result.geolite2_asn?.asn">
            <td class="table-label">Maxmind ASN</td>
            <td class="table-value">
              {{ result.geolite2_asn.asn }}
              <span v-if="result.geolite2_asn.org" style="color: #999; font-size: 0.9em;">{{ result.geolite2_asn.org }}</span>
            </td>
          </tr>
          <tr v-if="result.dbip_asn?.asn">
            <td class="table-label">DB-IP ASN</td>
            <td class="table-value">
              {{ result.dbip_asn.asn }}
              <span v-if="result.dbip_asn.org" style="color: #999; font-size: 0.9em;">{{ result.dbip_asn.org }}</span>
            </td>
          </tr>
          <tr v-if="result.ip2location_asn?.asn">
            <td class="table-label">IP2Location ASN</td>
            <td class="table-value">
              AS{{ result.ip2location_asn.asn }}
              <span v-if="result.ip2location_asn.as" style="color: #999; font-size: 0.9em;">{{ result.ip2location_asn.as }}</span>
            </td>
          </tr>
          <tr v-if="result.whois?.asNumber">
            <td class="table-label">ASN</td>
            <td class="table-value">AS{{ result.whois.asNumber }}</td>
          </tr>
          <tr v-if="result.whois?.asName">
            <td class="table-label">AS 名称</td>
            <td class="table-value">{{ result.whois.asName }}</td>
          </tr>
          <tr v-if="result.whois?.orgName">
            <td class="table-label">组织名称</td>
            <td class="table-value">{{ result.whois.orgName }}</td>
          </tr>
          <tr v-if="result.whois?.orgId">
            <td class="table-label">组织 ID</td>
            <td class="table-value">{{ result.whois.orgId }}</td>
          </tr>
          <tr v-if="result.whois?.country">
            <td class="table-label">国家</td>
            <td class="table-value">{{ result.whois.country }}</td>
          </tr>
          <tr v-if="result.whois?.regDate">
            <td class="table-label">注册日期</td>
            <td class="table-value">{{ result.whois.regDate }}</td>
          </tr>
          <tr v-if="result.whois?.updated">
            <td class="table-label">更新日期</td>
            <td class="table-value">{{ result.whois.updated }}</td>
          </tr>
          <tr v-if="result.whois?.abuseEmail">
            <td class="table-label">Abuse 邮箱</td>
            <td class="table-value">{{ result.whois.abuseEmail }}</td>
          </tr>
          <tr v-if="result.whois?.abusePhone">
            <td class="table-label">Abuse 电话</td>
            <td class="table-value">{{ result.whois.abusePhone }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <blockquote>
      ASN（Autonomous System Number）是互联网中每个自治系统的唯一标识符。<br/>
      数据来源：Maxmind GEOLite2、DB-IP，部分节点集成 WHOIS 进一步解析 ASN 详情。<br/>
      <a href="/location" target="_blank">IP 归属地查询</a> | <a href="/whois" target="_blank">Whois 查询</a><br/>
      访客IP: {{ userIP || '获取中...' }}，您的网络{{ isIPv6(userIP) ? 'IPv6' : 'IPv4' }}优先<br/>
    </blockquote>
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
.el-icon{
  font-size: 1.3em;
}
</style>
