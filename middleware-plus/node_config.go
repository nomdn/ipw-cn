package main

// 节点配置管理：把节点侧的两条配置管理面合并成后台的一套接口。
//
//	WS   type=config  data.action=get|patch|refresh  → type=config_result
//	     节点已连上来时优先走这条：不需要 access-token，鉴权由注册时的 ws-key 保证。
//	HTTP GET/PATCH /v1/config、POST /v1/config/refresh
//	     节点没连 WS 但有上游地址时走这条；用 nodes 表里的 apiToken 作 Bearer。
//	     注意：节点没配 access-token 时它自己会把整个 HTTP 管理面关掉（返回 403 提示走 WS）。
//
// 两条通道的应答字段一致（对应 src/config_api.go 的 wsConfigResult / config*handler），
// 这里统一成 nodeConfigResult 回给前端，前端不必关心走的是哪条路。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
)

// 各动作的超时：refresh 要等节点去拉远端配置，给得宽一点。
const (
	nodeConfigGetTimeout     = 12 * time.Second
	nodeConfigPatchTimeout   = 20 * time.Second
	nodeConfigRefreshTimeout = 30 * time.Second
)

// nodeConfigHTTPClient 独立于转发用的 HTTP_CLIENT：配置指令的耗时特征不同，
// 也不能让一次慢 refresh 影响业务转发。
var nodeConfigHTTPClient = &http.Client{Timeout: 35 * time.Second}

// nodeConfigResult 是合并后的配置管理应答，字段与节点侧保持一致。
type nodeConfigResult struct {
	NodeID  string `json:"nodeId"`
	Action  string `json:"action"`
	Channel string `json:"channel"` // ws / http
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`

	Config map[string]any `json:"config,omitempty"`
	// 元信息：前端据此标注「凭据键」「改完需重启」「远端不可覆盖」
	SecretKeys          []string `json:"secretKeys,omitempty"`
	RestartRequiredKeys []string `json:"restartRequiredKeys,omitempty"`
	RemoteProtectedKeys []string `json:"remoteProtectedKeys,omitempty"`

	Applied          []string `json:"applied,omitempty"`
	Unknown          []string `json:"unknown,omitempty"`
	RestartRequired  []string `json:"restartRequired,omitempty"`
	Persisted        bool     `json:"persisted,omitempty"`
	Source           string   `json:"source,omitempty"`
	ProtectedIgnored []string `json:"protectedIgnored,omitempty"`

	// 节点注册信息（WS 通道拿到；HTTP 通道尽力从 /info 取）
	Version      string   `json:"version,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`

	// 托管：本次下发后中间件替该节点维护的远端配置文档（见 node_config_hub.go）。
	// 仅在 persist=true 且托管成功时返回。
	Hub *hubDocument `json:"hub,omitempty"`
	// HubSkipped 说明这次为什么没托管（配置仍照常下发，不影响开关键）。
	HubSkipped string `json:"hubSkipped,omitempty"`
}

// nodeTarget 是下发配置指令所需的最小节点信息。
type nodeTarget struct {
	ID       string
	Label    string
	URL      string
	APIToken string
	WS       bool
}

// findNodeTarget 按标识取节点：先查内存节点池（API_BASE_URLS / IP_LOCATION_APIS，
// applyNodes 在节点库每次变动后立即重建，与库同步），查不到再退回直接查库——
// 这样管理端的配置/运维指令分发不会对每个节点 id 都触发一次数据库往返。
func findNodeTarget(id string) (nodeTarget, bool) {
	if id == "" {
		return nodeTarget{}, false
	}
	for _, n := range flattenStack(API_BASE_URLS) {
		if n.ID == id {
			return nodeTarget{ID: n.ID, Label: n.Label, URL: n.URL, APIToken: lookupAPIKey(id), WS: bool(n.WS)}, true
		}
	}
	for _, n := range IP_LOCATION_APIS {
		if n.ID == id {
			return nodeTarget{ID: n.ID, Label: n.Label, URL: n.URL, APIToken: lookupAPIKey(id), WS: bool(n.WS)}, true
		}
	}
	if appDB != nil {
		var t nodeTarget
		var ws int
		err := appDB.QueryRow(
			q(appDBDriver, `SELECT id, label, url, ws, api_token FROM nodes WHERE id = ?`), id,
		).Scan(&t.ID, &t.Label, &t.URL, &ws, &t.APIToken)
		if err == nil {
			t.WS = ws != 0
			return t, true
		}
	}
	return nodeTarget{}, false
}

// pickChannel 选通道：WS 连着就用 WS（不受节点 access-token 影响），否则退回 HTTP。
func pickChannel(t nodeTarget) string {
	if wsSrv != nil {
		if online, _ := wsSrv.nodeOnline(t.ID); online {
			return "ws"
		}
	}
	if strings.TrimSpace(t.URL) != "" {
		return "http"
	}
	return ""
}

// runNodeConfig 是三个 handler 的公共实现：选通道 → 下发 → 归一化应答。
func runNodeConfig(id, action string, cfg map[string]any, persist bool) (*nodeConfigResult, error) {
	t, ok := findNodeTarget(id)
	if !ok {
		return nil, &nodeConfigError{Status: fiber.StatusNotFound, Msg: "节点不存在：" + id}
	}
	channel := pickChannel(t)
	switch channel {
	case "ws":
		if res, err := runNodeConfigWS(t, action, cfg, persist); err == nil {
			return res, nil
		} else if t.URL == "" {
			// 纯 WS 节点没有 HTTP 退路，直接把 WS 的错误抛出去
			return nil, err
		}
		// 有 HTTP 地址时退回一次：WS 指令超时/写失败常是连接刚断，HTTP 还能问到
	case "http":
	default:
		return nil, &nodeConfigError{
			Status: fiber.StatusConflict,
			Msg:    "节点既没有 WS 连接也没有上游地址，无法下发配置；请先把节点接上来",
		}
	}
	return runNodeConfigHTTP(t, action, cfg, persist)
}

func runNodeConfigWS(t nodeTarget, action string, cfg map[string]any, persist bool) (*nodeConfigResult, error) {
	if version, caps, connected := wsSrv.nodeInfo(t.ID); connected {
		// 老节点不认识 config 指令、又不回错误，只能白等满超时；先按能力清单拦下来。
		if len(caps) > 0 && !containsStr(caps, "config") {
			return nil, &nodeConfigError{
				Status: fiber.StatusBadRequest,
				Msg:    fmt.Sprintf("节点 %s（版本 %s）不支持远程配置：能力清单里没有 config，请升级节点", t.ID, orDash(version)),
			}
		}
	}
	reply, err := wsSrv.RequestConfig(t.ID, action, cfg, persist, nodeConfigTimeout(action))
	if err != nil {
		return nil, &nodeConfigError{Status: fiber.StatusGatewayTimeout, Msg: err.Error()}
	}
	res := &nodeConfigResult{
		NodeID: t.ID, Action: action, Channel: "ws", OK: reply.OK, Error: reply.Error,
		Config: reply.Config, SecretKeys: reply.SecretKeys, RestartRequiredKeys: reply.RestartKeys,
		RemoteProtectedKeys: reply.RemoteProtectedKeys, Applied: reply.Applied, Unknown: reply.Unknown,
		RestartRequired: reply.RestartRequired, Persisted: reply.Persisted, Source: reply.Source,
		ProtectedIgnored: reply.ProtectedIgnored,
	}
	// 版本/能力只在 get 时补一次，避免每份应答都重复带
	if action == "get" {
		if version, caps, ok := wsSrv.nodeInfo(t.ID); ok {
			res.Version, res.Capabilities = version, caps
		}
	}
	if !reply.OK {
		return nil, &nodeConfigError{Status: fiber.StatusBadRequest, Msg: "节点执行失败：" + orDash(reply.Error)}
	}
	return res, nil
}

func runNodeConfigHTTP(t nodeTarget, action string, cfg map[string]any, persist bool) (*nodeConfigResult, error) {
	if strings.TrimSpace(t.URL) == "" {
		return nil, &nodeConfigError{Status: fiber.StatusConflict, Msg: "该节点没有配置上游地址，只能走 WS 通道"}
	}
	method, path, body := http.MethodGet, "/v1/config", []byte(nil)
	switch action {
	case "patch":
		method, path = http.MethodPatch, "/v1/config"
		body, _ = json.Marshal(cfg)
		if persist {
			path += "?persist=1"
		}
	case "refresh":
		method, path = http.MethodPost, "/v1/config/refresh"
	}
	status, data, err := nodeHTTPDo(t, method, path, body, nodeConfigTimeout(action))
	if err != nil {
		return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: "请求节点失败：" + err.Error()}
	}
	if status != http.StatusOK {
		return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: nodeHTTPErrorText(status, data, t)}
	}
	var res nodeConfigResult
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: "节点返回的不是配置 JSON：" + err.Error()}
	}
	res.NodeID, res.Action, res.Channel, res.OK = t.ID, action, "http", true
	if action == "get" {
		// /info 是公开接口，顺手取版本与能力清单；取不到不影响配置本身
		if v, caps, err := nodeInfoHTTP(t); err == nil {
			res.Version, res.Capabilities = v, caps
		}
	}
	return &res, nil
}

// nodeHTTPDo 调节点的管理面接口，返回状态码与 body（网络层错误才返回 error）。
func nodeHTTPDo(t nodeTarget, method, path string, body []byte, timeout time.Duration) (int, []byte, error) {
	url := strings.TrimRight(t.URL, "/") + path
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var rd io.Reader
	if len(body) > 0 {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if t.APIToken != "" {
		req.Header.Set("Authorization", "Bearer "+t.APIToken)
	}
	resp, err := nodeConfigHTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

// nodeInfoHTTP 取节点的版本与能力清单（GET /info，公开接口）。
func nodeInfoHTTP(t nodeTarget) (string, []string, error) {
	version, caps, _, _, err := nodeInfoDetails(t)
	return version, caps, err
}

// nodeInfoDetails 取 /info 的完整内容：版本、能力清单、进程启动时刻与自报 uptime。
// 节点运维页要后两项；配置管理只用版本与能力，用上面的薄封装即可。
func nodeInfoDetails(t nodeTarget) (version string, caps []string, startedAtMS, uptimeSeconds int64, err error) {
	status, data, err := nodeHTTPDo(t, http.MethodGet, "/info", nil, 5*time.Second)
	if err != nil {
		return "", nil, 0, 0, err
	}
	if status != http.StatusOK {
		return "", nil, 0, 0, fmt.Errorf("info returned %d", status)
	}
	var out struct {
		Version       string   `json:"version"`
		Capabilities  []string `json:"capabilities"`
		StartedAt     int64    `json:"startedAt"`
		UptimeSeconds int64    `json:"uptimeSeconds"`
	}
	if err := json.Unmarshal(data, &out); err != nil {
		return "", nil, 0, 0, err
	}
	return out.Version, out.Capabilities, out.StartedAt * 1000, out.UptimeSeconds, nil
}

// nodeHTTPErrorText 把节点管理面的错误翻成人话，重点是两种可操作的情况：
// 401 = 中间件存的 apiToken 与节点 access-token 不一致；403 = 节点没配 access-token，HTTP 管理面关闭。
func nodeHTTPErrorText(status int, data []byte, t nodeTarget) string {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(data, &e)
	msg := strings.TrimSpace(e.Error)
	switch status {
	case http.StatusUnauthorized:
		return "节点拒绝了管理面鉴权：中间件里的 API Token 与节点 access-token 不一致（节点返回 Unauthorized）"
	case http.StatusForbidden:
		if msg == "" {
			msg = "节点未配置 access-token，HTTP 管理面已关闭"
		}
		return msg + "（可让节点连上 WS，走 WS 通道改配置）"
	}
	if msg == "" {
		msg = strings.TrimSpace(string(data))
	}
	return fmt.Sprintf("节点返回 %d：%s", status, msg)
}

func nodeConfigTimeout(action string) time.Duration {
	switch action {
	case "patch":
		return nodeConfigPatchTimeout
	case "refresh":
		return nodeConfigRefreshTimeout
	}
	return nodeConfigGetTimeout
}

// nodeConfigError 带 HTTP 状态码的错误，handler 直接照抄给前端。
type nodeConfigError struct {
	Status int
	Msg    string
}

func (e *nodeConfigError) Error() string { return e.Msg }

// writeNodeConfigResult 统一错误出口：nodeConfigError 按其状态码，其余一律 500。
func writeNodeConfigResult(c fiber.Ctx, res *nodeConfigResult, err error) error {
	if err != nil {
		status := fiber.StatusInternalServerError
		if e, ok := err.(*nodeConfigError); ok {
			status = e.Status
		}
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(res)
}

// ==================== 路由 ====================

// adminNodeConfigGetHandler GET /admin/node-config?nodeId=xxx —— 读取节点当前生效配置。
func adminNodeConfigGetHandler(c fiber.Ctx) error {
	id := strings.TrimSpace(c.Query("nodeId"))
	if id == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	res, err := runNodeConfig(id, "get", nil, false)
	return writeNodeConfigResult(c, res, err)
}

// nodeConfigPatchReq 修改配置的请求体：config 里只放要改的键。
type nodeConfigPatchReq struct {
	NodeID  string         `json:"nodeId"`
	Config  map[string]any `json:"config"`
	Persist bool           `json:"persist"` // true = 同时写回节点 setting.json
	// Hub 是否同时更新「由本平台托管」的远端配置文档，缺省 true（只有 persist 时才有意义）。
	Hub *bool `json:"hub,omitempty"`
}

// applyConfigToNode 把一次配置改动落到**单个**节点，含托管处理。单节点与批量共用。
//
// 托管（默认开启，仅 persist=true 时）：下发前先把 remote-config-url 指向本平台的托管文档，
// 下发成功后再把「下发后的完整配置」脱敏存成文档。顺序不能反——文档要包含本次改动，
// 而 remote-config-url 本身也要出现在下发 payload 里才会落到节点 setting.json。
//
// base 是托管文档的对外地址前缀，由调用方在 handler 里算好传进来：
// 批量下发在 goroutine 里执行，而 fiber.Ctx 不能跨 goroutine 使用。
// cfg 不修改调用方传进来的 map——批量时同一份改动要发给多个节点，每个节点注入自己的地址。
func applyConfigToNode(base, nodeID string, cfg map[string]any, persist, hubEnabled bool, by string) (*nodeConfigResult, error) {
	payload := make(map[string]any, len(cfg)+1)
	for k, v := range cfg {
		payload[k] = v
	}

	hosting := persist && hubEnabled
	hubSkip := ""
	hubURL := ""
	if hosting {
		if token, err := hubEnsureToken(nodeID); err != nil {
			hubSkip = "托管文档准备失败：" + err.Error()
		} else if base == "" {
			hubSkip = "无法确定本服务对外地址，请在页面上填写「托管对外地址」"
		} else {
			hubURL = hubDocURL(base, token)
			// 管理员这次显式写了别的远端地址：尊重显式操作，不覆盖也不托管
			if v, ok := payload["remote-config-url"]; ok {
				if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != hubURL {
					hubSkip = "节点使用管理员填写的远端地址，本次不做托管：" + s
					hubURL = ""
				}
			}
			if hubURL != "" {
				payload["remote-config-url"] = hubURL
			}
		}
	}

	res, err := runNodeConfig(nodeID, "patch", payload, persist)
	if err != nil {
		return res, err
	}
	// 老节点可能只回 applied 不回快照：拿不到完整配置就别写文档，
	// 否则会把一份空配置托管出去，节点重启后拉到的是一片空白。
	if hubURL != "" && len(res.Config) == 0 {
		hubSkip = "节点没有返回配置快照，本次未托管"
		hubURL = ""
	}
	if hubURL != "" {
		if doc, pErr := hubPublish(nodeID, by, res.Config); pErr != nil {
			hubSkip = "托管文档写入失败：" + pErr.Error()
		} else {
			doc.URL = hubURL
			res.Hub = doc
		}
	}
	res.HubSkipped = hubSkip
	logNodeConfig(nodeID, res)
	return res, nil
}

// adminNodeConfigPatchHandler POST /admin/node-config —— 应用单个节点的配置改动。
func adminNodeConfigPatchHandler(c fiber.Ctx) error {
	var req nodeConfigPatchReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.NodeID = strings.TrimSpace(req.NodeID)
	if req.NodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	if len(req.Config) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "没有要修改的键"})
	}
	by, _ := c.Locals("username").(string)
	res, err := applyConfigToNode(hubBaseURL(c), req.NodeID, req.Config, req.Persist, req.Hub == nil || *req.Hub, by)
	return writeNodeConfigResult(c, res, err)
}

// ==================== 批量 ====================

const (
	// nodeConfigBatchMax 一次批量最多改多少节点：防止误选整张表，把全部节点一次改写。
	nodeConfigBatchMax = 200
	// nodeConfigBatchConcurrency 同时下发的节点数。节点侧写配置是串行的，
	// 4 路并发足以把「逐个等超时」压缩到可接受的总耗时，也不会把慢节点拖成雪崩。
	nodeConfigBatchConcurrency = 4
)

// nodeConfigBatchReq 批量改配置：config 里只放要改的键，对所有选中节点下发同一份改动。
// 没有"读取每个节点当前值做 diff"的语义——各节点基线不同，批量只能表达"统一设成什么"。
type nodeConfigBatchReq struct {
	NodeIDs []string       `json:"nodeIds"`
	Config  map[string]any `json:"config"`
	Persist bool           `json:"persist"`
	Hub     *bool          `json:"hub,omitempty"`
}

// nodeConfigBatchItem 单个节点的执行结果。整批恒返回 200：
// 失败是逐节点的事实，摊在列表里比抛一个整体 400 更好核对谁成功了。
type nodeConfigBatchItem struct {
	NodeID          string       `json:"nodeId"`
	Label           string       `json:"label"`
	OK              bool         `json:"ok"`
	Channel         string       `json:"channel,omitempty"`
	Error           string       `json:"error,omitempty"`
	Applied         []string     `json:"applied,omitempty"`
	Unknown         []string     `json:"unknown,omitempty"`
	RestartRequired []string     `json:"restartRequired,omitempty"`
	Persisted       bool         `json:"persisted,omitempty"`
	Hub             *hubDocument `json:"hub,omitempty"`
	HubSkipped      string       `json:"hubSkipped,omitempty"`
}

// adminNodeConfigBatchHandler POST /admin/node-config/batch —— 同一份改动下发到多个节点。
func adminNodeConfigBatchHandler(c fiber.Ctx) error {
	var req nodeConfigBatchReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	ids := dedupeIDs(req.NodeIDs)
	if len(ids) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeIds 必填"})
	}
	if len(ids) > nodeConfigBatchMax {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("一次最多批量处理 %d 个节点", nodeConfigBatchMax)})
	}
	if len(req.Config) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "没有要修改的键"})
	}

	base := hubBaseURL(c)
	hubEnabled := req.Hub == nil || *req.Hub
	by, _ := c.Locals("username").(string)

	items := make([]nodeConfigBatchItem, len(ids))
	sem := make(chan struct{}, nodeConfigBatchConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			item := nodeConfigBatchItem{NodeID: id, Label: id}
			if t, ok := findNodeTarget(id); ok && t.Label != "" {
				item.Label = t.Label
			}
			res, err := applyConfigToNode(base, id, req.Config, req.Persist, hubEnabled, by)
			if err != nil {
				item.Error = err.Error()
				items[i] = item
				return
			}
			item.OK = true
			item.Channel = res.Channel
			item.Applied = res.Applied
			item.Unknown = res.Unknown
			item.RestartRequired = res.RestartRequired
			item.Persisted = res.Persisted
			item.Hub = res.Hub
			item.HubSkipped = res.HubSkipped
			items[i] = item
		}(i, id)
	}
	wg.Wait()

	succeeded := 0
	for _, it := range items {
		if it.OK {
			succeeded++
		}
	}
	log.Printf("[config] batch %d nodes persist=%v: %d ok, %d failed", len(items), req.Persist, succeeded, len(items)-succeeded)
	return c.JSON(fiber.Map{
		"ok": succeeded == len(items), "total": len(items),
		"succeeded": succeeded, "failed": len(items) - succeeded, "items": items,
	})
}

// dedupeIDs 去掉空白与重复的节点标识，保持调用方顺序（结果表与选择顺序一致）。
func dedupeIDs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// adminNodeConfigRefreshHandler POST /admin/node-config/refresh —— 让节点重新拉取远端配置。
func adminNodeConfigRefreshHandler(c fiber.Ctx) error {
	var req struct {
		NodeID string `json:"nodeId"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.NodeID = strings.TrimSpace(req.NodeID)
	if req.NodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	res, err := runNodeConfig(req.NodeID, "refresh", nil, false)
	if err == nil {
		logNodeConfig(req.NodeID, res)
	}
	return writeNodeConfigResult(c, res, err)
}

func logNodeConfig(id string, res *nodeConfigResult) {
	if res == nil {
		return
	}
	log.Printf("[config] node %s via %s: applied=%v unknown=%v restart=%v persisted=%v",
		id, res.Channel, res.Applied, res.Unknown, res.RestartRequired, res.Persisted)
}

// containsStr 小工具：能力清单里有没有某一项。
func containsStr(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未知"
	}
	return s
}
