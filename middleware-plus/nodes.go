package main

// 节点信息存数据库：id / label / url / ws / 栈 / token。
// token 按用户要求明文存放，不做加密——运维可以直接查库核对。
// 库里有节点时以库为准（转发池、key 查询都从库读）；库为空则退回 setting.json 配置。

import (
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"
)

// appDB 是全局数据库句柄，nil 表示未启用数据库。
var appDB *sql.DB

// NodeRecord 是 nodes 表的一行。
type NodeRecord struct {
	ID       string
	Label    string
	URL      string
	WS       bool
	Stack    string // DualStack / IPv4 / IPv6，只表示拨测与转发用的协议栈
	Location bool   // 独立能力位：同时承接 location / asn 查询，可与拨测并存
	APIToken string // 明文：注入 Authorization: Bearer
	WSKey    string // 明文：WS 注册校验
	Sort     int64  // 池内顺序：转发按数组顺序重试，数值小的优先
}

// initNodeDB 设置句柄并在启动时把节点信息从库加载到内存。
func initNodeDB(db *sql.DB) {
	appDB = db
	if db == nil {
		return
	}
	nodes, err := loadNodes(db)
	if err != nil {
		log.Printf("[db] load nodes failed: %v", err)
		return
	}
	if len(nodes) == 0 {
		log.Printf("[db] nodes table empty, keep setting.json nodes")
		return
	}
	applyNodes(nodes)
	log.Printf("[db] loaded %d nodes from database", len(nodes))
}

// loadNodes 读取全部节点，按池内顺序排列。
// 顺序即优先级：applyNodes 按这个顺序重建各栈池，转发与 /nodes 输出都沿用数组顺序。
// sort_order 相等时按 id 兜底——老库刚补列时全是 0，这样顺序与补列前完全一致。
func loadNodes(db *sql.DB) ([]NodeRecord, error) {
	rows, err := db.Query(`SELECT id, label, url, ws, stack, location, api_token, ws_key, sort_order FROM nodes ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NodeRecord
	for rows.Next() {
		var n NodeRecord
		var ws, loc int
		if err := rows.Scan(&n.ID, &n.Label, &n.URL, &ws, &n.Stack, &loc, &n.APIToken, &n.WSKey, &n.Sort); err != nil {
			return nil, err
		}
		n.WS = ws != 0
		n.Location = loc != 0
		out = append(out, n)
	}
	return out, rows.Err()
}

// applyNodes 用库里的节点重建转发池与 key 表。
// 归属地是叠加能力：开了 location 的节点既进自己的协议栈池，也进 IP_LOCATION_APIS。
func applyNodes(nodes []NodeRecord) {
	var pools stackConfig
	var locations []apiInfo
	apiKeys := make(map[string]string)
	wsKeys := make(map[string]string)
	for _, n := range nodes {
		info := apiInfo{Label: n.Label, ID: n.ID, URL: n.URL, WS: wsFlag(n.WS)}
		switch strings.ToLower(strings.TrimSpace(n.Stack)) {
		case "ipv4":
			pools.IPv4 = append(pools.IPv4, info)
		case "ipv6":
			pools.IPv6 = append(pools.IPv6, info)
		default:
			pools.DualStack = append(pools.DualStack, info)
		}
		if n.Location {
			locations = append(locations, info)
		}
		if n.APIToken != "" {
			apiKeys[n.ID] = n.APIToken
		}
		if n.WSKey != "" {
			wsKeys[n.ID] = n.WSKey
		}
	}
	API_BASE_URLS = pools
	IP_LOCATION_APIS = locations
	API_KEYS = apiKeys
	WS_KEYS = wsKeys
}

// saveNode 新增或更新一个节点（token 明文写入），库里改动立即生效于 key 查询。
// 新增的节点排到池尾（sort_order = 当前最大值 + 1），不插队打乱运维排好的优先级；
// 更新已有节点时保留原 sort_order——改个 label 或凭据不应该让节点换位置。
func saveNode(db *sql.DB, n NodeRecord) error {
	ws, loc := 0, 0
	if n.WS {
		ws = 1
	}
	if n.Location {
		loc = 1
	}

	var exists int
	if err := db.QueryRow(q(appDBDriver, `SELECT COUNT(1) FROM nodes WHERE id = ?`), n.ID).Scan(&exists); err != nil {
		return err
	}
	if exists > 0 {
		stmt := `UPDATE nodes SET label=?, url=?, ws=?, stack=?, location=?, api_token=?, ws_key=?, updated_at=?
			WHERE id=?`
		_, err := db.Exec(q(appDBDriver, stmt), n.Label, n.URL, ws, n.Stack, loc, n.APIToken, n.WSKey, nowMillis(), n.ID)
		return err
	}

	var maxSort int64
	if err := db.QueryRow(q(appDBDriver, `SELECT COALESCE(MAX(sort_order), -1) FROM nodes`)).Scan(&maxSort); err != nil {
		return err
	}
	n.Sort = maxSort + 1
	stmt := `INSERT INTO nodes (id, label, url, ws, stack, location, api_token, ws_key, sort_order, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := db.Exec(q(appDBDriver, stmt), n.ID, n.Label, n.URL, ws, n.Stack, loc, n.APIToken, n.WSKey, n.Sort, nowMillis())
	return err
}

// normalizeNode 统一节点校验：标识必填；非 WS 节点必须有上游地址；协议栈收敛到三种。
// 向导第 3 步与后台新增节点共用这一条规则，避免两处判断走岔。
// 兼容老请求：stack 传 location 时按「DualStack + 归属地」处理，不让归属地再占掉协议栈。
func normalizeNode(n *NodeRecord) error {
	if n.ID == "" {
		return errors.New("节点标识必填")
	}
	if !n.WS && n.URL == "" {
		return errors.New("HTTP 上报模式下必须填上游地址")
	}
	switch strings.ToLower(strings.TrimSpace(n.Stack)) {
	case "ipv4":
		n.Stack = "IPv4"
	case "ipv6":
		n.Stack = "IPv6"
	case "location":
		n.Stack = "DualStack"
		n.Location = true
	default:
		n.Stack = "DualStack"
	}
	return nil
}

// appDBDriver 记录当前驱动名，由 openDB 返回后赋值。
var appDBDriver string

func nowMillis() int64 { return time.Now().UnixMilli() }

// lookupNodeToken 查两类明文 token。
//
// 优先查内存缓存（API_KEYS / WS_KEYS，由 applyNodes 在每次节点库变动——新增/更新节点、
// 启动加载——后立即重建，与库内容同步），不再对数据库做一次往返查询。这条路径在
// middlewareHandler 的每一次转发请求上都会被调用（经 lookupAPIKey/lookupWSKey），
// 改成查内存前，等于每转发一次请求就打一次库，而节点池本身改动很少、又已经维护着
// 这份内存缓存，查库是纯粹多余的 N+1。
// ok 用于区分「这是个已知节点，只是没配 token」与「压根没听过这个 id」：
// 内存 key 表里查不到时，再查一遍节点池（含协议栈池与归属地池）确认节点是否存在。
func lookupNodeToken(id string) (apiToken, wsKey string, ok bool) {
	if id == "" {
		return "", "", false
	}
	if token, hit := API_KEYS[id]; hit {
		apiToken, ok = token, true
	}
	if key, hit := WS_KEYS[id]; hit {
		wsKey, ok = key, true
	}
	if ok {
		return apiToken, wsKey, true
	}
	for _, n := range flattenStack(API_BASE_URLS) {
		if n.ID == id {
			return "", "", true
		}
	}
	for _, n := range IP_LOCATION_APIS {
		if n.ID == id {
			return "", "", true
		}
	}
	return "", "", false
}

// allNodeTargets 列出全部节点（库优先，库为空才退回 setting.json 节点池），按 id 去重。
// 批量下发与节点多选列表用它；顺序跟节点池一致（sort_order, id），运维在控制台调过顺序后这里同步变。
func allNodeTargets() []nodeTarget {
	out := make([]nodeTarget, 0, 8)
	seen := make(map[string]bool, 8)
	if appDB != nil {
		rows, err := appDB.Query(q(appDBDriver, `SELECT id, label, url, ws, api_token FROM nodes ORDER BY sort_order, id`))
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var t nodeTarget
				var ws int
				if err := rows.Scan(&t.ID, &t.Label, &t.URL, &ws, &t.APIToken); err != nil {
					continue
				}
				t.WS = ws != 0
				if t.ID == "" || seen[t.ID] {
					continue
				}
				if t.Label == "" {
					t.Label = t.ID
				}
				seen[t.ID] = true
				out = append(out, t)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	add := func(n apiInfo) {
		if n.ID == "" || seen[n.ID] {
			return
		}
		seen[n.ID] = true
		label := n.Label
		if label == "" {
			label = n.ID
		}
		out = append(out, nodeTarget{ID: n.ID, Label: label, URL: n.URL, APIToken: lookupAPIKey(n.ID), WS: bool(n.WS)})
	}
	for _, n := range flattenStack(API_BASE_URLS) {
		add(n)
	}
	for _, n := range IP_LOCATION_APIS {
		add(n)
	}
	return out
}
