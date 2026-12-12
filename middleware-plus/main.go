package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/spf13/viper"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/gofiber/fiber/v3/middleware/recover"
)

// ==================== 全局变量 ====================

// apiInfo 对应 setting.json 节点池中的 { label, id, url } 配置项
type apiInfo struct {
	Label string `json:"label"`
	ID    string `json:"id"`
	URL   string `json:"url"`
	WS    wsFlag `json:"ws"` // 是否经 WS 通道通信（缺省 false = HTTP）；支持 "ws": true 或 "ws": "true"
}

// wsFlag 兼容 JSON 布尔与字符串两种写法
type wsFlag bool

func (w *wsFlag) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	s = strings.Trim(s, `"`)
	switch s {
	case "true", "1", "yes":
		*w = true
	case "false", "0", "", "no":
		*w = false
	default:
		return fmt.Errorf("invalid ws flag %q", s)
	}
	return nil
}

// UseWS 判断该节点是否走 WS 通道
func (a *apiInfo) UseWS() bool { return a != nil && bool(a.WS) }

// stackConfig 对应节点池中的 { DualStack, IPv4, IPv6 } 三栈
type stackConfig struct {
	DualStack []apiInfo `json:"DualStack"`
	IPv4      []apiInfo `json:"IPv4"`
	IPv6      []apiInfo `json:"IPv6"`
}

// middlewareConfig 仅用于解析 setting.json（JSON 键名统一用连接线，如 http-timeout-seconds）
// 节点池结构：APIBaseURL 含 {IPv6,IPv4,DualStack} 三栈；IPLocationAPI 为纯数组（无栈区分）。
// 原 apiBaseUrls/whois·ssl·detail、NSLookup/dns·dnssec、TCPing、SpeedTest 统一并入 APIBaseURL，
// 原 IPLocationAPI/location·asn 并入 IPLocationAPI。
type middlewareConfig struct {
	Port               stringOrNumber    `json:"port"`
	HTTPTimeoutSeconds int               `json:"http-timeout-seconds"`
	RateLimit          *int              `json:"rate-limit"` // 单 IP 每分钟限流次数；缺省=默认120，0=不限流
	WSPort             stringOrNumber    `json:"ws-port"`    // WS 端口：兼容 "8092" 与 8092；缺省=8092，"0"/0=关闭 WS 通道
	RemoteConfigURL    string            `json:"remote-config-url"`
	RemoteIgnoreConfig []string          `json:"remote-ignore-config"` // 不被远端覆盖的配置项列表
	Cors               string            `json:"cors"`
	TrustedProxies     string            `json:"trusted-proxies"` // 可信代理 IP/CIDR（逗号分隔），c.IP() 仅信任这些来源的 X-Forwarded-For
	GhProxy            string            `json:"gh-proxy"`        // GitHub 代理前缀（OTA 下载加速），可空
	Ota                string            `json:"ota"`             // OTA 自更新开关，"true" 启用
	DBType             string            `json:"db-type"`         // 数据库类型：sqlite（默认）/ mysql / postgres
	DBDSN              string            `json:"db-dsn"`          // 数据库连接串；sqlite 留空则落到 DATA_DIR/middleware-plus.db
	DataDir            string            `json:"data-dir"`        // sqlite 默认库文件所在目录，缺省 ./data
	JWTSecret          string            `json:"jwt-secret"`      // 管理后台 JWT 签名密钥，留空则随机生成（重启后 token 失效）
	APIBaseURL         stackConfig       `json:"api-base-url"`    // whois/ssl/detail/dns/dnssec/tcping/speed 上游节点池
	IPLocationAPI      []apiInfo         `json:"ip-location-api"` // location/asn 上游节点池（纯数组，无栈）
	APIKeys            map[string]string `json:"api-keys"`        // HTTP 转发鉴权：backendID → token（注入 Authorization: Bearer）
	WSKeys             map[string]string `json:"ws-keys"`         // WS 注册校验：nodeID → key（节点 register 的 key 须匹配）
}

// stringOrNumber 兼容 JSON 中的字符串与数字（如 "8080" 或 8080）
type stringOrNumber string

// 全局配置变量，由 readConfig 从 setting.json 填充
var (
	VERSION               string            // 版本号（构建时由 ldflags 注入）
	COMMIT                string            // 提交哈希（构建时由 ldflags 注入）
	BUILD_TIME            string            // 构建时间（构建时由 ldflags 注入）
	PORT                  string            // 监听端口
	HTTP_TIMEOUT          int               // 上游请求超时（秒）
	CORS                  string            // CORS 配置原始字符串（逗号分隔的允许域名，可空）
	ACCEPT_DOMAINS        []string          // 允许跨域的域名列表（由 CORS 拆分而来，空则允许所有）
	API_BASE_URLS         stackConfig       // whois/ssl/detail/dns/dnssec/tcping/speed 上游节点池（DualStack/IPv4/IPv6）
	IP_LOCATION_APIS      []apiInfo         // location/asn 上游节点池（纯数组，无栈）
	API_KEYS              map[string]string // backendID → HTTP 转发 token（注入 Authorization: Bearer）
	WS_KEYS               map[string]string // backendID → WS 注册校验 key
	CONFIG_SOURCE         string            // 配置文件路径
	CONFIG_MISSING        bool              // setting.json 不存在 = 首次启动，进入 setup 模式
	RATE_LIMIT            int               // 单 IP 每分钟限流次数（0 表示不限流），默认 120
	TRUSTED_PROXIES       string            // 可信代理 IP/CIDR（逗号分隔），供 c.IP() 判定，空 = 不信任 XFF
	GH_PROXY              string            // GitHub 代理前缀（gh-proxy / GH_PROXY），OTA 下载用，可空
	OTA                   string            // OTA 自更新开关（ota / OTA），"true" 时启用
	DB_TYPE               string            // 数据库类型：sqlite / mysql / postgres，由 readConfig 统一解析
	DB_TYPE_FROM_FILE     string            // setting.json 里显式写的 db-type（判断是否为首次配置）
	DB_DSN                string            // 数据库连接串，由 readConfig 统一解析
	DATA_DIR              string            // sqlite 默认库文件目录，由 readConfig 统一解析
	JWT_SECRET_CONFIGURED string            // 管理后台 JWT 密钥，由 loadDBSettings 统一解析
	REMOTE_CONFIG_URL     string            // 远端配置地址，由 loadDBSettings 统一解析
	WS_PORT               int               // WS 服务端口（0 = 关闭），缺省 8092，由 readConfig 统一解析
	REMOTE_IGNORE_CONFIG  []string          // 不被远端覆盖的配置项列表（remote-ignore-config / REMOTE_IGNORE_CONFIG）
	HUB_BASE_URL          string            // 本服务对外地址（托管节点远端配置的 URL 前缀），空=按请求 Host 推断
)

// OTA 优雅交接支持（Windows 路径）：见 ota.go
var (
	fiberApp           *fiber.App    // 显式持有的 Fiber 应用（gracefulShutdown 需要）
	otaHandoverWait    chan struct{} // 非 nil 表示 Windows OTA 优雅重启模式：Listen 关闭后 main 停在此等待老进程退出
	otaShutdownStarted atomic.Bool   // gracefulShutdown 已启动（Listen 退出时区分绑定失败与优雅关闭）
)

// HTTP_CLIENT 用于转发上游请求（等价于 TS 中的 $fetch），超时由 HTTP_TIMEOUT 决定
// HTTP_CLIENT forwards requests to upstream backends (equivalent to $fetch in the TS version).
var HTTP_CLIENT = &http.Client{}

// wsSrv 为全局 WS 服务端（WS_PORT>0 时启动；nil = 未启用）。见 ws.go
var wsSrv *wsServer

// ==================== 工具函数 ====================

// splitAndTrim 按逗号切分并去掉每段首尾空白与空段（对齐根 main.go 的同名函数）
func splitAndTrim(s, sep string) []string {
	parts := strings.Split(s, sep)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// envJSON 从环境变量读取 JSON 字符串并反序列化到 target（用于数组/对象等映射表类配置项）。
// 环境变量为空时不做任何事；解析失败返回错误，避免静默使用空配置。
func envJSON(key string, target any) error {
	raw := os.Getenv(key)
	if raw == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), target); err != nil {
		return fmt.Errorf("parse env %s: %w", key, err)
	}
	return nil
}

func (s *stringOrNumber) UnmarshalJSON(data []byte) error {
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	switch t := v.(type) {
	case string:
		*s = stringOrNumber(t)
	case float64:
		*s = stringOrNumber(strconv.FormatFloat(t, 'f', -1, 64))
	default:
		return fmt.Errorf("cannot unmarshal %T as string-or-number", v)
	}
	return nil
}

// badRequest 返回 400 错误，响应格式与 h3 createError 一致
func badRequest(c fiber.Ctx, msg string) error {
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
		"statusCode":    fiber.StatusBadRequest,
		"statusMessage": msg,
	})
}

// nonEmpty 等价于 TS 中的 .filter(Boolean)
func nonEmpty(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// findURL 等价于 TS 中的 new Map(apiBaseUrls.map(...)).get(backendID)
func findURL(list []apiInfo, id string) string {
	for _, api := range list {
		if api.ID == id {
			return api.URL
		}
	}
	return ""
}

// findNode 按 id 在节点列表中查找（返回指针；找不到返回 nil）
func findNode(list []apiInfo, id string) *apiInfo {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

// flattenStack 将节点池三栈展开为一个节点列表（DualStack + IPv4 + IPv6）
func flattenStack(s stackConfig) []apiInfo {
	out := make([]apiInfo, 0, len(s.DualStack)+len(s.IPv4)+len(s.IPv6))
	out = append(out, s.DualStack...)
	out = append(out, s.IPv4...)
	out = append(out, s.IPv6...)
	return out
}

// stackNonEmpty 判断节点池三栈是否至少有一项
func stackNonEmpty(s stackConfig) bool {
	return len(s.DualStack) > 0 || len(s.IPv4) > 0 || len(s.IPv6) > 0
}

func keysOf(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// fetchURL 发起上游 GET 请求，返回上游原始状态码与响应 body。
// 仅网络层错误（连接失败/超时/读失败）返回 error；上游任何 HTTP 状态码都原样透传，不包装成 500。
func fetchURL(target string, headers map[string]string, query url.Values) (int, []byte, error) {
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := HTTP_CLIENT.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, body, nil
}

// forwardUpstream 转发上游结果：网络层错误返回 502，上游任意状态码与 body 原样透传。
// nodeID 只用于记录在线状态（拿到响应即视为可达，与状态码无关）。
func forwardUpstream(c fiber.Ctx, nodeID, apiBaseUrl string, target string, headers map[string]string, query url.Values) error {
	status, data, err := fetchURL(target, headers, query)
	if err != nil {
		recordNodeAttempt(nodeID, false)
		log.Printf("Error fetching from %s: %v", apiBaseUrl, err)
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"statusCode":    fiber.StatusBadGateway,
			"statusMessage": "Backend unreachable",
		})
	}
	recordNodeAttempt(nodeID, true)
	return c.Status(status).Type("json").Send(data)
}

// lookupAPIKey 查找 backendID 对应的 token。
// 优先级：数据库 nodes.api_token（明文）> setting.json api-keys > 环境变量 API_KEYS。
func lookupAPIKey(backendID string) string {
	if apiToken, _, ok := lookupNodeToken(backendID); ok {
		return apiToken
	}
	var apiKeys map[string]string
	if len(API_KEYS) > 0 {
		apiKeys = API_KEYS
	} else if raw := os.Getenv("API_KEYS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &apiKeys); err != nil {
			return ""
		}
	} else {
		return ""
	}
	return apiKeys[backendID]
}

// lookupWSKey 查找 nodeID 对应的 WS 注册校验 key。
// 优先级：数据库 nodes.ws_key（明文）> setting.json ws-keys > 环境变量 WS_KEYS。
// 与 lookupAPIKey 相互独立：api_token 用于 HTTP 转发鉴权，ws_key 用于 WS 注册校验。
func lookupWSKey(nodeID string) string {
	if _, wsKey, ok := lookupNodeToken(nodeID); ok {
		return wsKey
	}
	var wsKeys map[string]string
	if len(WS_KEYS) > 0 {
		wsKeys = WS_KEYS
	} else if raw := os.Getenv("WS_KEYS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &wsKeys); err != nil {
			return ""
		}
	} else {
		return ""
	}
	return wsKeys[nodeID]
}

// ==================== 业务接口 ====================

// middlewareHandler 对应前端 server/routes/middleware/[...slug].get.ts
// 路径格式: /{prefix}/{backendID}/{apiType}/{raw...}
func middlewareHandler(c fiber.Ctx) error {
	// fiber 默认不解码路径参数，而 h3 的 params 是解码后的，这里手动对齐
	slugString := c.Params("*")
	if decoded, err := url.PathUnescape(slugString); err == nil {
		slugString = decoded
	}
	if slugString == "" {
		return badRequest(c, "Missing slug parameter")
	}

	// 将路径参数转为数组
	slug := strings.Split(slugString, "/")

	// 路径至少三段：backendID / apiType / raw。少一段必须在进下标访问之前拦住——
	// `GET /v1/foo`（只有一段）会让 slug[1] 越界 panic，而 Fiber 默认不 recover，
	// 整个进程会被一个畸形 URL 直接打死（外部扫描器就能触发）。
	if len(slug) < 3 {
		return badRequest(c, "Invalid slug")
	}

	// 如果分段超过4个，可能是 raw 部分包含协议（如 https://example.com），
	// 按 / 分割后会产生额外分段，需要重新拼回
	if len(slug) > 4 {
		backendID := slug[0]
		apiType := slug[1]
		protocol := slug[2]
		rest := strings.Join(nonEmpty(slug[3:]), "/")
		if protocol == "https:" || protocol == "http:" {
			slug = []string{backendID, apiType, protocol + "//" + rest}
		} else {
			return badRequest(c, "Invalid slug")
		}
	}

	// 分割参数
	backendID := slug[0]
	apiType := slug[1]
	raw := strings.Join(slug[2:], "/")
	if backendID == "" || apiType == "" || raw == "" {
		return badRequest(c, "Missing parameters in slug")
	}

	query := c.Queries()

	// 请求级 query 透传给节点（过滤空值，等价 TS 版 URLSearchParams 过滤）：
	// 两个分支都要用 —— tcping/speed 的 port/count/version，以及 detail/ssl/dns/whois 的 dns/dns4/dns6。
	// HTTP 侧用 url.Values 重新编码后拼接（原样透传会被下一跳的 query 解析器重新切分），WS 侧以 map 形式进 RequestProbe。
	queryString := url.Values{}
	queryMap := make(map[string]string)
	for k, v := range query {
		if v != "" {
			queryString.Set(k, v)
			queryMap[k] = v
		}
	}

	// 从 API_KEYS 查找 token，未配置时回退到环境变量 API_KEYS (JSON 字符串)
	apiKey := lookupAPIKey(backendID)

	// 构造转发给上游的请求头：不透传客户端 Origin，避免上游 CORS 误判
	authHeaders := map[string]string{}
	if apiKey != "" {
		authHeaders["Authorization"] = "Bearer " + apiKey
	}

	switch apiType {
	case "whois", "dns", "location", "ssl", "asn", "dnssec", "detail":
		// 节点池结构：location/asn 走 IPLocationAPI（纯数组，无栈），其余走 APIBaseURL（三栈平铺）
		var apiBaseUrls []apiInfo
		switch apiType {
		case "location", "asn":
			apiBaseUrls = IP_LOCATION_APIS
		default:
			apiBaseUrls = flattenStack(API_BASE_URLS)
		}

		node := findNode(apiBaseUrls, backendID)
		if node == nil || (!node.UseWS() && node.URL == "") {
			return badRequest(c, "Invalid backend ID")
		}
		// ws:true 节点：拨测请求经 WS 通道转发（数据上传走 WS），失败返回 502
		if node.UseWS() {
			if wsSrv == nil {
				// 不再静默落回空 URL 的 HTTP 转发（必然 502 且掩盖真实配置错误）
				return c.Status(fiber.StatusBadGateway).SendString("Node " + backendID + " is WS-only but WS channel is disabled (ws-port=0 or bind failed)")
			}
			status, body, err := wsSrv.RequestProbe(backendID, apiType, raw, queryMap, wsProbeTimeout())
			if err != nil {
				return c.Status(fiber.StatusBadGateway).SendString("WS probe failed: " + err.Error())
			}
			// 节点上报的 body 为 JSON，显式指定类型（fiber 默认 text/plain）
			return c.Status(status).Type("json").Send(body)
		}
		apiBaseUrl := node.URL
		if !strings.HasSuffix(apiBaseUrl, "/") {
			apiBaseUrl += "/"
		}

		// 上游错误原样透传（状态码 + body），网络错误返回 502
		return forwardUpstream(c, node.ID, apiBaseUrl, apiBaseUrl+"v1/"+apiType+"/"+raw, authHeaders, queryString)

	case "tcping", "speed":
		// tcping/speed 统一走 APIBaseURL 节点池
		apiBaseUrls := flattenStack(API_BASE_URLS)

		node := findNode(apiBaseUrls, backendID)
		if node == nil || (!node.UseWS() && node.URL == "") {
			return badRequest(c, "Invalid backend ID")
		}
		// ws:true 节点：拨测请求经 WS 通道转发
		if node.UseWS() {
			if wsSrv == nil {
				return c.Status(fiber.StatusBadGateway).SendString("Node " + backendID + " is WS-only but WS channel is disabled (ws-port=0 or bind failed)")
			}
			status, body, err := wsSrv.RequestProbe(backendID, apiType, raw, queryMap, wsProbeTimeout())
			if err != nil {
				return c.Status(fiber.StatusBadGateway).SendString("WS probe failed: " + err.Error())
			}
			// 节点上报的 body 为 JSON，显式指定类型（fiber 默认 text/plain）
			return c.Status(status).Type("json").Send(body)
		}
		apiBaseUrl := node.URL
		if !strings.HasSuffix(apiBaseUrl, "/") {
			apiBaseUrl += "/"
		}

		// 上游错误原样透传（状态码 + body），网络错误返回 502
		return forwardUpstream(c, node.ID, apiBaseUrl, apiBaseUrl+"v1/"+apiType+"/"+raw, authHeaders, queryString)

	default:
		return badRequest(c, "Invalid API type")
	}
}

// ==================== readConfig ====================

// viperValue 从 viper 读取配置值并反序列化到 target（数组/对象经 JSON 中转，支持自定义类型如 wsFlag）
func viperValue(key string, target any) error {
	v := viper.Get(key)
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}

// fetchRemoteConfig 从远端 URL 拉取配置内容（middleware setting.json 格式）
func fetchRemoteConfig(url string) ([]byte, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("remote config returned status %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// readConfig 只从 setting.json 读最基础的配置：端口与数据库连接。
// 其余配置（超时/限流/CORS/JWT/SMTP 等）存数据库 settings 表，由 loadDBSettings 加载。
// 查找顺序: 环境变量 SETTING_FILE > ./setting.json > ../setting.json
func readConfig() error {
	path := os.Getenv("SETTING_FILE")
	viper.SetConfigType("json")
	if path != "" {
		viper.SetConfigFile(path)
	} else {
		viper.SetConfigName("setting")
		viper.AddConfigPath(".")
		viper.AddConfigPath("../")
	}
	if err := viper.ReadInConfig(); err != nil {
		if path == "" {
			// 首次启动：没有 setting.json 时进入 setup 模式，用默认值起服务。
			log.Printf("[middleware] WARN setting.json not found, entering setup mode")
			CONFIG_MISSING = true
		} else {
			return err
		}
	}

	// 端口：env > setting.json > 默认 8091（WS 缺省 8092 在 main 里补）
	if v := os.Getenv("PORT"); v != "" {
		PORT = v
	} else {
		PORT = viper.GetString("port")
	}
	if v := os.Getenv("WS_PORT"); v != "" {
		WS_PORT = atoiOr(v, 8092)
	} else if viper.IsSet("ws-port") {
		WS_PORT = atoiOr(viper.GetString("ws-port"), 8092)
	} else {
		WS_PORT = 8092
	}

	// 数据库连接：env > setting.json；留空时 DB_TYPE=sqlite、DSN 落 DATA_DIR/middleware-plus.db
	if v := os.Getenv("DB_TYPE"); v != "" {
		DB_TYPE = v
	} else {
		DB_TYPE = viper.GetString("db-type")
	}
	DB_TYPE_FROM_FILE = viper.GetString("db-type")
	if v := os.Getenv("DB_DSN"); v != "" {
		DB_DSN = v
	} else {
		DB_DSN = viper.GetString("db-dsn")
	}
	if v := os.Getenv("DATA_DIR"); v != "" {
		DATA_DIR = v
	} else {
		DATA_DIR = viper.GetString("data-dir")
	}
	CONFIG_SOURCE = viper.ConfigFileUsed()
	return nil
}

// atoiOr 解析整数，失败返回缺省值（端口解析不因脏配置致命）。
func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// ==================== main ====================

func main() {
	// -v / --version / version 参数打印版本信息（对齐根 main.go 的行为）
	for _, arg := range os.Args {
		if arg == "-v" || arg == "--version" || arg == "version" {
			fmt.Println("MIDDLEWARE-PLUS VERSION " + VERSION)
			fmt.Println("COMMIT " + COMMIT)
			fmt.Println("BUILD_TIME " + BUILD_TIME)
			return
		}
	}
	log.Printf("[middleware-plus] version=%s commit=%s build_time=%s", VERSION, COMMIT, BUILD_TIME)

	if err := readConfig(); err != nil {
		log.Fatalf("failed to load config: %v", err)
	}
	log.Printf("[middleware] config loaded from %s", CONFIG_SOURCE)

	// 数据库连接：默认 sqlite（DATA_DIR/middleware-plus.db），DB_TYPE=mysql|postgres 可切。
	// 库连不上直接退出——数据与节点都在库里，降级跑没有意义。
	db, driver, err := openDB()
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	appDBDriver = driver
	// 非基础配置从 settings 表加载（env 优先）；JWT 密钥也在这里取到。
	if err := loadDBSettings(db); err != nil {
		log.Fatalf("failed to load settings from database: %v", err)
	}
	initNodeDB(db)
	initAuth(db)

	// OTA 自更新：定期检查 GitHub Release 并替换二进制（配置 ota / OTA 启用）
	initOTA(GH_PROXY)

	timeout := HTTP_TIMEOUT
	if timeout <= 0 {
		timeout = 30
	}
	HTTP_CLIENT.Timeout = time.Duration(timeout) * time.Second

	// WS 服务端（端口由配置 wsPort / 环境变量 WS_PORT 决定，缺省 8092，0 = 关闭；统一走 readConfig）。
	// 后端节点作为 WS 客户端连入；节点配置 "ws": true 时拨测请求改走 WS 通道。现有 HTTP 路由不受影响。
	if WS_PORT > 0 {
		wsSrv = newWSServer()
		go wsSrv.Start(fmt.Sprintf(":%d", WS_PORT))
		go wsSrv.maintenanceLoop()
		log.Printf("[ws] ws channel enabled on port %d (node flag \"ws\": true to use)", WS_PORT)
	} else {
		log.Printf("[ws] ws channel disabled (wsPort=0)")
	}

	// TRUSTED_PROXIES / trusted-proxies：逗号分隔的可信代理 IP/CIDR。配置后 c.IP()（限流按它分桶）
	// 只信任这些来源转发的 X-Forwarded-For，反代/CDN 后限流才按真实客户端 IP 计数；
	// 未配置保持默认（不信任 XFF 头）
	fiberConf := fiber.Config{}
	if strings.TrimSpace(TRUSTED_PROXIES) != "" {
		var proxies []string
		for _, p := range strings.Split(TRUSTED_PROXIES, ",") {
			if p = strings.TrimSpace(p); p != "" {
				proxies = append(proxies, p)
			}
		}
		fiberConf.TrustProxy = true
		fiberConf.TrustProxyConfig = fiber.TrustProxyConfig{Proxies: proxies}
		fiberConf.ProxyHeader = "X-Forwarded-For"
		log.Printf("[middleware] trusted proxies: %v", proxies)
	}
	fiberApp = fiber.New(fiberConf)
	app := fiberApp

	// 兜底 recover：Fiber 默认不 recover，任何一个 handler 里的 panic 都会带走整个进程
	// （对公网接口来说等于一个畸形请求就能把服务打挂）。这里统一转成 500，并把栈打进日志。
	// 必须注册在所有路由之前，才拦得到后面所有 handler。
	app.Use(recover.New())

	app.Get("/", func(c fiber.Ctx) error {
		return c.Status(fiber.StatusOK).JSON(fiber.Map{
			"status": "ok",
		})
	})

	// 上报收集：POST /report 落库。注册在限流中间件之前，不受转发口限流约束。
	// 正因为不受限流约束，REPORT_TOKEN 留空时这个口子对公网完全开放：
	// 任何人都能无限次 POST 任意体量的 stats/probes，直接撑大内存与数据库。
	// reportHandler 自己对单次 payload 的条目数做了上限（见 report.go），这里只负责
	// 把"没设置鉴权令牌"这件事大声吼出来，而不是在日志里悄无声息地放行。
	if strings.TrimSpace(os.Getenv("REPORT_TOKEN")) == "" {
		log.Printf("[middleware] WARN REPORT_TOKEN is not set: POST /report is open to anyone on the network with no rate limit")
	}
	initReport(newStore(db, appDBDriver))
	app.Post("/report", reportHandler)

	// 托管配置的公开读取口：节点侧 fetchRemoteConfig 是裸 GET，鉴权靠 URL 里的 token。
	// 必须注册在限流中间件之前（与 /report 同理），否则节点集中重启时会被转发口限流误伤。
	app.Get("/remote-config/:token", hubPublicHandler)

	// CORS: 配置了 cors 域名列表则仅允许这些来源，否则允许所有（对齐根 main.go 的 ACCEPT_DOMAINS 逻辑）
	corsConfig := cors.Config{
		AllowMethods: []string{"GET", "POST", "HEAD", "OPTIONS"},
		AllowHeaders: []string{"Origin", "Content-Type", "Accept", "Authorization"},
		MaxAge:       86400,
	}
	if len(ACCEPT_DOMAINS) > 0 {
		corsConfig.AllowOrigins = ACCEPT_DOMAINS
	} else {
		corsConfig.AllowOrigins = []string{"*"}
	}
	app.Use(cors.New(corsConfig))

	// 节点列表：供前端拉取，格式对齐前端 config/index.ts 的节点池。
	// 只读内存池、不含凭据。注册在 CORS 之后前端才能跨域读取；
	// 放在 limiter 之前（和 / 一样不受限流），避免前端启动时批量拉取被 429 误伤。
	app.Get("/nodes", nodeListHandler)

	// 首次启动向导：探测进度 + 四步配置，全部公开（靠状态判断，不需要 JWT）。
	app.Get("/setup/status", setupStatusHandler)
	app.Post("/setup/test-database", setupTestDatabaseHandler)
	app.Post("/setup/database", setupDatabaseHandler)
	app.Post("/setup/admin", setupAdminHandler)
	app.Get("/setup/pending-nodes", setupPendingNodesHandler)
	app.Post("/setup/node", setupNodeHandler)
	app.Post("/setup/smtp", setupSmtpHandler)

	// 管理后台：/admin/login 公开，其余 /admin/* 一律要 JWT。
	app.Post("/admin/login", loginHandler)
	admin := app.Group("/admin", jwtAuth)
	admin.Get("/me", meHandler)
	admin.Get("/users", listUsersHandler)
	admin.Post("/users", addUserHandler)
	admin.Delete("/users/:username", deleteUserHandler)
	// 数据查询：全部读上报收集落库的数据，不做假数据兜底。
	admin.Get("/usage", adminUsageHandler)
	admin.Get("/nodes", adminNodesHandler)
	admin.Post("/nodes", adminCreateNodeHandler)
	// 重排：拖动节点改变池内顺序（= 转发优先级）。必须放在 /nodes/:id 之前，静态段优先匹配。
	admin.Post("/nodes/order", adminReorderNodesHandler)
	admin.Get("/nodes/:id", adminGetNodeHandler)
	admin.Put("/nodes/:id", adminUpdateNodeHandler)
	admin.Delete("/nodes/:id", adminDeleteNodeHandler)
	// 控制台自更新：查询最新版本 / 手动触发（查版本走外网，更新会重启自身）
	admin.Get("/self-ota/status", adminSelfOTAStatusHandler)
	admin.Get("/self-ota/config", adminSelfOTAConfigHandler)
	admin.Post("/self-ota/update", adminSelfOTAUpdateHandler)
	// 节点池导出：生成 middleware-go setting.json 可直接用的片段（含明文 key，务必留在 JWT 之后）
	admin.Get("/node-pool/export", adminNodePoolExportHandler)
	// 节点配置：把节点侧的 WS config 指令与 HTTP /v1/config 合成一套接口
	admin.Get("/node-config", adminNodeConfigGetHandler)
	admin.Post("/node-config", adminNodeConfigPatchHandler)
	admin.Post("/node-config/batch", adminNodeConfigBatchHandler)
	admin.Post("/node-config/refresh", adminNodeConfigRefreshHandler)
	// 节点运维：OTA 升级、重启、版本/在线时长/掉线次数（见 node_ops.go）
	admin.Get("/node-ops", adminNodeOpsHandler)
	admin.Get("/node-ops/overview", adminNodeOpsOverviewHandler)
	admin.Post("/node-ops/ota", adminNodeOpsOTAHandler)
	admin.Post("/node-ops/restart", adminNodeOpsRestartHandler)
	admin.Post("/node-ops/batch", adminNodeOpsBatchHandler)
	// 托管：本服务自己作为节点的 remote-config-url 提供方（公开读取走 /remote-config/:token）
	admin.Get("/node-config/hosted", adminHubInfoHandler)
	admin.Post("/node-config/hub", adminHubSettingsHandler)
	// 先连后接：列出连上来但还没接入的 WS 节点，供新增节点时选择。
	admin.Get("/pending-nodes", adminPendingNodesHandler)
	admin.Get("/probes", adminProbesHandler)
	// 批量拨测：对选中节点（缺省全部）先探活再下发同一个拨测任务
	admin.Post("/probes/dispatch", adminProbeDispatchHandler)

	// 单 IP 限流只作用于转发接口（/v1/*、/middleware/*），管理接口与收集接口不限流。
	// fiber 的 app.Use 只对注册在其后的路由生效，所以这个块必须放在 admin 之后、转发路由之前——
	// 否则仪表盘刷新与登录都会被转发口的限流误伤（表现为莫名 429）。
	if RATE_LIMIT > 0 {
		app.Use(limiter.New(limiter.Config{
			Max:        RATE_LIMIT,
			Expiration: time.Minute,
		}))
	}

	// 中间件路由，对应前端 server/routes/middleware/[...slug].get.ts
	// 同时兼容 /v1/... 与 /middleware/... 两种前缀
	app.Get("/v1/*", middlewareHandler)
	app.Get("/middleware/*", middlewareHandler)

	// 监听地址：readConfig 已按 env PORT > setting.json port 填好全局 PORT，
	// 这里只在为空时补默认 8080——不要再用 Getenv 覆盖，否则 setting.json 的 port 失效。
	// waitChildReady 的健康检查地址要用同一个端口
	if PORT == "" {
		PORT = "8080"
	}
	listenAddr := PORT
	if !strings.Contains(listenAddr, ":") {
		listenAddr = ":" + listenAddr
	}

	// Windows OTA 优雅交接：Listen 被 gracefulShutdown 关闭后，main 停在停车位，
	// 由 restartSelf 在新进程健康检查通过后 os.Exit 结束整个老进程
	if otaEnabled() && runtime.GOOS == "windows" {
		otaHandoverWait = make(chan struct{})
	}

	listenErr := make(chan error, 1)
	go func() { listenErr <- app.Listen(listenAddr) }()
	err = <-listenErr
	if err != nil {
		if otaShutdownStarted.Load() {
			// 优雅关闭过程中的退出属预期，主流程已在停车位等待交接
			log.Printf("[ota] listen exited during graceful shutdown: %v", err)
		} else {
			log.Fatalf("listen failed: %v", err)
		}
	}
	if otaHandoverWait != nil {
		<-otaHandoverWait
	}
}
