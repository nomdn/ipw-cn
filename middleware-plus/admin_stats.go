package main

// 管理后台的查询接口，挂在 /admin 路由组下（JWT 保护）。
// 数据来自上报收集的 report_stats / report_probes，以及 nodes 表。
//   GET /admin/usage   汇总 + 接口类型分布 + 趋势序列 + 状态码分布
//   GET /admin/nodes   节点列表，附带窗口内的请求量/成功率/延迟
//   GET /admin/probes  拨测明细，按时间倒序分页

import (
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// usageResponse 是 /admin/usage 的响应体。
type usageResponse struct {
	Hours       int           `json:"hours"`
	BucketMin   int           `json:"bucketMinutes"`
	Total       int64         `json:"total"`
	Up          int64         `json:"up"`
	Down        int64         `json:"down"`
	SuccessRate float64       `json:"successRate"` // 百分比，保留一位小数
	AvgMs       int64         `json:"avgMs"`
	ByType      []usageByType `json:"byType"`
	Series      []seriesPoint `json:"series"`
	StatusCodes []statusCount `json:"statusCodes"`
}

// adminUsageHandler 返回窗口内的汇总与趋势。
// 查询参数：hours（默认 24，范围 1-720）。
func adminUsageHandler(c fiber.Ctx) error {
	return c.JSON(buildUsage(clampInt(c.Query("hours"), 24, 1, 720)))
}

// buildUsage 聚合窗口内的汇总数据，HTTP 接口与 WS 实时快照共用。
func buildUsage(hours int) usageResponse {
	total, up, down, _, byType := reportStore.Usage(hours)
	resp := usageResponse{
		Hours:     hours,
		BucketMin: pickBucket(hours),
		Total:     total,
		Up:        up,
		Down:      down,
		ByType:    byType,
	}
	if total > 0 {
		resp.SuccessRate = round1(float64(up) / float64(total) * 100)
	}
	var latencySum int64
	for _, t := range byType {
		latencySum += t.AvgMs * t.Up
	}
	if up > 0 {
		resp.AvgMs = latencySum / up
	}
	resp.Series = reportStore.Series(hours, resp.BucketMin)
	resp.StatusCodes = reportStore.StatusCodes(time.Now().UTC().Add(-time.Duration(hours) * time.Hour))
	if resp.ByType == nil {
		resp.ByType = []usageByType{}
	}
	if resp.Series == nil {
		resp.Series = []seriesPoint{}
	}
	if resp.StatusCodes == nil {
		resp.StatusCodes = []statusCount{}
	}
	return resp
}

// nodeRow 是 /admin/nodes 里的一行。
type nodeRow struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	URL         string  `json:"url"`
	WS          bool    `json:"ws"`
	Stack       string  `json:"stack"`
	Location    bool    `json:"location"` // 同时承接 location / asn 查询
	HasAPIKey   bool    `json:"hasApiToken"`
	HasWSKey    bool    `json:"hasWsKey"`
	Total       int64   `json:"total"`
	Up          int64   `json:"up"`
	Down        int64   `json:"down"`
	SuccessRate float64 `json:"successRate"`
	AvgMs       int64   `json:"avgMs"`
	P95Ms       int64   `json:"p95Ms"`
	LastMinute  int64   `json:"lastMinute"` // 0 表示窗口内没有上报
	// 在线状态：online / offline / idle（HTTP 节点近期无流量，无法判定）
	Status   string  `json:"status"`
	LastSeen int64   `json:"lastSeen"` // 最后活跃时间（unix 毫秒），0 未知
	Trend    []int64 `json:"trend"`    // 最近 12 个一小时的请求量，用于迷你走势图
}

// adminNodesHandler 返回节点列表及其窗口内的表现。
// 查询参数：hours（默认 24）。
func adminNodesHandler(c fiber.Ctx) error {
	hours := clampInt(c.Query("hours"), 24, 1, 720)
	rows, err := buildNodeRows(hours)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"statusCode": 500, "statusMessage": "load nodes failed: " + err.Error(),
		})
	}
	return c.JSON(fiber.Map{"hours": hours, "nodes": rows})
}

// buildNodeRows 组装节点表现表，HTTP 接口与 WS 实时快照共用。
func buildNodeRows(hours int) ([]nodeRow, error) {
	nodes, err := loadNodes(appDB)
	if err != nil {
		return nil, err
	}
	stats := reportStore.NodeStats(hours)
	trends := reportStore.NodeSeries(12, 60)

	rows := make([]nodeRow, 0, len(nodes))
	for _, n := range nodes {
		r := nodeRow{
			ID: n.ID, Label: n.Label, URL: n.URL, WS: n.WS, Stack: n.Stack, Location: n.Location,
			HasAPIKey: n.APIToken != "", HasWSKey: n.WSKey != "",
			Trend: trend12(trends[n.ID]),
		}
		if st, ok := stats[n.ID]; ok {
			r.Total = st.Total
			r.Down = st.Errors
			r.Up = max64(0, st.Total-st.Errors)
			r.P95Ms = st.P95
			r.LastMinute = st.LastMinute
			if r.Total > 0 {
				r.SuccessRate = round1(float64(r.Up) / float64(r.Total) * 100)
			}
			if r.Up > 0 {
				r.AvgMs = st.LatencySum / r.Up
			}
		}
		r.Status, r.LastSeen = nodeHealthFor(n)
		rows = append(rows, r)
	}
	return rows, nil
}

// trend12 把序列裁成固定 12 个点（不足左侧补 0），前端画柱状图时不用再对齐。
func trend12(series []seriesPoint) []int64 {
	out := make([]int64, 12)
	if len(series) > 12 {
		series = series[len(series)-12:]
	}
	offset := 12 - len(series)
	for i, p := range series {
		out[offset+i] = p.Total
	}
	return out
}

// adminProbesHandler 返回拨测明细。
// 查询参数：hours / node / type / source / limit / offset。
func adminProbesHandler(c fiber.Ctx) error {
	hours := clampInt(c.Query("hours"), 24, 1, 720)
	limit := clampInt(c.Query("limit"), 50, 1, 500)
	offset := clampInt(c.Query("offset"), 0, 0, 1<<20)

	f := probeFilter{
		NodeID:  strings.TrimSpace(c.Query("node")),
		APIType: strings.TrimSpace(c.Query("type")),
		Source:  strings.TrimSpace(c.Query("source")),
		Since:   time.Now().UTC().Add(-time.Duration(hours) * time.Hour),
		Limit:   limit,
		Offset:  offset,
	}
	items, total := queryProbes(f)
	return c.JSON(fiber.Map{
		"hours": hours, "total": total, "limit": limit, "offset": offset, "items": items,
	})
}

// queryProbes 查拨测明细，保证返回空数组而不是 null（WS 快照也用它）。
func queryProbes(f probeFilter) ([]ProbeItem, int) {
	items, total := reportStore.QueryProbes(f)
	if items == nil {
		items = []ProbeItem{}
	}
	return items, total
}

// pickBucket 按窗口长度选择趋势图合并粒度，避免一次返回上万个点。
func pickBucket(hours int) int {
	switch {
	case hours <= 2:
		return 1
	case hours <= 12:
		return 5
	case hours <= 48:
		return 15
	default:
		return 60
	}
}

// clampInt 解析整数并夹到 [min,max]，解析失败返回 def。
func clampInt(raw string, def, min, max int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

// round1 保留一位小数。
func round1(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}
