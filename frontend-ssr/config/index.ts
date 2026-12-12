
/*
    前端的一系列配置
*/

const config = {
    // 全站 SEO 的基准域名：canonical / og:url / og:image / JSON-LD / sitemap.xml 的 loc
    // 全部由它推导，本地调试时也不要改成 localhost（会让整站把 localhost 当正式域名收录）。
    // 末尾必须带斜杠，各处仍用 `config.siteUrl + path` 拼接（见 utils/seo.ts 的收口说明）。
    siteUrl: "https://nipw.cn/",
    // 静态资产加速域（备案域名经国内 CDN 回源 Cloudflare，缓存策略见 public/_headers）。
    // _nuxt 构建产物与 public/ 资产引用都指到这里；主域名 nipw.cn 上的同路径资源仍随
    // Worker 部署保留，加速域故障时可回退直连。
    // 尾斜杠在这里一次收口（消费点都是裸拼，双斜杠会让 CDN 缓存 miss 或 404）；
    // 留空则保持空串回退同源直连。
    // 注意：它是 config 里的 https URL，nuxt.config 的 extractDomains 会自动把它
    // 收进 CSP script-src / connect-src 白名单，无需另改安全头。
    assetOrigin: "https://static.wsmdn.top".replace(/\/+$/, ''),
    // 站点名称：用于页面标题 / 描述 / 页脚品牌展示
    siteName: "柠檬味ipw.cn",
    // 是否启用前端内置中间件（server/routes/middleware/[...slug].get.ts 本地转发）。
    // true（默认）：/middleware/* 候选为「外部节点… + 内置中间件（最后一位兜底）」；
    // false：仅使用外部节点，候选列表不含内置中间件。
    EnableInternalMiddleware: true,
    // 内置中间件单 IP 限流次数（次/分钟）；0 表示不限流。默认 120。
    rateLimitPerMinute: 120,
    // 外部独立中间件服务列表（base URL）。
    // 与前端自带中间件（server/routes/middleware/[...slug].get.ts 本地转发）同级，
    // 前端 /middleware/* 请求会依次尝试这些节点（出错重试下一个），
    // 前端自带中间件始终放在候选列表最后一位兜底。
    // 未配置或为空数组时，直接使用前端自带中间件。
    Middleware: <string[]>[
        "https://middleware-1.api-ipw.wsmdn.top/",
        "https://boce-api.api-ipw.wsmdn.top/"

        // "https://middleware-2.wsmdn.top/",
    ],
    // 中间件节点列表接口：GET /nodes，返回格式与本文件的节点池结构一致，供前端拉取节点列表。
    NodeListAPI: <string[]>[
        "https://middleware-1.api-ipw.wsmdn.top/nodes",
        "https://boce-api.api-ipw.wsmdn.top/nodes"
    ],
    // Umami 统计
    umamiHost: "https://umami.wsmdn.top/",
    umamiScriptUrl: "https://umami.wsmdn.top/zako.js",
    umamiWebsiteId: "69a91329-b110-4cf7-a04a-be4360b1a8d3",
    // 中华人民共和国备案系统
    ICP: "",
    GongAn: "",
    // 全站是否禁止搜索引擎索引
    noindex: false,
    // Worker IP查询接口
    v4OnlyAPI: "https://4.wsmdn.top",
    v6OnlyAPI: "https://6.wsmdn.top",
    DualStackAPI: "https://test.wsmdn.top",
    // 网站截图服务（screenshot 页主通道）：thum.io 同步出图、CORS 全开，
    // 响应 content-type 即结果信号（PNG/JPEG=成品，GIF=生成中或目标不可达），
    // 失败自动回退 WordPress mshots（s0.wp.com，见 screenshot.vue）。
    // 写进 config 的另一个作用：nuxt.config 的 extractDomains 会把它收进
    // CSP connect-src 白名单，页面里的 fetch 才能通过安全头。
    screenshotAPI: "https://image.thum.io",
    // ---- 节点池结构 ----
    // IPLocationAPI：IP 归属查询（location / asn）上游节点池（纯数组，无栈区分）
    IPLocationAPI: [
        // 双栈主节点：经 EO 域名直连
        {
            label: "美国 凤凰城 OCI",
            id: "america-phoenix-oci",
            url: "https://america-phoenix-oci.api-ipw.wsmdn.top/"
        },
        {
            label: "中国 四川 沙渠 电信[ZFC]",
            id: "cn2-sichuan",
            url: "https://cn2-sichuan.api-ipw.wsmdn.top/"
        },
        {
            label: "中国 江苏 移动",
            id: "cn-jiangsu",
            url: "https://cn-jiangsu.api-ipw.wsmdn.top/"
        }
        // {
        //     label: "中国 湖北 武汉 电信",
        //     id: "cn-wuhan-chinatelecom",
        //     url: ""
        // },

    ],
    // APIBaseURL：其余拨测（whois / ssl / detail / dns / dnssec / tcping / speed）上游节点池，含 { IPv6, IPv4, DualStack } 三栈
    APIBaseURL: {
        IPv6: [
            {
                label: "中国 四川 沙渠 电信[ZFC]",
                id: "cn2-sichuan",
                url: "https://cn2-sichuan.api-ipw.wsmdn.top/"
            },
            {
                label: "中国 香港 九龙城区 旺角东 Cloudie[ZFC]",
                id: "lntl-cn-hk-kowloon",
                url: "https://lntl-cn-hk-kowloon.api-ipw.wsmdn.top/"
            },
        ],
        IPv4: [
            {
                label: "中国 广东 广州 腾讯云",
                id: "cn-guangzhou",
                url: "https://cn-guangzhou.api-ipw.wsmdn.top/"
            },
            {
                label: "新加坡 腾讯云",
                id: "sg-1",
                url: "https://sg-1.api-ipw.wsmdn.top/"
            },
            {
                label: "中国 香港 新界 西贡区 将军澳 MICC[ZFC]",
                id: "hk-shatin",
                url: "https://china-hk-kowloon-shatindistrict-newcloud.ipwapi.zfap.wsmdn.top/"
            },
            {
                label: "中国 陕西 西安 北经济技术开发区 未央区凤城 中国电信[ZFC]",
                id: "cn-xian",
                url: "https://cn-xian-shaanxiprovince.api-ipw.wsmdn.top/"
            },
            {
                label: "美国/加利福尼亚州/洛杉矶/蒙特利奇帕克/USCD[ZFC]",
                id: "us-la",
                url: "https://america-california-losangeles.ipwapi.zfap.wsmdn.top/"
            },
            // IP 直连新节点：URL 留空，仅经独立中间件转发
            {
                label: "香港 Cogent",
                id: "hongkong",
                url: ""
            },
            // WS 通道节点：URL 留空，拨测经中间件 WS 转发
            {
                label: "中国 湖南 中国移动",
                id: "429c3087-75a6-40e9-aa5f-822c6d0932de",
                url: ""
            },
            // {
            //     label: "呼和浩特移动",
            //     id: "2faa15e6-18a7-4355-b422-ca53277d8d77",
            //     url: ""
            // }
        ],
        DualStack: [
            // 双栈主节点：经 EO 域名直连
            {
                label: "美国 凤凰城 OCI",
                id: "america-phoenix-oci",
                url: "https://america-phoenix-oci.api-ipw.wsmdn.top/"
            },
            {
                label: "中国 江苏 移动",
                id: "cn-jiangsu",
                url: "https://cn-jiangsu.api-ipw.wsmdn.top/"
            },
            {
                label: "中国 广东 深圳 龙岗 坪地街道 中国移动",
                id: "cn-shenzhen",
                url: "https://cn-shenzhen.api-ipw.wsmdn.top/"
            },
            // {
            //     label: "河南 安阳 联通",
            //     "id": "anyang-cu"
            // },
            // 仅经独立中间件转发：URL 留空，内置中间件会直接报 502 "Backend URL not configured"
            {
                label: "上海市 上海市 奉贤区 移动",
                id: "74e2115a-d411-4303-9f23-bc9a7ef92782",
                url: ""
            },
            {
                label: "江西 南昌 移动",
                id: "97d8873f-f0bb-4e3a-bf41-0b78878b8f34",
                url: ""
            },
            {
                label: "中国 广东 梅州 电信",
                id: "b3e06025-d9bd-458d-b1c4-cbba27f2a537",
                url: ""
            }
            // {
            //     label: "中国 湖北 武汉 电信",
            //     id: "cn-wuhan-chinatelecom",
            //     url: ""
            // },
        ]
    }
}
export { config }
