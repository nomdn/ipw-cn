package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// ==================== WS 通信（middleware 作服务端） ====================
//
// 后端节点作为 WS 客户端连接 middleware 的 WS 服务端（默认端口 8092，路径 /ws，环境变量 WS_PORT 覆盖，0 关闭）。
// 节点配置项 `"ws": true`（或 "true"）时，该节点的拨测请求改走 WS 通道转发；缺省 false 保持原有 HTTP 转发。
// 现有 HTTP 接口（/v1/* /middleware/*）完全不变，WS 是独立端口上的新增数据面。
//
// 消息信封（JSON 文本帧）：{ "type": "...", "nodeId": "...", "ts": <unix秒>, "data": {...} }
//   - 节点 → middleware：register / ping / pong / probe_result / report / config_result / ota_result
//     其中 report（统计与拨测明细上报）由本服务落库（它同时承担收集中心角色，与 HTTP POST /report 同格式）；
//     config_result 是配置管理指令的应答，按 requestId 交给等待中的请求（见 node_config.go）；
//     ota_result / restart_result 是运维指令的受理与进度应答，按 requestId 更新任务（见 node_ops.go），
//     最终结果以节点重连注册上报的版本/uptime 为准。
//   - middleware → 节点：register_ok / register_error / probe / ping / status / config / ota / restart
//
// probe 消息 data：{ "requestId": "...", "apiType": "tcping", "raw": "qq.com", "query": {"port":"443"} }
// probe_result data：{ "requestId": "...", "status": 200, "body": <JSON 值> }（body 为 JSON 字符串时按原文透传）

type wsMessage struct {
	Type   string          `json:"type"`
	NodeID string          `json:"nodeId,omitempty"`
	TS     int64           `json:"ts"`
	Data   json.RawMessage `json:"data,omitempty"`
}

type wsProbeRequest struct {
	RequestID string            `json:"requestId"`
	APIType   string            `json:"apiType"`
	Raw       string            `json:"raw"`
	Query     map[string]string `json:"query,omitempty"`
}

type wsProbeResult struct {
	RequestID string          `json:"requestId"`
	Status    int             `json:"status"`
	Body      json.RawMessage `json:"body"`
	Error     string          `json:"error,omitempty"`
}

type wsCommand struct {
	Command string          `json:"command"`
	Data    json.RawMessage `json:"data,omitempty"`
}

type wsPeer struct {
	conn *websocket.Conn
	id   string
	// lastAtomic 最后收到消息的时间（unix nano）。读循环写、maintenanceLoop 读，
	// 跨 goroutine 且不在 s.mu 保护内，必须原子访问
	lastAtomic atomic.Int64
	// version / caps 来自注册报文：配置管理面靠 capabilities 判断节点能不能理解 config 指令，
	// 老节点收到不认识的指令会静默忽略，只能白等超时。
	version string
	caps    []string
	// 连接建立时刻与节点自报的进程 uptime（注册那一刻），
	// 节点升级页用它们区分「连了多久」和「进程跑了多久」。
	connectedAt   time.Time
	uptimeSeconds int64
	startedAt     int64
}

type wsServer struct {
	mu    sync.Mutex
	peers map[string]*wsPeer

	// 待接入列表：连上来但还没在 nodes 表登记的节点，见 ws_pending.go
	pendingMu sync.Mutex
	pending   map[string]*wsPendingNode

	probeMu   sync.Mutex
	probeWait map[string]chan wsProbeResult

	// 配置管理指令（type=config）的应答等待表，见 node_config.go
	configMu   sync.Mutex
	configWait map[string]chan wsConfigReply

	// 统计
	statMu    sync.Mutex
	totalReqs int64
	errReqs   int64
	startedAt time.Time
}

func newWSServer() *wsServer {
	return &wsServer{
		peers:      make(map[string]*wsPeer),
		pending:    make(map[string]*wsPendingNode),
		probeWait:  make(map[string]chan wsProbeResult),
		configWait: make(map[string]chan wsConfigReply),
		startedAt:  time.Now(),
	}
}

func (s *wsServer) Handler(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: []string{"*"},
	})
	if err != nil {
		log.Printf("[ws] accept failed: %v", err)
		return
	}
	defer c.Close(websocket.StatusInternalError, "closed")

	ctx := r.Context()
	peer := &wsPeer{conn: c}
	peer.lastAtomic.Store(time.Now().UnixNano())
	registered := false

	// 读循环
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			if !registered {
				log.Printf("[ws] peer closed before register")
			} else {
				log.Printf("[ws] node %s disconnected: %v", peer.id, err)
			}
			break
		}

		var msg wsMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			log.Printf("[ws] invalid message from %s: %v", peer.id, err)
			continue
		}
		peer.lastAtomic.Store(time.Now().UnixNano())

		// ===== 数据阶段 =====
		switch msg.Type {
		case "register":
			var reg struct {
				NodeID        string   `json:"nodeId"`
				Key           string   `json:"key"` // 注册凭证：与 setting.json / nodes 表里的 wsKey 比对
				Version       string   `json:"version"`
				Capabilities  []string `json:"capabilities"`
				UptimeSeconds int64    `json:"uptimeSeconds"` // 节点进程运行时长（新版节点才报）
				StartedAt     int64    `json:"startedAt"`     // 节点进程启动时刻（unix 秒）
			}
			_ = json.Unmarshal(msg.Data, &reg)
			if reg.NodeID == "" {
				s.sendJSON(c, wsMessage{Type: "register_error", Data: mustRaw(wsCommand{Command: "empty nodeId"})})
				continue
			}
			if registered {
				s.sendJSON(c, wsMessage{Type: "register_error", Data: mustRaw(wsCommand{Command: "already registered"})})
				continue
			}
			// 先连后接：库里和配置里都没有这个节点，就先记进待接入列表，
			// 管理员在后台新增节点时选中它、确认接入后才放行。
			if !nodeKnown(reg.NodeID) {
				from := clientIP(r)
				s.notePending(wsRegisterInfo{
					NodeID:       reg.NodeID,
					Key:          reg.Key,
					Version:      reg.Version,
					Capabilities: reg.Capabilities,
					Remote:       from,
				})
				log.Printf("[ws] pending node %s from %s waiting for approval", reg.NodeID, from)
				s.sendJSON(c, wsMessage{Type: "register_error", Data: mustRaw(struct {
					Code    int    `json:"code"`
					Command string `json:"command"`
				}{Code: 403, Command: "pending approval, ask the admin to admit this node"})})
				c.Close(websocket.StatusPolicyViolation, "pending approval")
				return
			}
			// 注册 key 校验：节点配置了 wsKeys[节点id] 就必须传对 key，否则 401 并断开；
			// 未配置 key 的节点（开放）无需传 key
			if expected := lookupWSKey(reg.NodeID); expected != "" && reg.Key != expected {
				log.Printf("[ws] AUTH FAILED for node %s: invalid key", reg.NodeID)
				s.sendJSON(c, wsMessage{Type: "register_error", Data: mustRaw(struct {
					Code    int    `json:"code"`
					Command string `json:"command"`
				}{Code: 401, Command: "invalid key"})})
				c.Close(websocket.StatusPolicyViolation, "invalid key")
				return
			}
			registered = true
			peer.id = reg.NodeID
			peer.version = reg.Version
			peer.caps = reg.Capabilities
			peer.connectedAt = time.Now()
			peer.uptimeSeconds = reg.UptimeSeconds
			peer.startedAt = reg.StartedAt
			// 接入成功，待接入列表里的同名记录可以清掉（管理员刚确认过的那个节点）。
			s.clearPending(reg.NodeID)
			s.mu.Lock()
			// 同 id 新连接替换旧连接（旧连接由读循环自然退出）
			if old, ok := s.peers[reg.NodeID]; ok && old.conn != c {
				old.conn.Close(websocket.StatusPolicyViolation, "replaced by new connection")
			}
			s.peers[reg.NodeID] = peer
			s.mu.Unlock()
			log.Printf("[ws] node registered: %s", reg.NodeID)
			// 连接统计 + 把在途的 OTA/重启任务按「节点真的重连了」收尾（见 node_ops.go）。
			// 顺序放在 peers 赋值之后：此时 nodePeer 已能读到新版本。
			recordNodeConnected(reg.NodeID, reg.Version)
			noteNodeRegistered(reg.NodeID, reg.Version, reg.UptimeSeconds)
			s.sendJSON(c, wsMessage{Type: "register_ok", NodeID: reg.NodeID, TS: time.Now().Unix(), Data: mustRaw(struct {
				Heartbeat int `json:"heartbeatSeconds"`
			}{Heartbeat: 20})})

		case "probe_result":
			if !registered {
				continue
			}
			var res wsProbeResult
			if err := json.Unmarshal(msg.Data, &res); err != nil {
				log.Printf("[ws] bad probe_result from %s: %v", peer.id, err)
				continue
			}
			s.probeMu.Lock()
			ch, ok := s.probeWait[res.RequestID]
			delete(s.probeWait, res.RequestID)
			s.probeMu.Unlock()
			if ok {
				ch <- res
			}

		case "pong":
			// 心跳应答，仅刷新 last

		case "ping":
			// 节点主动心跳：回 pong
			if registered {
				s.sendJSON(c, wsMessage{Type: "pong", NodeID: peer.id, TS: time.Now().Unix()})
			}

		case "report":
			// 这个服务同时承担收集中心角色：节点经 WS 广播的 report 直接落库。
			// data 字段是节点上报的 JSON（与 HTTP POST /report 同格式），解析失败就丢弃，不影响连接。
			var payload ReportPayload
			if err := json.Unmarshal(msg.Data, &payload); err == nil {
				for i := range payload.Probes {
					if payload.Probes[i].Source == "" {
						payload.Probes[i].Source = "ws"
					}
				}
				reportStore.AddReport(payload)
			} else {
				log.Printf("[ws] drop invalid report from %s: %v", peer.id, err)
			}

		case "config_result":
			// 配置管理应答（本服务下发的 type=config）：按 requestId 交给等待中的请求，
			// 见 node_config.go。没有对应等待者说明是超时后才回来的，丢弃即可。
			var reply wsConfigReply
			if err := json.Unmarshal(msg.Data, &reply); err != nil {
				log.Printf("[ws] bad config_result from %s: %v", peer.id, err)
				continue
			}
			s.configMu.Lock()
			ch, ok := s.configWait[reply.RequestID]
			delete(s.configWait, reply.RequestID)
			s.configMu.Unlock()
			if ok {
				ch <- reply
			}

		case "ota_result", "restart_result":
			// 运维指令的进度/受理应答：按 requestId 更新任务并唤醒等待方（见 node_ops.go）。
			// OTA 的最终结果不在这里——执行完节点会重启断连，以重新注册上报的版本为准。
			if registered {
				wsNoteOpsFrame(peer.id, msg.Data)
			}

		default:
			log.Printf("[ws] unknown message type from %s: %s", peer.id, msg.Type)
		}
	}

	// 断开清理
	if registered {
		s.mu.Lock()
		active := s.peers[peer.id] == peer
		if active {
			delete(s.peers, peer.id)
		}
		s.mu.Unlock()
		// 只有「当前有效连接」断开才算掉线：同 id 新连接顶替旧连接时，
		// 旧连接也会走到这里，那是重连不是掉线，计进去会让次数虚高。
		if active {
			recordNodeDisconnected(peer.id)
		}
	}
}

// sendJSON 发送 JSON 消息并返回写错误（写失败意味着对端连接已不可用，调用方应尽快失败）
func (s *wsServer) sendJSON(c *websocket.Conn, msg wsMessage) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Write(ctx, websocket.MessageText, mustRaw(msg))
}

// RequestProbe 通过 WS 通道向指定节点发送拨测请求并等待结果（超时返回错误）。
func (s *wsServer) RequestProbe(nodeID, apiType, raw string, query map[string]string, timeout time.Duration) (int, []byte, error) {
	s.mu.Lock()
	peer, ok := s.peers[nodeID]
	s.mu.Unlock()
	if !ok || peer.conn == nil {
		return 0, nil, fmt.Errorf("ws node %s not connected", nodeID)
	}

	reqID := fmt.Sprintf("m%d-%d", time.Now().UnixNano(), genSeq())
	ch := make(chan wsProbeResult, 1)
	s.probeMu.Lock()
	s.probeWait[reqID] = ch
	s.probeMu.Unlock()
	defer func() {
		s.probeMu.Lock()
		delete(s.probeWait, reqID)
		s.probeMu.Unlock()
	}()

	payload := wsProbeRequest{RequestID: reqID, APIType: apiType, Raw: raw, Query: query}
	if err := s.sendJSON(peer.conn, wsMessage{Type: "probe", NodeID: nodeID, TS: time.Now().Unix(), Data: mustRaw(payload)}); err != nil {
		// 连接已死（写失败立刻可知），直接返回错误，不再让请求干等满超时
		s.statMu.Lock()
		s.errReqs++
		s.statMu.Unlock()
		return 0, nil, fmt.Errorf("ws probe send failed for node %s: %w", nodeID, err)
	}

	s.statMu.Lock()
	s.totalReqs++
	s.statMu.Unlock()

	select {
	case res := <-ch:
		if res.Error != "" {
			s.statMu.Lock()
			s.errReqs++
			s.statMu.Unlock()
			return 0, nil, fmt.Errorf("ws probe error: %s", res.Error)
		}
		body := res.Body
		// body 为 JSON 字符串时按原文透传（兼容文本响应）
		if len(body) > 0 && body[0] == '"' {
			var str string
			if json.Unmarshal(body, &str) == nil {
				body = []byte(str)
			}
		}
		return res.Status, body, nil
	case <-time.After(timeout):
		s.statMu.Lock()
		s.errReqs++
		s.statMu.Unlock()
		return 0, nil, fmt.Errorf("ws probe timeout for node %s", nodeID)
	}
}

// wsConfigReply 是节点对 type=config 指令的应答（对应 src/config_api.go 的 wsConfigResult）。
// 字段名与节点侧 JSON 保持一致：restartRequired 是本次真的变了的键，
// restartRequiredKeys 是"哪些键属于需重启类"的元信息。
type wsConfigReply struct {
	RequestID string `json:"requestId,omitempty"`
	Action    string `json:"action"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`

	Source           string         `json:"source,omitempty"`
	Applied          []string       `json:"applied,omitempty"`
	Unknown          []string       `json:"unknown,omitempty"`
	RestartRequired  []string       `json:"restartRequired,omitempty"`
	Persisted        bool           `json:"persisted,omitempty"`
	Config           map[string]any `json:"config,omitempty"`
	ProtectedIgnored []string       `json:"protectedIgnored,omitempty"`

	SecretKeys          []string `json:"secretKeys,omitempty"`
	RestartKeys         []string `json:"restartRequiredKeys,omitempty"`
	RemoteProtectedKeys []string `json:"remoteProtectedKeys,omitempty"`
}

// wsConfigRequest 是下发给节点的配置指令 data（type=config）。
type wsConfigRequest struct {
	RequestID string         `json:"requestId"`
	Action    string         `json:"action"`
	Config    map[string]any `json:"config,omitempty"`
	Persist   bool           `json:"persist"`
}

// RequestConfig 通过 WS 通道下发配置指令并等待应答。
func (s *wsServer) RequestConfig(nodeID, action string, cfg map[string]any, persist bool, timeout time.Duration) (*wsConfigReply, error) {
	s.mu.Lock()
	peer, ok := s.peers[nodeID]
	s.mu.Unlock()
	if !ok || peer.conn == nil {
		return nil, fmt.Errorf("ws node %s not connected", nodeID)
	}

	reqID := fmt.Sprintf("c%d-%d", time.Now().UnixNano(), genSeq())
	ch := make(chan wsConfigReply, 1)
	s.configMu.Lock()
	s.configWait[reqID] = ch
	s.configMu.Unlock()
	defer func() {
		s.configMu.Lock()
		delete(s.configWait, reqID)
		s.configMu.Unlock()
	}()

	payload := wsConfigRequest{RequestID: reqID, Action: action, Config: cfg, Persist: persist}
	if err := s.sendJSON(peer.conn, wsMessage{Type: "config", NodeID: nodeID, TS: time.Now().Unix(), Data: mustRaw(payload)}); err != nil {
		return nil, fmt.Errorf("ws config send failed for node %s: %w", nodeID, err)
	}

	select {
	case reply := <-ch:
		return &reply, nil
	case <-time.After(timeout):
		return nil, fmt.Errorf("ws config timeout for node %s（节点可能不认这条指令或已断开）", nodeID)
	}
}

// nodeInfo 返回节点注册时报的版本与能力清单；connected=false 表示当前没有 WS 连接。
func (s *wsServer) nodeInfo(id string) (version string, caps []string, connected bool) {
	if s == nil {
		return "", nil, false
	}
	s.mu.Lock()
	p, ok := s.peers[id]
	s.mu.Unlock()
	if !ok {
		return "", nil, false
	}
	return p.version, p.caps, true
}

// nodeOnline 返回该节点当前是否有已注册的 WS 连接，以及最后活跃时间（unix 毫秒）。
// 供 /admin/nodes 与 WS 快照显示在线状态，不改变连接本身。
func (s *wsServer) nodeOnline(id string) (bool, int64) {
	if s == nil {
		return false, 0
	}
	s.mu.Lock()
	p, ok := s.peers[id]
	s.mu.Unlock()
	if !ok {
		return false, 0
	}
	return true, p.lastAtomic.Load() / int64(time.Millisecond)
}

// nodePeer 返回已注册连接的 peer（用于读版本、能力、连接时刻）。
// 这些字段在注册时一次性写入、之后不再改动，所以解锁后读是安全的；
// 不要通过它写 conn，发送统一走 sendToNode（内部按 id 重新取连接）。
func (s *wsServer) nodePeer(id string) (bool, *wsPeer) {
	if s == nil {
		return false, nil
	}
	s.mu.Lock()
	p, ok := s.peers[id]
	s.mu.Unlock()
	if !ok {
		return false, nil
	}
	return true, p
}

// sendToNode 向指定节点发一帧指令；节点不在线或写失败都返回错误。
// 与 RequestProbe/RequestConfig 不同，它不等应答——OTA / 重启的应答是异步多帧的。
func (s *wsServer) sendToNode(nodeID string, msg wsMessage) error {
	if s == nil {
		return fmt.Errorf("ws server not started")
	}
	ok, p := s.nodePeer(nodeID)
	if !ok || p.conn == nil {
		return fmt.Errorf("ws node %s not connected", nodeID)
	}
	if err := s.sendJSON(p.conn, msg); err != nil {
		return fmt.Errorf("ws send to node %s failed: %w", nodeID, err)
	}
	return nil
}

// Start 启动 WS 服务端（阻塞）。
func (s *wsServer) Start(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.Handler)
	// 仪表盘实时数据（管理端长连接）：与节点 WS 复用同一个监听端口。
	// 走这里而不是 fiber 主端口，是因为 Fiber v3 没有官方 websocket 中间件，
	// 用 adaptor 转 net/http 在 hijack 后响应写不回去（客户端会看到 HTTP/0.9）。
	mux.HandleFunc("/admin/ws", adminWSHandler)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("[ws] server listening on %s/ws (node) and %s/admin/ws (dashboard)", addr, addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("[ws] server stopped: %v", err)
	}
}

// maintenanceLoop 心跳 + 状态上报（middleware → 节点）。
func (s *wsServer) maintenanceLoop() {
	for {
		time.Sleep(20 * time.Second)
		s.mu.Lock()
		peers := make([]*wsPeer, 0, len(s.peers))
		for _, p := range s.peers {
			peers = append(peers, p)
		}
		s.mu.Unlock()

		s.statMu.Lock()
		stats := struct {
			UptimeSeconds int64 `json:"uptimeSeconds"`
			TotalRequests int64 `json:"totalRequests"`
			ErrorRequests int64 `json:"errorRequests"`
			ConnectedAt   int64 `json:"connectedAt"`
		}{
			UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
			TotalRequests: s.totalReqs,
			ErrorRequests: s.errReqs,
		}
		s.statMu.Unlock()

		for _, p := range peers {
			// 空闲剔除：超过 75s（约 3 个心跳周期）没有任何消息的节点视为僵死。
			// 不剔除的话死连接会永久占位，路由到它的探测全部干等超时
			s.mu.Lock()
			idle := time.Since(time.Unix(0, p.lastAtomic.Load()))
			s.mu.Unlock()
			if idle > 75*time.Second {
				log.Printf("[ws] node %s idle for %s, evicting", p.id, idle.Round(time.Second))
				p.conn.Close(websocket.StatusPolicyViolation, "idle timeout")
				s.mu.Lock()
				if cur, ok := s.peers[p.id]; ok && cur == p {
					delete(s.peers, p.id)
					s.mu.Unlock()
					// 连接是被判僵死后主动关的，读循环退出时 map 里已经没有它，
					// 那边不会再计一次，这里补上（否则掉线次数会漏掉最需要看见的一种）。
					recordNodeDisconnected(p.id)
				} else {
					s.mu.Unlock()
				}
				continue
			}
			// 心跳
			s.sendJSON(p.conn, wsMessage{Type: "ping", NodeID: p.id, TS: time.Now().Unix()})
			// 状态/统计上报
			s.sendJSON(p.conn, wsMessage{Type: "status", NodeID: p.id, TS: time.Now().Unix(), Data: mustRaw(stats)})
		}
	}
}

// genSeq 自增序号（进程内）。
var seqMu sync.Mutex
var seq int64

func genSeq() int64 {
	seqMu.Lock()
	defer seqMu.Unlock()
	seq++
	return seq
}

func mustRaw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// ==================== 指令处理与超时 ====================

// wsProbeTimeout 拨测超时：复用 HTTP_TIMEOUT（默认 30s）
func wsProbeTimeout() time.Duration {
	t := HTTP_TIMEOUT
	if t <= 0 {
		t = 30
	}
	return time.Duration(t) * time.Second
}
