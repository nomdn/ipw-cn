package main

// 批量拨测下发：管理员在控制台选一批节点，中间件把同一个拨测任务并发推给每个节点。
//
// 与 /v1/* 的真实业务转发不同，这里没有终端用户等在链路上，所以每一步都要有明确的结果：
//   - 有 HTTP 上游地址的节点，先 HEAD 自己的根路径探活（2s 超时），活了才发拨测请求；
//   - 纯 WS 节点没有 HTTP 地址可探，直接走 WS 下发，并在结果里注明跳过了探活；
//   - WS 在线时优先走 WS（节点回 probe_result），否则走 HTTP /v1/<apiType>/<raw>。
//
// 整批恒返回 200：失败是逐节点的事实，摊在 items 里比抛一个整体 400 更好核对谁没跑成。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
)

const (
	// probeLivenessTimeout 探活超时：只判断节点 HTTP 端口还认不认请求，不能等慢接口。
	probeLivenessTimeout = 2 * time.Second
	// probeDispatchMax 一次最多下发多少节点，避免误选整张表把节点打爆。
	probeDispatchMax = 200
	// probeDispatchConcurrency 并发下发数：与配置批量一致，慢节点不拖成雪崩。
	probeDispatchConcurrency = 4
	// probeBodyPreview 非 JSON 结果的文本预览长度，避免异常长文本撑爆响应。
	probeBodyPreview = 2048
	// probeResultMax 结构化结果上限：节点返回的 JSON 超过就退回文本预览。
	// whois 的 raw 可达数十 KB，全量嵌进批量响应会放大 200 倍，这里卡一个上限。
	probeResultMax = 128 << 10
)

// probeLivenessClient 探活专用 client。不能用 nodeConfigHTTPClient（35s 超时）——
// 探活要的是「2 秒内有没有回应」，超时必须卡在 client 层，光给请求套 ctx 不够保险。
var probeLivenessClient = &http.Client{Timeout: probeLivenessTimeout}

// probeDispatchReq POST /admin/probes/dispatch 请求体。
// nodeIds 为空表示全部节点；query 为原样透传给节点的请求参数（tcping 的 port/count 等）。
type probeDispatchReq struct {
	NodeIDs []string          `json:"nodeIds"`
	APIType string            `json:"apiType"`
	Raw     string            `json:"raw"`
	Query   map[string]string `json:"query,omitempty"`
}

// probeDispatchItem 单个节点的执行结果。
type probeDispatchItem struct {
	NodeID       string `json:"nodeId"`
	Label        string `json:"label"`
	OK           bool   `json:"ok"`
	Channel      string `json:"channel,omitempty"`  // ws / http
	Liveness     string `json:"liveness,omitempty"` // ok / skipped / failed
	LivenessCode int    `json:"livenessCode,omitempty"`
	LivenessMS   int64  `json:"livenessMs,omitempty"`
	Status       int    `json:"status,omitempty"`
	LatencyMS    int64  `json:"latencyMs,omitempty"`
	Body         string `json:"body,omitempty"`   // 非 JSON 或超长结果的文本预览，最多 probeBodyPreview 字节
	Result       any    `json:"result,omitempty"` // 解析后的结构化响应体，前端按类型渲染成元素
	Error        string `json:"error,omitempty"`
}

// probeDispatchResp 整批汇总。skipped 单列，方便前端区分「探活没过」与「拨测失败」。
type probeDispatchResp struct {
	OK        bool                `json:"ok"`
	Total     int                 `json:"total"`
	Succeeded int                 `json:"succeeded"`
	Failed    int                 `json:"failed"`
	Skipped   int                 `json:"skipped"`
	Failover  bool                `json:"failover,omitempty"`  // 查询型串行故障转移（与并发模式区分）
	Attempted int                 `json:"attempted,omitempty"` // failover 实际尝试的节点数
	Message   string              `json:"message,omitempty"`   // failover 汇总说明（谁应答 / 全失败原因）
	Items     []probeDispatchItem `json:"items"`
}

// probeAPITypes 与 /v1/* 支持的拨测类型保持一致，避免下发一个节点侧不认识的任务。
var probeAPITypes = map[string]bool{
	"whois": true, "dns": true, "dnssec": true, "location": true,
	"ssl": true, "asn": true, "detail": true, "tcping": true, "speed": true,
}

// probeFailoverTypes 查询型拨测（查的是同一份数据，多节点结果等价）走串行故障转移：
// 按顺序试节点，首个 status<400 即止，只回那一张卡；全部失败才出失败提示。
// 与 tcping/speed/detail 这类「每个节点结果都有独立意义、需要并发对比」的类型相反。
var probeFailoverTypes = map[string]bool{
	"whois": true, "location": true, "asn": true,
}

// adminProbeDispatchHandler POST /admin/probes/dispatch —— 批量下发拨测任务。
func adminProbeDispatchHandler(c fiber.Ctx) error {
	var req probeDispatchReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.APIType = strings.ToLower(strings.TrimSpace(req.APIType))
	req.Raw = strings.TrimSpace(req.Raw)
	if !probeAPITypes[req.APIType] {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "不支持的拨测类型"})
	}
	if req.Raw == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "拨测目标不能为空"})
	}

	ids := dedupeIDs(req.NodeIDs)
	if len(ids) == 0 {
		// 未指定节点 = 全部节点（与运维概览的 nodeIds 为空同口径）。
		for _, t := range allNodeTargets() {
			ids = append(ids, t.ID)
		}
	}
	if len(ids) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "没有可下发的节点"})
	}
	if len(ids) > probeDispatchMax {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("一次最多下发 %d 个节点", probeDispatchMax)})
	}

	// 查询型（whois/location/asn）走串行 failover；其余拨测型并发跑，逐节点出卡。
	if probeFailoverTypes[req.APIType] {
		resp := dispatchProbeFailover(ids, req.APIType, req.Raw, req.Query)
		log.Printf("[probe-dispatch] %s %s (failover): attempted=%d ok=%v", req.APIType, req.Raw, resp.Attempted, resp.OK)
		return c.JSON(resp)
	}

	items := make([]probeDispatchItem, len(ids))
	sem := make(chan struct{}, probeDispatchConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items[i] = dispatchProbeToNode(id, req.APIType, req.Raw, req.Query)
		}(i, id)
	}
	wg.Wait()

	resp := probeDispatchResp{Items: items, Total: len(items)}
	for _, it := range items {
		switch {
		case it.OK:
			resp.Succeeded++
		case it.Liveness == "failed" || it.Liveness == "skipped":
			resp.Skipped++
		default:
			resp.Failed++
		}
	}
	resp.OK = resp.Succeeded == resp.Total
	log.Printf("[probe-dispatch] %s %s: %d ok, %d failed, %d skipped", req.APIType, req.Raw, resp.Succeeded, resp.Failed, resp.Skipped)
	return c.JSON(resp)
}

// dispatchProbeFailover 查询型拨测的串行故障转移。
// 按 ids 顺序逐节点拨测，首个 status<400 即止：只把成功那张卡回给前端，
// 尝试次数与具体是谁应答放进汇总。全失败时 items 为空，失败原因写进 Message。
// 不并发的理由：whois/location/asn 查的是同一份数据，多节点结果等价，
// 并发只会放大对上游（WHOIS 服务器 / IP 库 / B 站）的请求，且结果卡片互相重复。
func dispatchProbeFailover(ids []string, apiType, raw string, query map[string]string) probeDispatchResp {
	resp := probeDispatchResp{Failover: true, Items: []probeDispatchItem{}}
	var lastErr string
	for _, id := range ids {
		resp.Attempted++
		it := dispatchProbeToNode(id, apiType, raw, query)
		if it.OK {
			resp.OK = true
			resp.Total = 1
			resp.Succeeded = 1
			resp.Items = []probeDispatchItem{it}
			resp.Message = fmt.Sprintf("第 %d 个尝试的节点 %s 应答成功（共 %d 个可选）", resp.Attempted, it.Label, len(ids))
			return resp
		}
		if it.Error != "" {
			lastErr = it.Error
		}
	}
	resp.Total = 1
	resp.Failed = 1
	if lastErr == "" {
		lastErr = "所有节点均不可用"
	}
	resp.Message = fmt.Sprintf("已尝试 %d 个节点，均未成功：%s", resp.Attempted, lastErr)
	return resp
}

// dispatchProbeToNode 单节点执行：探活 → 选通道 → 拨测 → 归一化结果。
func dispatchProbeToNode(nodeID, apiType, raw string, query map[string]string) probeDispatchItem {
	item := probeDispatchItem{NodeID: nodeID, Label: nodeID}
	t, ok := findNodeTarget(nodeID)
	if !ok {
		item.Error = "节点不存在"
		return item
	}
	if t.Label != "" {
		item.Label = t.Label
	}

	// 1) HTTP 节点先探活。纯 WS 节点没有 URL 可探，直接下发（结果里标 skipped）。
	if strings.TrimSpace(t.URL) != "" {
		code, elapsed, err := probeLiveness(t.URL)
		item.LivenessCode = code
		item.LivenessMS = elapsed.Milliseconds()
		if err != nil || code >= http.StatusInternalServerError {
			item.Liveness = "failed"
			if err != nil {
				item.Error = "探活失败：" + err.Error()
			} else {
				item.Error = fmt.Sprintf("探活返回 %d", code)
			}
			return item
		}
		item.Liveness = "ok"
	} else {
		item.Liveness = "skipped"
	}

	// 2) 选通道：WS 在线优先，否则 HTTP。两者都没有就别白等超时。
	item.Channel = pickChannel(t)
	if item.Channel == "" {
		item.Error = "节点既没有 WS 连接也没有上游地址，无法下发；请先把节点接上来"
		return item
	}

	start := time.Now()
	var status int
	var body []byte
	var err error
	if item.Channel == "ws" {
		if wsSrv == nil {
			item.Error = "WS 通道未启用"
			return item
		}
		status, body, err = wsSrv.RequestProbe(nodeID, apiType, raw, query, wsProbeTimeout())
	} else {
		status, body, err = probeOverHTTP(t, apiType, raw, query)
	}
	item.LatencyMS = time.Since(start).Milliseconds()
	if err != nil {
		item.Error = err.Error()
		return item
	}
	item.Status = status
	// 与「失败请求」页口径一致：4xx/5xx 都算这次拨测没跑成。
	item.OK = status < http.StatusBadRequest
	if len(body) > 0 {
		// 节点返回的是 JSON 且体积可控时解析成结构化对象交给前端渲染；
		// 非 JSON（如纯文本错误）或超大结果（whois raw）退回文本预览。
		if len(body) <= probeResultMax && json.Valid(body) {
			var parsed any
			if err := json.Unmarshal(body, &parsed); err == nil {
				item.Result = parsed
			}
		}
		if item.Result == nil {
			if len(body) > probeBodyPreview {
				item.Body = string(body[:probeBodyPreview]) + "…"
			} else {
				item.Body = string(body)
			}
		}
	}
	if !item.OK {
		item.Error = fmt.Sprintf("节点返回 %d", status)
	}
	return item
}

// probeLiveness 对节点根路径发 HEAD，2s 内拿到任何非 5xx 响应即视为存活。
// 5xx 说明 HTTP 服务在但应用自己起不来，后续拨测注定失败，直接省掉。
func probeLiveness(nodeURL string) (int, time.Duration, error) {
	target := strings.TrimRight(nodeURL, "/") + "/"
	ctx, cancel := context.WithTimeout(context.Background(), probeLivenessTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
	if err != nil {
		return 0, 0, err
	}
	start := time.Now()
	resp, err := probeLivenessClient.Do(req)
	elapsed := time.Since(start)
	if err != nil {
		return 0, elapsed, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<10))
	return resp.StatusCode, elapsed, nil
}

// whoisPathEscaper 只转义会破坏单段路由的字符。whois 的路由是 /v1/whois/:domain，
// 用户常把地址栏 URL 直接粘进来（https://www.a.com/x?y=1），不转义的话 "/" 会变成
// 路径分隔、被当成两段路由，节点收不到完整输入（节点侧的域名清洗也就没机会执行）。
// 不转义 "%"：已经百分号编码的输入（IDN 之类）要保持原样，节点只解码一次。
var whoisPathEscaper = strings.NewReplacer("/", "%2F", "?", "%3F", "#", "%23")

// probeOverHTTP 走节点 HTTP 接口：GET /v1/<apiType>/<raw>?query。
// 路径拼接与 /v1/* 转发口保持一致（raw 里可能带 https:// 前缀），token 复用节点配置。
func probeOverHTTP(t nodeTarget, apiType, raw string, query map[string]string) (int, []byte, error) {
	segment := raw
	if apiType == "whois" {
		segment = whoisPathEscaper.Replace(raw)
	}
	path := "/v1/" + apiType + "/" + segment
	if len(query) > 0 {
		values := url.Values{}
		for key, value := range query {
			if value != "" {
				values.Set(key, value)
			}
		}
		if encoded := values.Encode(); encoded != "" {
			path += "?" + encoded
		}
	}
	return nodeHTTPDo(t, http.MethodGet, path, nil, wsProbeTimeout())
}
