package main

// 节点运维（OTA 升级 / 重启）与连接统计。
//
// 这一页要回答三个问题，数据来源各不相同：
//   - 版本：WS 注册报文里带（peer.version），落库到 node_conn_stats.last_version，
//     中间件重启后、节点还没连上来时也能显示上一次的版本；
//   - 在线时间：节点自己报的 uptimeSeconds（进程运行时长）优先，WS 连接建立时刻兜底；
//     两者不是一回事——连接时长只能说明「连了多久」，进程 uptime 才能看出节点是不是刚重启过；
//   - 掉线次数：本服务在 WS 连接断开时累加，持久化到库里，重启不丢。
//
// OTA 与重启都是异步指令：节点先回一帧 accepted/restarting，随后下载/重启，连接必然中断。
// 所以「最终结果」不看那一帧，而是看节点重连注册时上报的新版本 / 新 uptime（见 noteNodeRegistered）。

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
)

const (
	opsKindOTA     = "ota"
	opsKindRestart = "restart"

	opsAckTimeout       = 12 * time.Second // 等节点回第一帧（accepted / restarting）
	opsHTTPWatchEvery   = 3 * time.Second
	opsHTTPWatchTimeout = 4 * time.Minute
	opsTaskKeepPerNode  = 20
)

// ==================== 连接统计（连上/掉线次数、最后版本） ====================

type nodeConnStat struct {
	NodeID             string
	Connects           int64
	Disconnects        int64
	LastVersion        string
	FirstConnectedAt   int64
	LastConnectedAt    int64
	LastDisconnectedAt int64
}

var (
	connStatMu sync.Mutex
	connStats  = map[string]*nodeConnStat{}
)

// connStatLocked 取（必要时从库里加载）某节点的统计，调用方必须持有 connStatMu。
func connStatLocked(id string) *nodeConnStat {
	if s, ok := connStats[id]; ok {
		return s
	}
	s := &nodeConnStat{NodeID: id}
	if appDB != nil {
		_ = appDB.QueryRow(
			q(appDBDriver, `SELECT connects, disconnects, last_version, first_connected_at, last_connected_at, last_disconnected_at
				FROM node_conn_stats WHERE node_id = ?`), id,
		).Scan(&s.Connects, &s.Disconnects, &s.LastVersion, &s.FirstConnectedAt, &s.LastConnectedAt, &s.LastDisconnectedAt)
	}
	connStats[id] = s
	return s
}

// connStatPersist 把一份快照写回库。没有库（纯 setting.json 部署）时静默跳过。
// UPDATE 影响 0 行说明是第一次见这个节点，改 INSERT；并发下极小概率重复插入，
// 冲突就当更新失败忽略——统计丢一次不影响功能。
func connStatPersist(s nodeConnStat) {
	if appDB == nil {
		return
	}
	res, err := appDB.Exec(
		q(appDBDriver, `UPDATE node_conn_stats SET connects = ?, disconnects = ?, last_version = ?,
			first_connected_at = ?, last_connected_at = ?, last_disconnected_at = ? WHERE node_id = ?`),
		s.Connects, s.Disconnects, s.LastVersion, s.FirstConnectedAt, s.LastConnectedAt, s.LastDisconnectedAt, s.NodeID,
	)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return
	}
	_, _ = appDB.Exec(
		q(appDBDriver, `INSERT INTO node_conn_stats (node_id, connects, disconnects, last_version,
			first_connected_at, last_connected_at, last_disconnected_at) VALUES (?, ?, ?, ?, ?, ?, ?)`),
		s.NodeID, s.Connects, s.Disconnects, s.LastVersion, s.FirstConnectedAt, s.LastConnectedAt, s.LastDisconnectedAt,
	)
}

// recordNodeConnected 节点注册成功时调用：连接数 +1，刷新最后连接时间与版本。
func recordNodeConnected(id, version string) {
	if id == "" {
		return
	}
	now := time.Now().UnixMilli()
	connStatMu.Lock()
	s := connStatLocked(id)
	s.Connects++
	if s.FirstConnectedAt == 0 {
		s.FirstConnectedAt = now
	}
	s.LastConnectedAt = now
	if version != "" {
		s.LastVersion = version
	}
	snap := *s
	connStatMu.Unlock()
	connStatPersist(snap)
}

// recordNodeDisconnected 已注册连接断开时调用：掉线次数 +1。
func recordNodeDisconnected(id string) {
	if id == "" {
		return
	}
	now := time.Now().UnixMilli()
	connStatMu.Lock()
	s := connStatLocked(id)
	s.Disconnects++
	s.LastDisconnectedAt = now
	snap := *s
	connStatMu.Unlock()
	connStatPersist(snap)
}

// connStatSnapshot 取统计副本（给接口用，避免把内部指针递出去）。
func connStatSnapshot(id string) nodeConnStat {
	connStatMu.Lock()
	defer connStatMu.Unlock()
	return *connStatLocked(id)
}

// ==================== 任务（OTA / 重启） ====================

type nodeOpsTask struct {
	ID          string `json:"id"`
	NodeID      string `json:"nodeId"`
	Kind        string `json:"kind"`    // ota / restart
	Channel     string `json:"channel"` // ws / http
	Stage       string `json:"stage"`   // accepted/downloading/verifying/installing/restarting/reconnected/failed
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
	Note        string `json:"note,omitempty"`
	FromVersion string `json:"fromVersion,omitempty"`
	ToVersion   string `json:"toVersion,omitempty"`
	RequestID   string `json:"requestId,omitempty"`
	StartedAt   int64  `json:"startedAt"`
	UpdatedAt   int64  `json:"updatedAt"`
	Done        bool   `json:"done"`
}

// wsOpsFrame 是节点 ota_result / restart_result 的共同形状。
// 两类消息都只带 requestId / ok / stage / error，没必要为它们各写一个结构体。
type wsOpsFrame struct {
	RequestID string `json:"requestId"`
	OK        bool   `json:"ok"`
	Stage     string `json:"stage"`
	Error     string `json:"error"`
}

var (
	opsMu     sync.Mutex
	opsTasks  = map[string]*nodeOpsTask{}    // 任务 id → 任务
	opsByReq  = map[string]*nodeOpsTask{}    // requestId → 任务（WS 应答按它找回任务）
	opsByNode = map[string][]*nodeOpsTask{}  // 节点 → 任务，最新在前
	opsAcks   = map[string]chan wsOpsFrame{} // requestId → 等首帧的通道
	opsSeq    int64
)

// opsNewTask 建任务并挂到节点历史里（每节点最多留 opsTaskKeepPerNode 条）。
func opsNewTask(nodeID, kind, channel, fromVersion string) *nodeOpsTask {
	now := time.Now().UnixMilli()
	opsMu.Lock()
	defer opsMu.Unlock()
	opsSeq++
	t := &nodeOpsTask{
		ID:          fmt.Sprintf("%s-%d-%d", kind, now, opsSeq),
		NodeID:      nodeID,
		Kind:        kind,
		Channel:     channel,
		Stage:       "sending",
		FromVersion: fromVersion,
		StartedAt:   now,
		UpdatedAt:   now,
	}
	opsTasks[t.ID] = t
	list := append([]*nodeOpsTask{t}, opsByNode[nodeID]...)
	if len(list) > opsTaskKeepPerNode {
		for _, drop := range list[opsTaskKeepPerNode:] {
			delete(opsTasks, drop.ID)
			if drop.RequestID != "" {
				delete(opsByReq, drop.RequestID)
			}
		}
		list = list[:opsTaskKeepPerNode]
	}
	opsByNode[nodeID] = list
	return t
}

// opsJoinReq 把 requestId 绑到任务上，让节点的应答能找到它。
func opsJoinReq(t *nodeOpsTask, reqID string) {
	opsMu.Lock()
	t.RequestID = reqID
	opsByReq[reqID] = t
	opsMu.Unlock()
}

// opsPatch 在锁内改任务字段（fn 里不要做 IO）。
func opsPatch(taskID string, fn func(t *nodeOpsTask)) {
	opsMu.Lock()
	defer opsMu.Unlock()
	if t, ok := opsTasks[taskID]; ok {
		fn(t)
		t.UpdatedAt = time.Now().UnixMilli()
	}
}

// opsTasksFor 返回某节点最近的任务副本。
func opsTasksFor(nodeID string) []nodeOpsTask {
	opsMu.Lock()
	defer opsMu.Unlock()
	list := opsByNode[nodeID]
	out := make([]nodeOpsTask, 0, len(list))
	for _, t := range list {
		out = append(out, *t)
	}
	return out
}

// wsNoteOpsFrame 处理节点回的 ota_result / restart_result：
//   - 更新任务阶段（中途 ok=false 即失败，终态）
//   - 若有人在等首帧（下发接口），把这一帧交出去，然后摘掉等待者
func wsNoteOpsFrame(nodeID string, data []byte) {
	var f wsOpsFrame
	if err := json.Unmarshal(data, &f); err != nil || f.RequestID == "" {
		return
	}
	opsMu.Lock()
	t := opsByReq[f.RequestID]
	if t != nil {
		// 失败时统一收敛成 failed：节点会在 stage 里说明是哪个阶段挂的（downloading / verifying…），
		// 直接沿用那个 stage 会让页面显示「下载中」却是红的，看着矛盾。
		if !f.OK {
			if f.Stage != "" && f.Stage != "sending" && f.Stage != "accepted" {
				t.Note = fmt.Sprintf("在 %s 阶段失败：%s", f.Stage, f.Error)
			}
			t.Stage = "failed"
			t.Done = true
		} else if f.Stage != "" {
			t.Stage = f.Stage
		}
		t.OK = f.OK
		t.Error = f.Error
		t.UpdatedAt = time.Now().UnixMilli()
	}
	ch := opsAcks[f.RequestID]
	if ch != nil {
		delete(opsAcks, f.RequestID)
	}
	opsMu.Unlock()
	if ch != nil {
		ch <- f
	}
	if t != nil {
		log.Printf("[ops] node %s %s stage=%s ok=%v %s", nodeID, t.Kind, f.Stage, f.OK, f.Error)
	}
}

// noteNodeRegistered 节点注册成功后的收尾：把该节点还没结束的 OTA / 重启任务按重连事实判定成败。
// 这是唯一可靠的「最终结果」来源——指令执行完节点必然重启、原连接断开，进度帧传不回最终态。
func noteNodeRegistered(nodeID, version string, uptimeSeconds int64) {
	opsMu.Lock()
	var patches []*nodeOpsTask
	for _, t := range opsByNode[nodeID] {
		if t.Done {
			continue
		}
		patches = append(patches, t)
	}
	opsMu.Unlock()

	for _, t := range patches {
		opsPatch(t.ID, func(t *nodeOpsTask) {
			t.Done = true
			t.OK = true
			t.Stage = "reconnected"
			t.ToVersion = version
			switch {
			case t.Kind == opsKindRestart:
				t.Note = "节点已重启并重新连上（" + versionLabel(version) + "）"
			case version != "" && t.FromVersion != "" && version != t.FromVersion:
				t.Note = fmt.Sprintf("升级完成：%s → %s", t.FromVersion, version)
			default:
				t.Note = "节点已重连，版本仍为 " + versionLabel(version) + "（同版本重装或升级未生效，可查看节点日志）"
			}
			if uptimeSeconds > 0 {
				t.Note += fmt.Sprintf("，进程已运行 %s", humanDuration(uptimeSeconds))
			}
		})
	}
}

// versionLabel 版本为空时说人话：本地构建 / 未注入 VERSION 的节点很常见，
// 直接回「版本 —」会让人以为是显示问题。
func versionLabel(v string) string {
	if strings.TrimSpace(v) == "" {
		return "节点未上报版本"
	}
	return "版本 " + v
}

// humanDuration 把秒数说成「3 天 4 小时」这种，前端拿到也能直接显示。
func humanDuration(sec int64) string {
	if sec <= 0 {
		return "—"
	}
	d := sec / 86400
	h := (sec % 86400) / 3600
	m := (sec % 3600) / 60
	switch {
	case d > 0:
		return fmt.Sprintf("%d 天 %d 小时", d, h)
	case h > 0:
		return fmt.Sprintf("%d 小时 %d 分", h, m)
	case m > 0:
		return fmt.Sprintf("%d 分 %d 秒", m, sec%60)
	}
	return fmt.Sprintf("%d 秒", sec)
}

// ==================== 通道下发 ====================

// opsDispatch 选通道并下发。url/version 等参数由调用方按 kind 解释。
// 返回的任务里已经带上「节点是否受理」的结论：节点拒绝不算传输错误，任务标 failed 即可。
func opsDispatchOTA(nodeID, url, version, assetBase, sha256, fromVersion string) (*nodeOpsTask, error) {
	t, ok := findNodeTarget(nodeID)
	if !ok {
		return nil, &nodeConfigError{Status: fiber.StatusNotFound, Msg: "节点不存在：" + nodeID}
	}
	channel := pickChannel(t)
	if channel == "" {
		return nil, &nodeConfigError{Status: fiber.StatusConflict, Msg: "节点既没有 WS 连接也没有上游地址，无法下发 OTA"}
	}

	task := opsNewTask(nodeID, opsKindOTA, channel, fromVersion)
	if channel == "http" {
		body, _ := json.Marshal(map[string]any{
			"url": url, "version": version, "assetBase": assetBase, "sha256": sha256,
		})
		status, data, err := nodeHTTPDo(t, http.MethodPost, "/v1/ota", body, 15*time.Second)
		if err != nil {
			opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, "请求节点失败："+err.Error() })
			return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: "请求节点失败：" + err.Error()}
		}
		if status != http.StatusAccepted && status != http.StatusOK {
			msg := nodeHTTPErrorText(status, data, t)
			opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, msg })
			return task, nil
		}
		opsPatch(task.ID, func(x *nodeOpsTask) {
			x.Stage = "dispatched"
			x.Note = "已通过 HTTP 下发；节点无 WS 连接，进度不可见，这里会轮询 /info 观察版本变化"
		})
		go watchHTTPNodeTask(task.ID, nodeID, fromVersion, 0)
		return task, nil
	}

	// WS：先看能力清单，避免把指令丢给老节点后干等超时（老节点不认会静默忽略）
	if v, caps, connected := wsSrv.nodeInfo(nodeID); connected {
		if len(caps) > 0 && !containsStr(caps, "ota") {
			opsPatch(task.ID, func(x *nodeOpsTask) {
				x.Stage, x.Done = "failed", true
				x.Error = fmt.Sprintf("节点 %s（版本 %s）不支持 OTA：能力清单里没有 ota", nodeID, orDash(v))
			})
			return task, nil
		}
	}

	reqID := fmt.Sprintf("o%d-%d", time.Now().UnixNano(), genSeq())
	opsJoinReq(task, reqID)
	wait := make(chan wsOpsFrame, 1)
	opsMu.Lock()
	opsAcks[reqID] = wait
	opsMu.Unlock()
	defer func() {
		opsMu.Lock()
		delete(opsAcks, reqID)
		opsMu.Unlock()
	}()

	err := wsSrv.sendToNode(nodeID, wsMessage{Type: "ota", NodeID: nodeID, TS: time.Now().Unix(), Data: mustRaw(map[string]any{
		"requestId": reqID, "url": url, "version": version, "assetBase": assetBase, "sha256": sha256,
	})})
	if err != nil {
		opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, err.Error() })
		return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: err.Error()}
	}

	select {
	case f := <-wait:
		if !f.OK {
			return task, nil // 已在 wsNoteOpsFrame 里标 failed，交给页面展示节点给的原因
		}
		return task, nil
	case <-time.After(opsAckTimeout):
		msg := "节点没有回应 OTA 指令（可能版本过旧）：请先升级节点，或确认它仍在线"
		opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, msg })
		return task, nil
	}
}

func opsDispatchRestart(nodeID, reason, fromVersion string) (*nodeOpsTask, error) {
	t, ok := findNodeTarget(nodeID)
	if !ok {
		return nil, &nodeConfigError{Status: fiber.StatusNotFound, Msg: "节点不存在：" + nodeID}
	}
	channel := pickChannel(t)
	if channel == "" {
		return nil, &nodeConfigError{Status: fiber.StatusConflict, Msg: "节点既没有 WS 连接也没有上游地址，无法下发重启"}
	}

	task := opsNewTask(nodeID, opsKindRestart, channel, fromVersion)
	if channel == "http" {
		// 先取旧的进程启动时刻，再做下发：顺序反了就只能拿到新进程的值，判不出「重启成功」。
		baseStart := nodeProcessStart(t)
		body, _ := json.Marshal(map[string]any{"reason": reason})
		status, data, err := nodeHTTPDo(t, http.MethodPost, "/v1/restart", body, 10*time.Second)
		if err != nil {
			opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, "请求节点失败："+err.Error() })
			return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: "请求节点失败：" + err.Error()}
		}
		if status != http.StatusAccepted && status != http.StatusOK {
			msg := nodeHTTPErrorText(status, data, t)
			opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, msg })
			return task, nil
		}
		opsPatch(task.ID, func(x *nodeOpsTask) {
			x.Stage = "restarting"
			x.Note = "已通过 HTTP 下发；这里会轮询 /info 等节点回来"
		})
		go watchHTTPNodeTask(task.ID, nodeID, fromVersion, baseStart)
		return task, nil
	}

	if v, caps, connected := wsSrv.nodeInfo(nodeID); connected {
		if len(caps) > 0 && !containsStr(caps, "restart") {
			opsPatch(task.ID, func(x *nodeOpsTask) {
				x.Stage, x.Done = "failed", true
				x.Error = fmt.Sprintf("节点 %s（版本 %s）不支持远程重启：能力清单里没有 restart，请先用 OTA 升级节点", nodeID, orDash(v))
			})
			return task, nil
		}
	}

	reqID := fmt.Sprintf("r%d-%d", time.Now().UnixNano(), genSeq())
	opsJoinReq(task, reqID)
	wait := make(chan wsOpsFrame, 1)
	opsMu.Lock()
	opsAcks[reqID] = wait
	opsMu.Unlock()
	defer func() {
		opsMu.Lock()
		delete(opsAcks, reqID)
		opsMu.Unlock()
	}()

	err := wsSrv.sendToNode(nodeID, wsMessage{Type: "restart", NodeID: nodeID, TS: time.Now().Unix(), Data: mustRaw(map[string]any{
		"requestId": reqID, "reason": reason,
	})})
	if err != nil {
		opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, err.Error() })
		return nil, &nodeConfigError{Status: fiber.StatusBadGateway, Msg: err.Error()}
	}

	select {
	case f := <-wait:
		if !f.OK {
			return task, nil
		}
		opsPatch(task.ID, func(x *nodeOpsTask) {
			x.Stage = "restarting"
			x.Note = "节点已受理，正在重启；等它重新连上后这里会显示结果"
		})
		return task, nil
	case <-time.After(opsAckTimeout):
		msg := "节点没有回应重启指令（可能版本过旧）：请先用 OTA 升级节点"
		opsPatch(task.ID, func(x *nodeOpsTask) { x.Stage, x.Done, x.Error = "failed", true, msg })
		return task, nil
	}
}

// nodeProcessStart 取节点进程启动时刻（unix 毫秒，0 = 节点没报或取不到）。
// 纯 HTTP 节点重启后没有 WS 重连事件，只能靠这个值变化判断「真的换了进程」。
func nodeProcessStart(t nodeTarget) int64 {
	_, _, startedAt, _, err := nodeInfoDetails(t)
	if err != nil {
		return 0
	}
	return startedAt
}

// watchHTTPNodeTask 给纯 HTTP 节点兜底：没有 WS 重连事件，只能轮询 /info。
//   - OTA：版本变了 = 成功
//   - 重启：/info 先不可达、再可达，或 startedAt 变了 = 重启完成
//
// baseStart 是下发前抓到的节点进程启动时刻（OTA 传 0）：必须在发指令之前取，
// 否则节点已经重启完，再取到的就是新进程的值，永远判不出变化。
func watchHTTPNodeTask(taskID, nodeID, fromVersion string, baseStart int64) {

	deadline := time.Now().Add(opsHTTPWatchTimeout)
	sawDown := false
	for time.Now().Before(deadline) {
		time.Sleep(opsHTTPWatchEvery)
		t, ok := findNodeTarget(nodeID)
		if !ok || strings.TrimSpace(t.URL) == "" {
			return
		}
		version, _, err := nodeInfoHTTP(t)
		if err != nil {
			sawDown = true // 重启期间端口会关，这是预期
			continue
		}
		opsMu.Lock()
		task := opsTasks[taskID]
		done := task == nil || task.Done
		kind := ""
		if task != nil {
			kind = task.Kind
		}
		opsMu.Unlock()
		if done {
			return
		}
		if kind == opsKindOTA && version != "" && fromVersion != "" && version != fromVersion {
			opsPatch(taskID, func(x *nodeOpsTask) {
				x.Done, x.OK, x.Stage, x.ToVersion = true, true, "reconnected", version
				x.Note = fmt.Sprintf("升级完成：%s → %s", fromVersion, version)
			})
			return
		}
		if kind == opsKindRestart {
			started := nodeProcessStart(t)
			changed := baseStart > 0 && started > 0 && started != baseStart
			if sawDown || changed {
				opsPatch(taskID, func(x *nodeOpsTask) {
					x.Done, x.OK, x.Stage, x.ToVersion = true, true, "reconnected", version
					x.Note = fmt.Sprintf("节点已重启并恢复响应（版本 %s）", orDash(version))
				})
				return
			}
		}
	}
	opsPatch(taskID, func(x *nodeOpsTask) {
		if !x.Done {
			x.Note = "轮询超时：节点长时间没有恢复响应，请查看节点日志或手动确认"
		}
	})
}

// ==================== 接口 ====================

// nodeOpsInfo GET /admin/node-ops 的返回体。
type nodeOpsInfo struct {
	NodeID    string `json:"nodeId"`
	Label     string `json:"label"`
	URL       string `json:"url"`
	WS        bool   `json:"ws"`
	Online    bool   `json:"online"`
	Status    string `json:"status"`
	Channel   string `json:"channel"` // 当前下发会走的通道
	Version   string `json:"version"`
	VersionAt int64  `json:"versionAt,omitempty"` // 版本是什么时候看到的（unix 毫秒）

	Capabilities []string        `json:"capabilities"`
	Supports     map[string]bool `json:"supports"` // ota / restart / config

	ConnectedAt             int64 `json:"connectedAt,omitempty"`      // 本次 WS 连接建立时间
	ConnectionUptimeSeconds int64 `json:"connectionUptimeSeconds"`    // 本次连接已持续
	ProcessUptimeSeconds    int64 `json:"processUptimeSeconds"`       // 节点进程运行时长（节点自报 + 连接时长推算）
	ProcessStartedAt        int64 `json:"processStartedAt,omitempty"` // 节点进程启动时刻（unix 毫秒）
	LastSeen                int64 `json:"lastSeen,omitempty"`

	Connects           int64 `json:"connects"`
	Disconnects        int64 `json:"disconnects"`
	FirstConnectedAt   int64 `json:"firstConnectedAt,omitempty"`
	LastConnectedAt    int64 `json:"lastConnectedAt,omitempty"`
	LastDisconnectedAt int64 `json:"lastDisconnectedAt,omitempty"`

	Tasks []nodeOpsTask `json:"tasks"`
}

// buildNodeOpsInfo 汇总一个节点的运维视图。单节点页与批量页共用。
//
// taskLimit 控制带几条任务历史（单节点 20 条，批量只看最新 1 条）；
// light 跳过 /info 抓取——批量页轮询时每几秒打一遍每个节点代价太大，
// 那时版本用 WS 上报值或库里最后注册值就够。
func buildNodeOpsInfo(t nodeTarget, taskLimit int, light bool) nodeOpsInfo {
	stat := connStatSnapshot(t.ID)
	tasks := opsTasksFor(t.ID)
	if taskLimit > 0 && len(tasks) > taskLimit {
		tasks = tasks[:taskLimit]
	}
	info := nodeOpsInfo{
		NodeID: t.ID, Label: t.Label, URL: t.URL, WS: t.WS,
		Channel:            pickChannel(t),
		Capabilities:       []string{},
		Supports:           map[string]bool{},
		Tasks:              tasks,
		Connects:           stat.Connects,
		Disconnects:        stat.Disconnects,
		FirstConnectedAt:   stat.FirstConnectedAt,
		LastConnectedAt:    stat.LastConnectedAt,
		LastDisconnectedAt: stat.LastDisconnectedAt,
		Version:            stat.LastVersion,
	}

	rec := NodeRecord{ID: t.ID, Label: t.Label, URL: t.URL, WS: t.WS}
	info.Status, info.LastSeen = nodeHealthFor(rec)
	info.Online = info.Status == nodeStatusOnline

	if wsSrv != nil {
		if online, p := wsSrv.nodePeer(t.ID); online {
			info.Version = p.version
			info.Capabilities = append([]string{}, p.caps...)
			info.ConnectedAt = p.connectedAt.UnixMilli()
			info.ConnectionUptimeSeconds = int64(time.Since(p.connectedAt).Seconds())
			if p.startedAt > 0 {
				// 用绝对启动时刻推算最准：节点刚重启就注册时，register 里的 uptimeSeconds 可能还是 0。
				info.ProcessStartedAt = p.startedAt * 1000
				info.ProcessUptimeSeconds = (time.Now().UnixMilli() - info.ProcessStartedAt) / 1000
			} else if p.uptimeSeconds > 0 {
				info.ProcessUptimeSeconds = p.uptimeSeconds + info.ConnectionUptimeSeconds
			}
		}
	}
	if !info.Online && !light && strings.TrimSpace(t.URL) != "" {
		// 离线/HTTP 节点：版本、能力、进程 uptime 都只能从 /info 取（WS 在线时上面已经拿到）。
		if v, c, startedAt, up, err := nodeInfoDetails(t); err == nil {
			if info.Version == "" {
				info.Version = v
			}
			if len(info.Capabilities) == 0 {
				info.Capabilities = c
			}
			if startedAt > 0 {
				info.ProcessStartedAt = startedAt
				info.ProcessUptimeSeconds = (time.Now().UnixMilli() - startedAt) / 1000
			} else if up > 0 {
				info.ProcessUptimeSeconds = up
			}
		}
	}
	for _, k := range []string{"ota", "restart", "config"} {
		info.Supports[k] = containsStr(info.Capabilities, k)
	}
	info.VersionAt = stat.LastConnectedAt
	return info
}

// adminNodeOpsHandler GET /admin/node-ops?nodeId=
func adminNodeOpsHandler(c fiber.Ctx) error {
	nodeID := strings.TrimSpace(c.Query("nodeId"))
	if nodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	t, ok := findNodeTarget(nodeID)
	if !ok {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "节点不存在：" + nodeID})
	}
	return c.JSON(buildNodeOpsInfo(t, opsTaskKeepPerNode, false))
}

// ==================== 批量 ====================

const (
	// opsOverviewConcurrency 多节点汇总时的并发抓取数。离线 HTTP 节点每个最多等 5 秒，
	// 串行会让选择列表几秒钟才出来。
	opsOverviewConcurrency = 6
	// opsBatchConcurrency 批量下发的并发数。每个节点要等节点回第一帧（最长 opsAckTimeout），
	// 串行 5 个节点就是 1 分钟；4 路并发既快又不会把节点侧压满。
	opsBatchConcurrency = 4
	opsBatchMax         = 200
)

// adminNodeOpsOverviewHandler GET /admin/node-ops/overview?nodeIds=a,b&light=1
//
// 批量页的唯一数据源：一次拿到全部（或指定）节点的状态、版本、在线时长、掉线次数与最新任务。
// nodeIds 为空表示全部节点；light=1 表示轮询模式，不抓 /info。
func adminNodeOpsOverviewHandler(c fiber.Ctx) error {
	light := c.Query("light") == "1"
	ids := dedupeIDs(strings.Split(c.Query("nodeIds"), ","))

	var targets []nodeTarget
	if len(ids) == 0 {
		targets = allNodeTargets()
	} else {
		targets = make([]nodeTarget, 0, len(ids))
		for _, id := range ids {
			if t, ok := findNodeTarget(id); ok {
				targets = append(targets, t)
			} else {
				// 节点已被删除但前端还记着它：占位返回，页面上标成不可达而不是整页报错
				targets = append(targets, nodeTarget{ID: id, Label: id})
			}
		}
	}

	out := make([]nodeOpsInfo, len(targets))
	sem := make(chan struct{}, opsOverviewConcurrency)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t nodeTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = buildNodeOpsInfo(t, 1, light)
		}(i, t)
	}
	wg.Wait()
	return c.JSON(fiber.Map{"nodes": out, "count": len(out)})
}

// opsBatchBody 批量 OTA / 重启的请求体：kind 决定哪些字段有用。
type opsBatchBody struct {
	NodeIDs   []string `json:"nodeIds"`
	Kind      string   `json:"kind"` // ota / restart
	URL       string   `json:"url"`
	Version   string   `json:"version"`
	AssetBase string   `json:"assetBase"`
	SHA256    string   `json:"sha256"`
	Reason    string   `json:"reason"`
}

// opsBatchItem 单个节点的下发结果。OK 表示「指令已被节点受理」，
// 真正的成败要看 task 后续阶段（节点重连后才算完成）。
type opsBatchItem struct {
	NodeID string       `json:"nodeId"`
	Label  string       `json:"label"`
	OK     bool         `json:"ok"`
	Error  string       `json:"error,omitempty"`
	Task   *nodeOpsTask `json:"task,omitempty"`
}

// adminNodeOpsBatchHandler POST /admin/node-ops/batch —— 同一指令下发到多个节点。
func adminNodeOpsBatchHandler(c fiber.Ctx) error {
	var req opsBatchBody
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.Kind = strings.TrimSpace(req.Kind)
	req.URL = strings.TrimSpace(req.URL)
	req.Version = strings.TrimSpace(req.Version)
	req.AssetBase = strings.TrimSpace(req.AssetBase)
	req.SHA256 = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(req.SHA256), "sha256:"))
	req.Reason = strings.TrimSpace(req.Reason)

	ids := dedupeIDs(req.NodeIDs)
	if len(ids) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeIds 必填"})
	}
	if len(ids) > opsBatchMax {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("一次最多批量处理 %d 个节点", opsBatchMax)})
	}
	switch req.Kind {
	case opsKindOTA:
		if req.URL == "" && req.Version == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "目标版本与直发地址至少填一项"})
		}
		if req.URL != "" && !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "直发地址必须是 http(s) URL"})
		}
		if req.SHA256 != "" && len(req.SHA256) != 64 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "sha256 必须是 64 位 hex"})
		}
	case opsKindRestart:
	default:
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "kind 只能是 ota 或 restart"})
	}

	by, _ := c.Locals("username").(string)
	items := make([]opsBatchItem, len(ids))
	sem := make(chan struct{}, opsBatchConcurrency)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			item := opsBatchItem{NodeID: id, Label: id}
			if t, ok := findNodeTarget(id); ok && t.Label != "" {
				item.Label = t.Label
			}
			from := currentNodeVersion(id)
			var task *nodeOpsTask
			var err error
			if req.Kind == opsKindOTA {
				task, err = opsDispatchOTA(id, req.URL, req.Version, req.AssetBase, req.SHA256, from)
			} else {
				task, err = opsDispatchRestart(id, req.Reason, from)
			}
			if task != nil {
				if by != "" {
					opsPatch(task.ID, func(x *nodeOpsTask) { x.Note = strings.TrimSpace(x.Note + " · 发起人 " + by) })
				}
				item.Task = task
			}
			if err != nil {
				item.Error = err.Error()
			} else {
				item.OK = task != nil && (task.OK || !task.Done)
				if task != nil && !item.OK {
					item.Error = orDash(task.Error)
				}
			}
			items[i] = item
		}(i, id)
	}
	wg.Wait()

	accepted := 0
	for _, it := range items {
		if it.OK {
			accepted++
		}
	}
	log.Printf("[ops] batch %s on %d nodes: %d accepted, %d failed", req.Kind, len(items), accepted, len(items)-accepted)
	return c.JSON(fiber.Map{
		"ok": accepted == len(items), "total": len(items),
		"accepted": accepted, "failed": len(items) - accepted, "items": items,
	})
}

// opsBody 是 OTA / 重启共用的请求体。
type opsBody struct {
	NodeID    string `json:"nodeId"`
	URL       string `json:"url"`
	Version   string `json:"version"`
	AssetBase string `json:"assetBase"`
	SHA256    string `json:"sha256"`
	Reason    string `json:"reason"`
}

// adminNodeOpsOTAHandler POST /admin/node-ops/ota
// 返回 200 + 任务：节点拒绝（能力不支持、OTA 开关关闭）不是传输错误，
// 页面按 task.stage=failed + task.error 展示，比抛一个只有一句话的 400 更好核对。
func adminNodeOpsOTAHandler(c fiber.Ctx) error {
	var req opsBody
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.NodeID = strings.TrimSpace(req.NodeID)
	req.URL = strings.TrimSpace(req.URL)
	req.Version = strings.TrimSpace(req.Version)
	req.AssetBase = strings.TrimSpace(req.AssetBase)
	req.SHA256 = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(req.SHA256), "sha256:"))
	if req.NodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	if req.URL == "" && req.Version == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "目标版本与直发地址至少填一项"})
	}
	if req.URL != "" && !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "直发地址必须是 http(s) URL"})
	}
	if req.SHA256 != "" && len(req.SHA256) != 64 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "sha256 必须是 64 位 hex"})
	}

	from := currentNodeVersion(req.NodeID)
	task, err := opsDispatchOTA(req.NodeID, req.URL, req.Version, req.AssetBase, req.SHA256, from)
	if err != nil {
		return writeNodeConfigResult(c, nil, err)
	}
	if by, _ := c.Locals("username").(string); by != "" {
		opsPatch(task.ID, func(x *nodeOpsTask) { x.Note = strings.TrimSpace(x.Note + " · 发起人 " + by) })
	}
	return c.JSON(fiber.Map{"ok": task.OK || !task.Done, "task": task})
}

// adminNodeOpsRestartHandler POST /admin/node-ops/restart
func adminNodeOpsRestartHandler(c fiber.Ctx) error {
	var req opsBody
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.NodeID = strings.TrimSpace(req.NodeID)
	if req.NodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	from := currentNodeVersion(req.NodeID)
	task, err := opsDispatchRestart(req.NodeID, strings.TrimSpace(req.Reason), from)
	if err != nil {
		return writeNodeConfigResult(c, nil, err)
	}
	return c.JSON(fiber.Map{"ok": task.OK || !task.Done, "task": task})
}

// currentNodeVersion 下发前记录节点当前版本，供重连时判断是否真的换了版本。
// WS 在线读 peer；HTTP 节点只能问 /info；两者都拿不到才退回库里最后一次注册的版本。
func currentNodeVersion(nodeID string) string {
	if wsSrv != nil {
		if v, _, ok := wsSrv.nodeInfo(nodeID); ok && v != "" {
			return v
		}
	}
	if t, ok := findNodeTarget(nodeID); ok && strings.TrimSpace(t.URL) != "" {
		if v, _, err := nodeInfoHTTP(t); err == nil && v != "" {
			return v
		}
	}
	return connStatSnapshot(nodeID).LastVersion
}
