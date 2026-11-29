package main

// 上报数据的存储层：写入数据库（sqlite/mysql/postgres），内存留一份缓存供查询。
// 这里只承担 ipw-boce 的「收集」部分，不含 SLA 调度、任务、分享状态页。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StatsItem 是节点上报的增量统计（按分钟 × 节点 × 接口类型）。
type StatsItem struct {
	NodeID       string `json:"nodeId"`
	APIType      string `json:"apiType"`
	Total        int64  `json:"total"`
	Errors       int64  `json:"errors"`
	LatencySumMs int64  `json:"latencySumMs"`
	LatencyMaxMs int64  `json:"latencyMaxMs"`
	Minute       int64  `json:"minute"`
}

// ProbeItem 是节点上报的一条拨测明细。
type ProbeItem struct {
	NodeID    string          `json:"nodeId"`
	APIType   string          `json:"apiType"`
	Raw       string          `json:"raw"`
	Status    int             `json:"status"`
	LatencyMs int64           `json:"latencyMs"`
	Body      json.RawMessage `json:"body,omitempty"`
	Source    string          `json:"source,omitempty"`
	Error     string          `json:"error,omitempty"`
	CreatedAt flexTime        `json:"createdAt"`
}

// flexTime 兼容节点上报时间的几种写法，避免一个字段格式不符把整条 report 丢掉：
//   - RFC3339 字符串（ipw-boce 与旧版节点）
//   - unix 秒 / 毫秒数字（当前节点的 nodeProbeRec.CreatedAt 是 Unix() 秒）
//   - null、空字符串
//
// 输出统一走嵌入的 time.Time.MarshalJSON（RFC3339），前端照旧按字符串解析。
type flexTime struct{ time.Time }

func (t *flexTime) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	switch s {
	case "", "null":
		t.Time = time.Time{}
		return nil
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		str = strings.TrimSpace(str)
		if str == "" {
			t.Time = time.Time{}
			return nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
			if v, err := time.Parse(layout, str); err == nil {
				t.Time = v
				return nil
			}
		}
		return fmt.Errorf("unsupported time string %q", str)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		f, ferr := strconv.ParseFloat(s, 64)
		if ferr != nil {
			return err
		}
		n = int64(f)
	}
	// 13 位是毫秒，10 位是秒；阈值取 1e11（秒级到 1e11 已是公元 5138 年）
	if n >= 1e11 {
		t.Time = time.UnixMilli(n).UTC()
	} else {
		t.Time = time.Unix(n, 0).UTC()
	}
	return nil
}

// ReportPayload 是 POST /report 的请求体。
type ReportPayload struct {
	Instance string      `json:"instance"`
	Stats    []StatsItem `json:"stats"`
	Probes   []ProbeItem `json:"probes"`
}

// Store 保存上报数据。数据库是持久层，内存是启动后加载的缓存。
type Store struct {
	mu     sync.RWMutex
	db     *sql.DB
	driver string
	stats  map[string]StatsItem // key: minute|nodeId|apiType
	probes []ProbeItem
}

func newStore(db *sql.DB, driver string) *Store {
	s := &Store{
		db:     db,
		driver: driver,
		stats:  make(map[string]StatsItem),
	}
	s.load()
	s.startPruneLoop()
	return s
}

// 内存缓存的保留策略：数据库是唯一的长期存储，内存只是为了让查询不用每次都打数据库。
// 不加上限的话，stats（按 节点 × 接口 × 分钟 桶）与 probes（每条拨测明细）随进程运行时长
// 无限增长，而 admin 仪表盘（buildSnapshot，见 admin_ws.go）每隔几秒就要对这两个集合做一次
// 全量线性扫描 —— 内存和 CPU 都会随运行时间与上报量同时恶化，长期部署有 OOM/CPU 耗尽风险。
const (
	statsRetentionHours  = 24 * 7 // 内存里的分钟桶最多留 7 天；更早的数据仍在数据库，只是不再参与内存查询
	probesRetentionLimit = 20000 // 内存里的拨测明细最多留这么多条（按时间倒序用于仪表盘，这个量级足够）
)

// prune 收紧内存缓存到上面的保留策略内，不影响数据库。
func (s *Store) prune() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(s.stats) > 0 {
		cutoff := time.Now().UTC().Add(-statsRetentionHours*time.Hour).Unix() / 60
		for k, v := range s.stats {
			if v.Minute < cutoff {
				delete(s.stats, k)
			}
		}
	}
	if len(s.probes) > probesRetentionLimit {
		// probes 基本按上报顺序追加（大致递增），但上报本身可能乱序到达——
		// 排序后再截断，确保"保留下来的确实是最新的"这个承诺站得住。
		sort.Slice(s.probes, func(i, j int) bool { return s.probes[i].CreatedAt.Before(s.probes[j].CreatedAt.Time) })
		drop := len(s.probes) - probesRetentionLimit
		trimmed := make([]ProbeItem, probesRetentionLimit)
		copy(trimmed, s.probes[drop:])
		s.probes = trimmed
	}
}

// startPruneLoop 周期性调用 prune（见其注释）。进程生命周期内常驻，与 maintenanceLoop 等
// 其他后台循环同模式，不需要显式停止。
func (s *Store) startPruneLoop() {
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			s.prune()
		}
	}()
}

func statKey(m StatsItem) string {
	return toString(m.Minute) + "|" + m.NodeID + "|" + m.APIType
}

// load 启动时从数据库把已有数据读回内存缓存。
func (s *Store) load() {
	s.mu.Lock()
	defer s.mu.Unlock()

	rows, err := s.db.Query(`SELECT minute, node_id, api_type, total, errors, latency_sum_ms, latency_max_ms FROM report_stats`)
	if err != nil {
		log.Printf("[db] load stats failed: %v", err)
	} else {
		for rows.Next() {
			var m StatsItem
			if err := rows.Scan(&m.Minute, &m.NodeID, &m.APIType, &m.Total, &m.Errors, &m.LatencySumMs, &m.LatencyMaxMs); err == nil {
				s.stats[statKey(m)] = m
			}
		}
		rows.Close()
	}

	rows, err = s.db.Query(`SELECT created_at, node_id, api_type, raw, status, latency_ms, body, source, error FROM report_probes`)
	if err != nil {
		log.Printf("[db] load probes failed: %v", err)
	} else {
		for rows.Next() {
			var p ProbeItem
			var created int64
			var body, source, errText sql.NullString
			if err := rows.Scan(&created, &p.NodeID, &p.APIType, &p.Raw, &p.Status, &p.LatencyMs, &body, &source, &errText); err == nil {
				p.CreatedAt = flexTime{time.UnixMilli(created).UTC()}
				if body.String != "" {
					p.Body = json.RawMessage(body.String)
				}
				p.Source = source.String
				p.Error = errText.String
				s.probes = append(s.probes, p)
			}
		}
		rows.Close()
	}
	log.Printf("[db] report store loaded: %d stat buckets, %d probes", len(s.stats), len(s.probes))
}

// upsertStatSQL 按数据库方言生成「按分钟桶累加」的 UPSERT。占位符统一写 ?，由 q() 转换。
func (s *Store) upsertStatSQL() string {
	// mysql 用 ON DUPLICATE KEY UPDATE + VALUES()；sqlite / postgres 用 ON CONFLICT ... DO UPDATE。
	if s.driver == "mysql" {
		return `INSERT INTO report_stats (minute, node_id, api_type, total, errors, latency_sum_ms, latency_max_ms)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE
			total = total + VALUES(total),
			errors = errors + VALUES(errors),
			latency_sum_ms = latency_sum_ms + VALUES(latency_sum_ms),
			latency_max_ms = GREATEST(latency_max_ms, VALUES(latency_max_ms))`
	}
	maxFn := "MAX" // sqlite 用 MAX 取两值较大者
	if s.driver == "pgx" {
		maxFn = "GREATEST" // postgres 没有双参数 MAX
	}
	return `INSERT INTO report_stats (minute, node_id, api_type, total, errors, latency_sum_ms, latency_max_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (minute, node_id, api_type) DO UPDATE SET
		total = report_stats.total + excluded.total,
		errors = report_stats.errors + excluded.errors,
		latency_sum_ms = report_stats.latency_sum_ms + excluded.latency_sum_ms,
		latency_max_ms = ` + maxFn + `(report_stats.latency_max_ms, excluded.latency_max_ms)`
}

// AddReport 累加一批上报：stats 按分钟桶合并，probes 逐条追加；两边都落数据库。
func (s *Store) AddReport(p ReportPayload) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.Begin()
	if err != nil {
		log.Printf("[db] begin transaction failed: %v", err)
		return
	}
	statStmt, err := tx.Prepare(q(s.driver, s.upsertStatSQL()))
	if err != nil {
		log.Printf("[db] prepare stat failed: %v", err)
		tx.Rollback()
		return
	}
	probeStmt, err := tx.Prepare(q(s.driver, `INSERT INTO report_probes (created_at, node_id, api_type, raw, status, latency_ms, body, source, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`))
	if err != nil {
		log.Printf("[db] prepare probe failed: %v", err)
		statStmt.Close()
		tx.Rollback()
		return
	}

	for _, m := range p.Stats {
		k := statKey(m)
		old := s.stats[k]
		old.Minute, old.NodeID, old.APIType = m.Minute, m.NodeID, m.APIType
		old.Total += m.Total
		old.Errors += m.Errors
		old.LatencySumMs += m.LatencySumMs
		if m.LatencyMaxMs > old.LatencyMaxMs {
			old.LatencyMaxMs = m.LatencyMaxMs
		}
		s.stats[k] = old
		if _, err := statStmt.Exec(m.Minute, m.NodeID, m.APIType, m.Total, m.Errors, m.LatencySumMs, m.LatencyMaxMs); err != nil {
			log.Printf("[db] insert stat failed: %v", err)
		}
	}
	for _, item := range p.Probes {
		if item.Source == "" {
			item.Source = "http" // 节点经 HTTP /report 上报；WS 通道在 ws.go 里改写为 ws
		}
		if item.CreatedAt.IsZero() {
			item.CreatedAt = flexTime{time.Now().UTC()}
		}
		body := ""
		if len(item.Body) > 0 {
			// 节点把 body 作为字符串放进 JSON，RawMessage 拿到的是带引号的字面量，
			// 这里解一层，落库/回传都是原始 JSON 文本而不是再套一层引号。
			raw := item.Body
			if raw[0] == '"' {
				var str string
				if json.Unmarshal(raw, &str) == nil {
					raw = []byte(str)
				}
			}
			body = string(raw)
		}
		s.probes = append(s.probes, item)
		if _, err := probeStmt.Exec(item.CreatedAt.UnixMilli(), item.NodeID, item.APIType, item.Raw, item.Status, item.LatencyMs, body, item.Source, item.Error); err != nil {
			log.Printf("[db] insert probe failed: %v", err)
		}
	}
	statStmt.Close()
	probeStmt.Close()
	if err := tx.Commit(); err != nil {
		log.Printf("[db] commit report failed: %v", err)
	}
}

// probeFilter 对应 GET /api/v1/probes 的过滤条件。
type probeFilter struct {
	NodeID  string
	APIType string
	Source  string
	Since   time.Time
	Limit   int
	Offset  int
}

// QueryProbes 按条件过滤，按时间倒序分页返回（读内存缓存）。
func (s *Store) QueryProbes(f probeFilter) ([]ProbeItem, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	matched := make([]ProbeItem, 0, len(s.probes))
	for _, p := range s.probes {
		if f.NodeID != "" && p.NodeID != f.NodeID {
			continue
		}
		if f.APIType != "" && p.APIType != f.APIType {
			continue
		}
		if f.Source != "" && p.Source != f.Source {
			continue
		}
		if !f.Since.IsZero() && p.CreatedAt.Before(f.Since) {
			continue
		}
		matched = append(matched, p)
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].CreatedAt.After(matched[j].CreatedAt.Time) })

	total := len(matched)
	start := f.Offset
	if start > total {
		start = total
	}
	end := start + f.Limit
	if end > total {
		end = total
	}
	return matched[start:end], total
}

// usageByType 是一种接口类型的汇总。
type usageByType struct {
	APIType string `json:"apiType"`
	Total   int64  `json:"total"`
	Up      int64  `json:"up"`
	Down    int64  `json:"down"`
	Invalid int64  `json:"invalid"`
	AvgMs   int64  `json:"avgMs"`
}

// Usage 按小时窗口聚合 stats。hours <= 0 表示全部。
func (s *Store) Usage(hours int) (total, up, down, invalid int64, byType []usageByType) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var sinceMinute int64
	if hours > 0 {
		sinceMinute = time.Now().UTC().Add(-time.Duration(hours)*time.Hour).Unix() / 60
	}
	type agg struct{ total, up, down, invalid, latencySum int64 }
	m := make(map[string]*agg)
	for _, st := range s.stats {
		if sinceMinute > 0 && st.Minute < sinceMinute {
			continue
		}
		a := m[st.APIType]
		if a == nil {
			a = &agg{}
			m[st.APIType] = a
		}
		a.total += st.Total
		a.up += max64(0, st.Total-st.Errors)
		a.down += st.Errors
		a.latencySum += st.LatencySumMs

		total += st.Total
		up += max64(0, st.Total-st.Errors)
		down += st.Errors
	}
	for apiType, a := range m {
		avg := int64(0)
		if a.up > 0 {
			avg = a.latencySum / a.up
		}
		byType = append(byType, usageByType{APIType: apiType, Total: a.total, Up: a.up, Down: a.down, Invalid: a.invalid, AvgMs: avg})
	}
	sort.Slice(byType, func(i, j int) bool { return byType[i].Total > byType[j].Total })
	return
}

// nodeStat 是单个节点在时间窗口内的聚合结果（stats 求和 + probes 分位）。
type nodeStat struct {
	NodeID     string
	Total      int64
	Errors     int64
	LatencySum int64
	LatencyMax int64
	LastMinute int64
	P95        int64
}

// NodeStats 按节点聚合 stats 窗口数据，并用同窗口的 probes 算 P95。
// hours <= 0 表示不限时间。
func (s *Store) NodeStats(hours int) map[string]nodeStat {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var sinceMinute int64
	var sinceTime time.Time
	if hours > 0 {
		now := time.Now().UTC()
		sinceMinute = now.Add(-time.Duration(hours)*time.Hour).Unix() / 60
		sinceTime = now.Add(-time.Duration(hours) * time.Hour)
	}

	out := make(map[string]nodeStat)
	for _, st := range s.stats {
		if sinceMinute > 0 && st.Minute < sinceMinute {
			continue
		}
		n := out[st.NodeID]
		n.NodeID = st.NodeID
		n.Total += st.Total
		n.Errors += st.Errors
		n.LatencySum += st.LatencySumMs
		if st.LatencyMaxMs > n.LatencyMax {
			n.LatencyMax = st.LatencyMaxMs
		}
		if st.Minute > n.LastMinute {
			n.LastMinute = st.Minute
		}
		out[st.NodeID] = n
	}

	// P95：按节点收集窗口内的拨测延迟后取分位。
	lat := make(map[string][]int64)
	for _, p := range s.probes {
		if !sinceTime.IsZero() && p.CreatedAt.Before(sinceTime) {
			continue
		}
		lat[p.NodeID] = append(lat[p.NodeID], p.LatencyMs)
	}
	for id, list := range lat {
		n, ok := out[id]
		if !ok {
			n.NodeID = id
		}
		n.P95 = percentile(list, 95)
		out[id] = n
	}
	return out
}

// seriesPoint 是趋势图上的一个点，按 bucketMinutes 合并分钟桶。
type seriesPoint struct {
	Minute     int64 `json:"minute"`
	Total      int64 `json:"total"`
	Errors     int64 `json:"errors"`
	LatencySum int64 `json:"latencySum"` // 用于算每个桶的平均延迟
}

// Series 把 stats 合并成时间序列，bucketMinutes 为合并粒度（<=1 表示按分钟）。
func (s *Store) Series(hours, bucketMinutes int) []seriesPoint {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if bucketMinutes < 1 {
		bucketMinutes = 1
	}
	var sinceMinute int64
	if hours > 0 {
		sinceMinute = time.Now().UTC().Add(-time.Duration(hours)*time.Hour).Unix() / 60
	}
	agg := make(map[int64]*seriesPoint)
	for _, st := range s.stats {
		if sinceMinute > 0 && st.Minute < sinceMinute {
			continue
		}
		bucket := st.Minute - st.Minute%int64(bucketMinutes)
		p := agg[bucket]
		if p == nil {
			p = &seriesPoint{Minute: bucket}
			agg[bucket] = p
		}
		p.Total += st.Total
		p.Errors += st.Errors
		p.LatencySum += st.LatencySumMs
	}
	out := make([]seriesPoint, 0, len(agg))
	for _, p := range agg {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Minute < out[j].Minute })
	return out
}

// NodeSeries 按节点返回时间序列，用于表格里的迷你走势图。
func (s *Store) NodeSeries(hours, bucketMinutes int) map[string][]seriesPoint {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if bucketMinutes < 1 {
		bucketMinutes = 1
	}
	var sinceMinute int64
	if hours > 0 {
		sinceMinute = time.Now().UTC().Add(-time.Duration(hours)*time.Hour).Unix() / 60
	}
	agg := make(map[string]map[int64]*seriesPoint)
	for _, st := range s.stats {
		if sinceMinute > 0 && st.Minute < sinceMinute {
			continue
		}
		bucket := st.Minute - st.Minute%int64(bucketMinutes)
		byBucket := agg[st.NodeID]
		if byBucket == nil {
			byBucket = make(map[int64]*seriesPoint)
			agg[st.NodeID] = byBucket
		}
		p := byBucket[bucket]
		if p == nil {
			p = &seriesPoint{Minute: bucket}
			byBucket[bucket] = p
		}
		p.Total += st.Total
		p.Errors += st.Errors
		p.LatencySum += st.LatencySumMs
	}
	out := make(map[string][]seriesPoint, len(agg))
	for id, byBucket := range agg {
		list := make([]seriesPoint, 0, len(byBucket))
		for _, p := range byBucket {
			list = append(list, *p)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Minute < list[j].Minute })
		out[id] = list
	}
	return out
}

// statusCount 是状态码分布的桶。
type statusCount struct {
	Code  int `json:"code"`
	Count int `json:"count"`
}

// StatusCodes 统计窗口内拨测明细的状态码分布，按次数倒序。
func (s *Store) StatusCodes(since time.Time) []statusCount {
	s.mu.RLock()
	defer s.mu.RUnlock()

	m := make(map[int]int)
	for _, p := range s.probes {
		if !since.IsZero() && p.CreatedAt.Before(since) {
			continue
		}
		m[p.Status]++
	}
	out := make([]statusCount, 0, len(m))
	for code, n := range m {
		out = append(out, statusCount{Code: code, Count: n})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].Code < out[j].Code
		}
		return out[i].Count > out[j].Count
	})
	return out
}

// percentile 返回升序 list 的 p 分位值（p 取 1-100，空切片返回 0）。
func percentile(list []int64, p int) int64 {
	if len(list) == 0 {
		return 0
	}
	cp := make([]int64, len(list))
	copy(cp, list)
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	idx := (len(cp)*p + 99) / 100 // 向上取整，避免小样本取到 0 号位
	if idx < 1 {
		idx = 1
	}
	if idx > len(cp) {
		idx = len(cp)
	}
	return cp[idx-1]
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func toString(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [24]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// trimSQL 仅用于日志展示，去掉换行与多余空白。
func trimSQL(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
