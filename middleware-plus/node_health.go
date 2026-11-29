package main

// 节点在线状态判定。
//
// 两类节点的「在线」含义不同：
//   - WS 节点：长连接在 = 在线，不在 = 离线。连接断开是确定事件，不会误判。
//   - HTTP 节点：没有长连接可看，只能看最近一次转发结果。5 分钟内成功转发过 = 在线；
//     最近一次尝试失败且之后没成功过 = 离线；这 5 分钟内没有流量 = 未知（idle）。
//     不能用「没流量就离线」来判定，否则夜里没请求的节点会整片变红。

import (
	"sync"
	"time"
)

const (
	nodeStatusOnline  = "online"
	nodeStatusOffline = "offline"
	nodeStatusIdle    = "idle" // 无观测：HTTP 节点近期没有流量，判断不了
)

// nodeOnlineWindowMs HTTP 节点「最近活动」的有效期。
const nodeOnlineWindowMs int64 = 5 * 60 * 1000

// nodeAttemptStaleMs 超过这么久没有任何转发尝试，就认为这个节点 id 已经不再使用，
// 清理 nodeAttempts 里对应的条目（见 recordNodeAttempt）。
const nodeAttemptStaleMs int64 = 24 * 60 * 60 * 1000

// nodeAttempt 记录 HTTP 节点最近一次转发的成败（unix 毫秒）。
type nodeAttempt struct {
	lastTry int64 // 最后一次尝试，无论成败
	lastOK  int64 // 最后一次拿到上游响应
}

var (
	nodeAttemptMu sync.Mutex
	nodeAttempts  = map[string]*nodeAttempt{}
)

// recordNodeAttempt 由转发路径调用，记录一次 HTTP 转发结果。
func recordNodeAttempt(nodeID string, ok bool) {
	if nodeID == "" {
		return
	}
	now := time.Now().UnixMilli()
	nodeAttemptMu.Lock()
	a := nodeAttempts[nodeID]
	if a == nil {
		a = &nodeAttempt{}
		nodeAttempts[nodeID] = a
	}
	a.lastTry = now
	if ok {
		a.lastOK = now
	}
	// 顺带清理长期不再出现的节点 id（节点被删除/改名后，旧 id 不会再有转发请求经过
	// 这里，但条目会一直留着）。只在条目数明显超出任何合理节点池规模时才扫描一次，
	// 阈值足够大，不会误删仍在用、只是暂时安静的节点。
	if len(nodeAttempts) > 1000 {
		for id, att := range nodeAttempts {
			if now-att.lastTry > nodeAttemptStaleMs {
				delete(nodeAttempts, id)
			}
		}
	}
	nodeAttemptMu.Unlock()
}

// forgetNodeAttempt 删除节点时清掉它的存活探测缓存，避免无主条目一直占着内存。
func forgetNodeAttempt(nodeID string) {
	if nodeID == "" {
		return
	}
	nodeAttemptMu.Lock()
	delete(nodeAttempts, nodeID)
	nodeAttemptMu.Unlock()
}

// nodeHealthFor 返回节点状态与最后活跃时间（unix 毫秒，0 表示未知）。
func nodeHealthFor(n NodeRecord) (status string, lastSeen int64) {
	if n.WS {
		if wsSrv != nil {
			if ok, seen := wsSrv.nodeOnline(n.ID); ok {
				return nodeStatusOnline, seen
			}
		}
		return nodeStatusOffline, 0
	}

	nodeAttemptMu.Lock()
	a := nodeAttempts[n.ID]
	nodeAttemptMu.Unlock()
	if a == nil {
		return nodeStatusIdle, 0
	}

	now := time.Now().UnixMilli()
	// 先看最近一次尝试：失败发生在最后一次成功之后，说明节点刚失联，立刻反映为离线。
	if a.lastTry > 0 && a.lastTry > a.lastOK && now-a.lastTry <= nodeOnlineWindowMs {
		return nodeStatusOffline, a.lastTry
	}
	if a.lastOK > 0 && now-a.lastOK <= nodeOnlineWindowMs {
		return nodeStatusOnline, a.lastOK
	}
	return nodeStatusIdle, a.lastOK
}
