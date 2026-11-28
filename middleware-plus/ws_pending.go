package main

// WS 节点「先连后接」：节点在 nodes 表里还没有记录时，注册报文先落到待接入列表，
// 管理员在后台新增节点里选中它、确认接入，WS Key 直接取自注册报文里的 token。
//
// 为什么不直接放行：未登记的节点 ID 不可信（任何人都能自报一个 ID 连上来），
// 所以这里只记录「它连过、它自称是谁、它带的 token 是什么」，接入动作仍由管理员点确认。
// 节点收到 register_error 后会按 30s 间隔重试注册，接入后下一次重试即成功，不需要改节点代码。

import (
	"sort"
	"time"

	"github.com/gofiber/fiber/v3"
)

const (
	// pendingTTL 内没再发起注册的记录会被清掉；节点约 30s 重试一次，10 分钟足够。
	pendingTTL = 10 * time.Minute
	// pendingMax 防止陌生连接刷爆内存。
	pendingMax = 200
)

// wsPendingNode 是一条待接入记录，字段直接回给前端。
type wsPendingNode struct {
	NodeID       string   `json:"nodeId"`
	Key          string   `json:"key"` // 注册报文里的 token，接入时直接当 ws-key
	Version      string   `json:"version"`
	Capabilities []string `json:"capabilities"`
	Remote       string   `json:"remote"`
	FirstSeen    int64    `json:"firstSeen"` // unix 毫秒
	LastSeen     int64    `json:"lastSeen"`
	Attempts     int      `json:"attempts"` // 尝试注册次数，用来判断节点是否还在重试
}

// wsRegisterInfo 是注册报文里与本流程相关的字段。
type wsRegisterInfo struct {
	NodeID       string
	Key          string
	Version      string
	Capabilities []string
	Remote       string
}

// notePending 记录/刷新一条待接入信息。同一个节点 ID 重复注册只更新最后尝试时间。
func (s *wsServer) notePending(reg wsRegisterInfo) {
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	now := nowMillis()
	p, ok := s.pending[reg.NodeID]
	if !ok {
		p = &wsPendingNode{NodeID: reg.NodeID, FirstSeen: now}
		s.pending[reg.NodeID] = p
	}
	p.Key = reg.Key
	p.Version = reg.Version
	p.Capabilities = reg.Capabilities
	p.Remote = reg.Remote
	p.LastSeen = now
	p.Attempts++

	// 清理：过期的直接丢；仍然超出上限就按最后尝试时间淘汰最旧的。
	ttl := int64(pendingTTL / time.Millisecond)
	for id, item := range s.pending {
		if now-item.LastSeen > ttl {
			delete(s.pending, id)
		}
	}
	if len(s.pending) > pendingMax {
		oldestID, oldest := "", int64(1<<62)
		for id, item := range s.pending {
			if item.LastSeen < oldest {
				oldestID, oldest = id, item.LastSeen
			}
		}
		if oldestID != "" {
			delete(s.pending, oldestID)
		}
	}
}

// clearPending 节点注册成功后清掉待接入记录。
func (s *wsServer) clearPending(id string) {
	s.pendingMu.Lock()
	delete(s.pending, id)
	s.pendingMu.Unlock()
}

// pendingList 按最后尝试时间倒序返回，最新的连接排前面。
func (s *wsServer) pendingList() []wsPendingNode {
	s.pendingMu.Lock()
	items := make([]wsPendingNode, 0, len(s.pending))
	for _, p := range s.pending {
		items = append(items, *p)
	}
	s.pendingMu.Unlock()
	sort.Slice(items, func(i, j int) bool { return items[i].LastSeen > items[j].LastSeen })
	return items
}

// nodeKnown 判断节点是否已经配置过（库里有记录，或 setting.json / 环境变量里配了节点池）。
// 只有完全没配置过的节点才进待接入列表，避免把「key 填错的老节点」也当新节点接入。
func nodeKnown(id string) bool {
	if _, _, ok := lookupNodeToken(id); ok {
		return true
	}
	if lookupWSKey(id) != "" {
		return true
	}
	for _, n := range flattenStack(API_BASE_URLS) {
		if n.ID == id {
			return true
		}
	}
	for _, n := range IP_LOCATION_APIS {
		if n.ID == id {
			return true
		}
	}
	return false
}

// adminPendingNodesHandler GET /admin/pending-nodes —— 列出连上来但还没接入的 WS 节点。
func adminPendingNodesHandler(c fiber.Ctx) error {
	items := []wsPendingNode{}
	if wsSrv != nil {
		items = wsSrv.pendingList()
	}
	return c.JSON(fiber.Map{"items": items, "total": len(items)})
}

// setupPendingNodesHandler GET /setup/pending-nodes —— 向导第三步选「已经连上来的 WS 节点」。
// 只在向导正停在第三步时可用：这些节点 ID 与 token 不该在别的时候对外公开。
// 已经接入过（库里有同 ID）的不再列出，避免选中后保存才报重复。
func setupPendingNodesHandler(c fiber.Ctx) error {
	if !requireSetupStep(c, "node") {
		return nil
	}
	items := []wsPendingNode{}
	if wsSrv != nil {
		items = wsSrv.pendingList()
	}
	known := map[string]bool{}
	if nodes, err := loadNodes(appDB); err == nil {
		for _, n := range nodes {
			known[n.ID] = true
		}
	}
	out := make([]wsPendingNode, 0, len(items))
	for _, it := range items {
		if !known[it.NodeID] {
			out = append(out, it)
		}
	}
	return c.JSON(fiber.Map{"items": out, "total": len(out)})
}
