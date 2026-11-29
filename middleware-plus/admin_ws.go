package main

// 仪表盘实时数据通道：GET /admin/ws?token=<JWT>&hours=1
//
// 为什么用 WS：前端原来每 15 秒轮询 /admin/usage、/admin/nodes、/admin/probes，
// 既占连接又容易被限流。改成一条长连接后，服务端每 3 秒主动推一份快照，
// 客户端不再发请求，429 也就无从产生（管理接口本身也已从限流里摘出）。
//
// 鉴权：浏览器的 WebSocket API 不能设请求头，所以 token 走 query（也兼容 Bearer 头）。
// 协议：
//   服务端 → 客户端  {type:"snapshot", ts, hours, limit, usage, nodes, probes, probeTotal}
//   客户端 → 服务端  {type:"hours", hours:24}   切换统计窗口，下一帧即按新窗口算
//   客户端 → 服务端  {type:"limit", limit:50}   切换明细条数，同样下一帧生效
//
// Fiber v3 没有官方 websocket 中间件（contrib 那个只支持 fiber v2），
// 所以用 adaptor 把 net/http 处理器挂上去，连接由 coder/websocket 接管。

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// realtimePayload 是推给前端的快照，字段与三个 HTTP 接口的响应保持一致，
// 前端可以直接把 usage/nodes/probes 当成接口返回值用。
type realtimePayload struct {
	Type       string        `json:"type"`
	TS         int64         `json:"ts"`
	Hours      int           `json:"hours"`
	Limit      int           `json:"limit"`
	Usage      usageResponse `json:"usage"`
	Nodes      []nodeRow     `json:"nodes"`
	Probes     []ProbeItem   `json:"probes"`
	ProbeTotal int           `json:"probeTotal"`
}

// 快照推送间隔：3 秒。比起前端 15 秒轮询，延迟更低且请求量恒定。
const realtimePushInterval = 3 * time.Second

// 明细条数上限：一次推 200 行已经够看，再多不如去导出。
const realtimeProbeLimitMax = 200

// buildSnapshot 一次性组好整页数据，减少前端多次往返。
func buildSnapshot(hours, limit int) realtimePayload {
	nodes, err := buildNodeRows(hours)
	if err != nil {
		log.Printf("[admin-ws] build nodes failed: %v", err)
		nodes = []nodeRow{}
	}
	items, total := queryProbes(probeFilter{
		Since:  time.Now().UTC().Add(-time.Duration(hours) * time.Hour),
		Limit:  limit,
		Offset: 0,
	})
	return realtimePayload{
		Type:       "snapshot",
		TS:         nowMillis(),
		Hours:      hours,
		Limit:      limit,
		Usage:      buildUsage(hours),
		Nodes:      nodes,
		Probes:     items,
		ProbeTotal: total,
	}
}

// snapshotCache 按 (hours, limit) 缓存最近一次 buildSnapshot 的结果，TTL 略短于推送间隔。
// 每个 adminWSHandler 连接都是独立 goroutine、各自每 3 秒调一次 buildSnapshot——它和
// Usage/Series/NodeStats/NodeSeries/StatusCodes/QueryProbes 一样要对 stats/probes 做一次
// 全量线性扫描，开着多个管理后台标签页（通常都用默认 hours/limit）就是同一份计算重复算
// N 遍。缓存命中时直接复用上一次的结果，多个连接共享同一份快照而不是各自重新扫描。
const snapshotCacheTTL = 2500 * time.Millisecond

type snapshotCacheEntry struct {
	payload realtimePayload
	expires time.Time
}

var (
	snapshotCacheMu sync.Mutex
	snapshotCache   = map[string]snapshotCacheEntry{}
)

func cachedSnapshot(hours, limit int) realtimePayload {
	key := strconv.Itoa(hours) + "|" + strconv.Itoa(limit)
	now := time.Now()

	snapshotCacheMu.Lock()
	if e, ok := snapshotCache[key]; ok && now.Before(e.expires) {
		snapshotCacheMu.Unlock()
		return e.payload
	}
	snapshotCacheMu.Unlock()

	payload := buildSnapshot(hours, limit)

	snapshotCacheMu.Lock()
	snapshotCache[key] = snapshotCacheEntry{payload: payload, expires: now.Add(snapshotCacheTTL)}
	snapshotCacheMu.Unlock()
	return payload
}

// adminWSHandler 处理实时数据长连接。
func adminWSHandler(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
			token = strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		}
	}
	if _, err := parseJWT(token); err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
		return
	}

	// 浏览器会带 Origin，代理后 Host 可能与 Origin 不同，这里不做同源校验
	// （鉴权已由上面的 JWT 完成）。
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		log.Printf("[admin-ws] accept failed: %v", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)

	hours := int32(clampInt(r.URL.Query().Get("hours"), 1, 1, 720))
	limit := int32(clampInt(r.URL.Query().Get("limit"), 10, 1, realtimeProbeLimitMax))

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// 读循环：只处理切换窗口的消息；连接断开时取消推送。
	go func() {
		defer cancel()
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var msg struct {
				Type  string `json:"type"`
				Hours int    `json:"hours"`
				Limit int    `json:"limit"`
			}
			if json.Unmarshal(data, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "hours":
				atomic.StoreInt32(&hours, int32(clampInt(strconv.Itoa(msg.Hours), int(hours), 1, 720)))
			case "limit":
				atomic.StoreInt32(&limit, int32(clampInt(strconv.Itoa(msg.Limit), int(limit), 1, realtimeProbeLimitMax)))
			}
		}
	}()

	// 首帧立刻推（页面不用等 3 秒），之后按固定间隔推。
	ticker := time.NewTicker(realtimePushInterval)
	defer ticker.Stop()
	for {
		payload := cachedSnapshot(int(atomic.LoadInt32(&hours)), int(atomic.LoadInt32(&limit)))
		buf, err := json.Marshal(payload)
		if err != nil {
			log.Printf("[admin-ws] marshal failed: %v", err)
			return
		}
		writeCtx, writeCancel := context.WithTimeout(ctx, 5*time.Second)
		err = conn.Write(writeCtx, websocket.MessageText, buf)
		writeCancel()
		if err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
