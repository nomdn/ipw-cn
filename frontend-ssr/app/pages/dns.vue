<script setup lang="ts">
import { ogImageMeta, siteUrl } from '../../utils/seo'
import { ref, onMounted, computed, nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { config } from '../../config/index';
import { useNodePool } from '../composables/useNodeList';
import { useMiddlewareFetch } from '../../utils/middleware';
import { isIPv6 } from 'is-ip';
import { formatTime, withQuery } from '../../utils/tools';
import AdvancedOptions from '../components/AdvancedOptions.vue';
const route = useRoute()

useHead({
  title: `DNS查询工具 | 多节点A/AAAA/CNAME/MX记录解析检测 | ${config.siteName}`,
  meta: [
    { name: 'description', content: '专业的多节点DNS查询工具,支持A记录、AAAA记录、CNAME记录、MX记录、NS记录、TXT记录、SRV记录、CAA记录等多种DNS解析记录查询,提供全国多节点并发检测,快速返回DNS解析结果,助力域名解析问题排查与优化' },
    { property: 'og:title', content: 'DNS查询工具 - 多节点域名解析记录检测' },
    { property: 'og:description', content: '多节点DNS查询工具,支持多种DNS记录类型查询,快速检测域名解析状态' },
    ...ogImageMeta,
    { property: 'og:type', content: 'website' },
  ],
  script: [
    {
      key: 'dns-jsonld',
      type: 'application/ld+json',
      innerHTML: JSON.stringify({
        '@context': 'https://schema.org',
        '@type': 'WebApplication',
        name: 'DNS查询与解析检测工具',
        description: '专业的多节点DNS查询工具，支持A、AAAA、CNAME、MX、NS、TXT、SRV、CAA等多种记录类型，全国多节点并发检测。',
        url: siteUrl('dns'),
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

const tmpDomain = ref('www.zakoflare.com')
const domain = ref('')
const recordType = ref('a')
const loading = ref(false)
const results = ref<any>([])
const isloading = ref(false)
const nowRecordType = ref('')
const userIP = ref('')
// 查询序号：连续点击时旧查询的结果不允许写入新查询的结果表
let queryId = 0

async function getUserIP(){
  try {
    userIP.value = await $fetch<string>(config.DualStackAPI)
  } catch {
    // 获取失败保持为空，避免未处理的 Promise 拒绝
  }
  return userIP.value
}

const recordTypes = [
  { value: 'a', label: 'A 记录' },
  { value: 'aaaa', label: 'AAAA 记录' },
  { value: 'cname', label: 'CNAME 记录' },
  { value: 'mx', label: 'MX 记录' },
  { value: 'ns', label: 'NS 记录' },
  { value: 'txt', label: 'TXT 记录' },
  { value: 'srv', label: 'SRV 记录' },
  { value: 'caa', label: 'CAA 记录' },
  { value: 'ptr', label: 'PTR 记录' }
]

// 高级选项：DNS 拨测问的就是真实解析结果，只取 DNS 服务器（dns4/dns6），不支持强制解析
const adv = ref<InstanceType<typeof AdvancedOptions> | null>(null)

// 三个页面内常量：优先远程 NodeList（useState 全局共享），未配置/失败回退 config
const { dualStackList, ipv4List, ipv6List } = useNodePool()

const dnsServerFetches = [
  ...dualStackList.value,
  ...ipv4List.value,
  ...ipv6List.value
].map((server) => {
  const url = computed(() => withQuery("/middleware/" + server.id + "/dns/" + recordType.value + "/" + encodeURIComponent(domain.value), adv.value?.query() ?? {}));
  const { data, error, execute } = useMiddlewareFetch(url, {
    immediate: false,
    watch: false,
  });
  return { label: server.label, data, error, execute };
});

async function queryDNS() {
  isloading.value = true
  domain.value = tmpDomain.value
  await nextTick()

  const id = ++queryId

  // 初始化结果数组，保持响应式结构
  results.value = dnsServerFetches.map(fetch => ({
    server: fetch.label,
    loading: true,
    data: null,
    error: null
  }));

  const promises = dnsServerFetches.map(async (fetch, index) => {
    try {
      await fetch.execute();

      if (id !== queryId) return null

      // execute() 不会抛错，全部候选失败时以 error.value 为准（否则故障节点渲染成空白）
      if (fetch.error.value) {
        results.value[index] = {
          server: fetch.label,
          loading: false,
          data: null,
          error: fetch.error.value
        };
        return { server: fetch.label, error: fetch.error.value };
      }

      //  直接更新对应索引的结果，保持响应式
      results.value[index] = {
        server: fetch.label,
        loading: false,
        data: fetch.data.value,
        error: null
      };

      return {
        server: fetch.label,
        data: fetch.data.value
      };
    } catch (err) {
      if (id !== queryId) return null
      //  错误时也更新对应索引
      results.value[index] = {
        server: fetch.label,
        loading: false,
        data: null,
        error: err
      };

      return {
        server: fetch.label,
        error: err
      };
    }
  });
  nowRecordType.value = recordType.value
  const promiseResults = (await Promise.all(promises)).filter(Boolean)
  if (id === queryId) {
    isloading.value = false
  }

  return promiseResults
}


// 行内「数据格是否该渲染」判定。
//
// 结果表共 6 列（服务器 / 类型 / 记录 / 记录数 / 耗时 / TTL）；后三列（记录数、耗时、TTL）
// 只在真正拿到结果时才有意义。加载中与失败两种状态由「记录」那格用 colspan=4 横跨到表尾，
// 若此时再渲染后三格，整行就会变成 2+4+3=9 格 —— 表格按最大列数排版，凭空多出 3 列，
// 表头只剩 6 列、右侧留出空档，错误行也跟着错位。
function hasData(result: any) {
  return !result?.loading && !result?.error
}

onMounted(() => {
  
  const domainParam = route.query.domain as string
  const typeParam = route.query.type as string
  if (domainParam) {
    tmpDomain.value = domainParam
  }
  if (typeParam && recordTypes.some(t => t.value === typeParam)) {
    recordType.value = typeParam
  }
  if (domainParam) {
    queryDNS()
  }
  getUserIP()
})
const { data: page } = await useAsyncData('dns-page', () =>
  $fetch('/api/markdown/dns')
)
const doc = page.value;
</script>

<template>
  <div class="title">
    <header>
      <h1>DNS查询</h1>
      <p>多节点 DNS 查询，检测域名解析记录</p>
    </header>
  </div>
  <div class="content">
    <div class="one-line">
      <el-input 
        v-model="tmpDomain" 
        placeholder="请输入域名（如：example.com）"
        clearable
      />
      <!-- aria-label 落到 EP select 内部的原生 input 上，否则 Lighthouse 的 label 审计必挂 -->
      <el-select v-model="recordType" style="width: 150px;" class="custom-height-select" aria-label="DNS 记录类型">
        <el-option 
          v-for="item in recordTypes" 
          :key="item.value" 
          :label="item.label" 
          :value="item.value" 
          
        />
      </el-select>
      <el-button 
        @click="queryDNS()" 
        type="primary" 
        :loading="isloading"
      >
        查询
      </el-button>
    </div>

    <AdvancedOptions ref="adv" :show-resolve="false" />

        <div class="result-section">
        <table class="result-table" v-if="results.length > 0">
        <thead>
          <tr>
            
            <th class="table-header">服务器</th>
            <th class="table-header">类型</th>
            <th class="table-header">记录</th>
            <th class="table-header">记录数</th>
            <th class="table-header">耗时</th>
            <th class="table-header">TTL (S)</th>
            
          </tr>
        </thead>
        <tbody>
          <tr v-for="(result) in results" :key="result.server">
            <td class="table-label">{{result.server}}</td>
            <td class="table-value">{{nowRecordType.toUpperCase() || '--'}}</td>
            <td class="table-value" v-if="result.loading" colspan="4" style="text-align: left;">加载中...</td>
            <td class="table-value" v-else-if="result.error" colspan="4" style="color: #F56C6C;">
              {{ result.error?.message || '请求失败' }}
            </td>
            <td class="table-value" v-else-if="!result.loading">
              <template v-if="result && result.data?.record">
                <div v-for="(ip, index) in result.data.record.slice(0, 5)" :key="index" class="ip-address">
                  <span>{{ ip }}</span>
                </div>
              </template>
              
              <span v-else-if="!result.loading && result.data?.record?.length === 0" class="status-code" style="color: #F56C6C; background: #fef0f0;">
                解析失败
              </span>
            </td>
            
            <!-- 后三格必须与「记录」格的 colspan 互斥：加载中/失败时该格已跨满到表尾，
                 这里再渲染就会多出 3 列（见 hasData 注释） -->
            <td class="table-value" v-if="hasData(result)">{{result.data?.record?.length || 0}}</td>
            <td class="table-value" v-if="hasData(result)">{{formatTime(result.data?.duration)}}</td>
            <td class="table-value" v-if="hasData(result)">{{result.data?.ttl}}</td>
          </tr>
        </tbody>
        
        </table>
    </div>
    <blockquote>
        <span class="quate">A</span> 将域名指向一个 IPv4 地址，如 <span class="quate">106.55.75.123</span>。 A记录归属地是柠檬超绝大杂烩免费接口，随便用。<br/>

        <span class="quate">AAAA</span> 将域名指向一个 IPv6 地址，如 <span class="quate">2402:4e00:1013:e500:0:9671:f018:4947</span>。同一个主机名可以同时解析到 IPv4(A记录)地址 和 IPv6(AAAA 记录)地址上，当只有IPv4 地址的用户会解析到 IPv4 地址，一般情况下有 IPv6 地址的用户会优先解析到 IPv6 地址。<br/>

       <span class="quate">CNAME</span> 将域名指向另一个域名地址，与其保持相同解析，如 <span class="quate">ipw.wsmdn.top</span> 别名到 <span class="quate">ipw.wsmdn.top.eo.dnse1.com</span>.<br/>

        <span class="quate">MX</span> 用于邮件服务器，一般由邮件注册商提供，如 <span class="quate">mxbiz1.qq.com</span>。如果邮箱格式为 test@<span class="quate">wsmdn.top</span> 则输入 <span class="quate">wsmdn.top</span> 查询。如果邮箱格式为 test@<span class="quate">mail.wsmdn.top</span>则输入<span class="quate">mail.wsmdn.top</span>查询。推荐2个免费的企业邮箱：腾讯企业邮、网易免费企业邮。<br/>

        <span class="quate">TXT</span> 附加文本信息，常用于域名所有权验证，如在申请 HTTPS 证书时需要增加记录、<br/>

        <span class="quate">PTR</span> IP 的反向解析记录，例如 <span class="quate">159.75.190.197</span> 反解析到 <span class="quate">wsmdn.top</span>，一般用于提升自建域名邮件服务器的可信度，可提单找云服务商添加。<br/>

        <span class="quate">NS</span> 域名的 DNS 服务器地址，例如 <span class="quate">ns3.dnsv2.com</span>，推荐 华为云DNS.<br/>

        <a href="/ipv6webcheck" target="_blank">网站开启IPv6检测</a> | <a href="/ssl" target="_blank">SSL证书在线检查</a><br/>

        访客IP: {{userIP }}，您的网络 {{ isIPv6(userIP) ? 'IPv6' : 'IPv4'}} 访问优先<br/>
    </blockquote>
    <div v-if="doc" class="markdown">
      <div v-html="doc"></div>
    </div>
    </div>

</template>

<style scoped>
@import "../style.css";
@import "../../assets/css/tool-common.css";

/* 本页行内容比通用行宽（input 420 + select 150 + button 165 + 间距 ≈ 765px），
   换行点更高：容器低于 780px（≈自然换行点）时换行元素铺满整行，
   消除 615~780px 之间「换行但仍固定宽」的夹缝（tool-common 的通用阈值只覆盖到 615px）。
   select 的 width 是行内 style，需 !important 才能覆盖。 */
@container (max-width: 780px) {
  .el-input,
  .el-select,
  .el-button {
    width: 100% !important;
    margin-right: 0 !important;
  }

  .el-input,
  .el-select {
    margin-bottom: 10px;
  }
}

.el-menu--horizontal > .el-menu-item:nth-child(1) {
  margin-right: auto;
}

.markdown :deep(a) {
  color: #299764 !important;
  font-size: 1.3em;
  text-decoration: none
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
