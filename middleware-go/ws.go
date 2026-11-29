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
//     其中 report（统计与拨测明细上报）与 config_result / ota_result（远程运维应答）的消费者是
//     收集中心 ipw-boce，本中间件只是转发与拨测代理，收到即丢弃（见下方 switch 内注释）。
//   - middleware → 节点：register_ok / register_error / probe / ping / status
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
}

type wsServer struct {
	mu    sync.Mutex
	peers map[string]*wsPeer

	probeMu   sync.Mutex
	probeWait map[string]chan wsProbeResult
	// probeNode 记录 reqID → nodeID，供连接被替换/判定断开时快速失败其名下在途探测，
	// 不必干等到 RequestProbe 的超时才发现对端早就换人/没了。
	probeNode map[string]string

	// 统计
	statMu    sync.Mutex
	totalReqs int64
	errReqs   int64
	startedAt time.Time
}

func newWSServer() *wsServer {
	return &wsServer{
		peers:     make(map[string]*wsPeer),
		probeWait: make(map[string]chan wsProbeResult),
		probeNode: make(map[string]string),
		startedAt: time.Now(),
	}
}

// failPending 让挂在 nodeID 名下、仍在等待 probe_result 的请求立即失败，而不是干等到
// RequestProbe 的超时。连接被新连接替换、被判定空闲、或读循环退出时调用：旧连接不会再
// 收到 probe_result，继续等待只是白白占用调用方的 HTTP 客户端与 goroutine 到超时。
func (s *wsServer) failPending(nodeID, reason string) {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	for reqID, nid := range s.probeNode {
		if nid != nodeID {
			continue
		}
		if ch, ok := s.probeWait[reqID]; ok {
			delete(s.probeWait, reqID)
			delete(s.probeNode, reqID)
			ch <- wsProbeResult{RequestID: reqID, Error: reason}
		}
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
				NodeID string `json:"nodeId"`
				Key    string `json:"key"` // 注册凭证：与 setting.json wsKeys 配置比对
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
			// 注册 key 校验：节点配置了 wsKeys[节点id] 就必须传对 key，否则 401 并断开；
			// 未配置 key 的节点（开放）无需传 key —— 但这意味着任何人都能用这个 nodeId 注册，
			// 顶替/冒充该节点身份，运营侧应当看到明确告警而不是静默放行。
			expected := lookupWSKey(reg.NodeID)
			if expected == "" {
				log.Printf("[ws] WARN node %s has no ws-keys entry configured, accepting unauthenticated registration (anyone can claim this nodeId)", reg.NodeID)
			} else if reg.Key != expected {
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
			s.mu.Lock()
			// 同 id 新连接替换旧连接（旧连接由读循环自然退出）
			replaced := false
			if old, ok := s.peers[reg.NodeID]; ok && old.conn != c {
				old.conn.Close(websocket.StatusPolicyViolation, "replaced by new connection")
				replaced = true
			}
			s.peers[reg.NodeID] = peer
			s.mu.Unlock()
			if replaced {
				// 旧连接名下还在等 probe_result 的请求没必要陪它一起等满超时——
				// 新连接已经顶替上线，旧连接的应答永远不会再来了。
				s.failPending(reg.NodeID, "ws connection replaced by new connection")
			}
			log.Printf("[ws] node registered: %s", reg.NodeID)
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

		case "report", "config_result", "ota_result":
			// 协议已知、但本中间件不消费的帧 —— 刻意显式列出、收到即丢弃，绝不能落到 default：
			//   - report：节点按 report-interval-seconds 把统计与拨测明细**广播给所有在线 ws 连接**（多活），
			//     它的消费者是收集中心 ipw-boce（中间件不在转发路径上采集，不落库也不计数）。
			//   - config_result / ota_result：只在对端下发过 config / ota 指令后才会出现，本中间件不下发
			//     这类指令（远程运维归收集中心），因此正常情形收不到。
			// 注意：这几个帧曾落到 default 被当成"未知消息"打印，节点每个上报周期刷一行
			// （如 "unknown message type from cn-jiangsu: report"），日志噪音随节点数 × 上报频率线性增长。

		default:
			log.Printf("[ws] unknown message type from %s: %s", peer.id, msg.Type)
		}
	}

	// 断开清理
	if registered {
		s.mu.Lock()
		if s.peers[peer.id] == peer {
			delete(s.peers, peer.id)
		}
		s.mu.Unlock()
		// 读循环退出：这条连接名下在途的探测永远不会再收到应答，立即失败而不是等满超时
		s.failPending(peer.id, "ws connection closed")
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
	s.probeNode[reqID] = nodeID
	s.probeMu.Unlock()
	defer func() {
		s.probeMu.Lock()
		delete(s.probeWait, reqID)
		delete(s.probeNode, reqID)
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

// Start 启动 WS 服务端（阻塞）。
func (s *wsServer) Start(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", s.Handler)
	srv := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("[ws] server listening on %s/ws", addr)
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
				}
				s.mu.Unlock()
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
