package main

// 后台新增节点：和向导第 3 步写同一张 nodes 表、走同一套校验，
// 区别只在于这里是 JWT 保护的管理接口，写库后立刻重建转发池与 key 表。

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// adminCreateNodeHandler POST /admin/nodes —— 新增一个上游节点。
// 请求体与 /setup/node 一致：id / label / url / ws / stack / apiToken / wsKey。
func adminCreateNodeHandler(c fiber.Ctx) error {
	if appDB == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database not configured"})
	}

	var req setupNodeReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}

	n := NodeRecord{
		ID:       strings.TrimSpace(req.ID),
		Label:    strings.TrimSpace(req.Label),
		URL:      strings.TrimSpace(req.URL),
		WS:       req.WS,
		Stack:    strings.TrimSpace(req.Stack),
		Location: req.Location,
		APIToken: strings.TrimSpace(req.APIToken),
		WSKey:    strings.TrimSpace(req.WSKey),
	}
	if err := normalizeNode(&n); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if n.Label == "" {
		n.Label = n.ID
	}

	// 新增语义：标识重复直接拒绝，避免覆盖掉已有节点的 token 与上报数据归属。
	var exists int
	if err := appDB.QueryRow(q(appDBDriver, `SELECT COUNT(1) FROM nodes WHERE id = ?`), n.ID).Scan(&exists); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if exists > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "节点标识已存在：" + n.ID})
	}

	if err := saveNode(appDB, n); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	nodes, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	applyNodes(nodes)
	log.Printf("[admin] node added: %s (%s, ws=%v, location=%v)", n.ID, n.URL, n.WS, n.Location)

	return c.Status(fiber.StatusCreated).JSON(fiber.Map{
		"ok": true,
		"node": fiber.Map{
			"id": n.ID, "label": n.Label, "url": n.URL,
			"ws": n.WS, "stack": n.Stack, "location": n.Location,
			"hasApiToken": n.APIToken != "", "hasWsKey": n.WSKey != "",
		},
	})
}

// nodeDetail 是编辑表单回显用的单节点视图。凭据按明文返回，
// 但接口在 JWT 之后，和节点池导出同一个信任边界。
func nodeDetail(n NodeRecord) fiber.Map {
	return fiber.Map{
		"id": n.ID, "label": n.Label, "url": n.URL,
		"ws": n.WS, "stack": n.Stack, "location": n.Location,
		"apiToken": n.APIToken, "wsKey": n.WSKey,
	}
}

// adminGetNodeHandler GET /admin/nodes/:id —— 取单个节点（含明文凭据）供编辑回显。
func adminGetNodeHandler(c fiber.Ctx) error {
	if appDB == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database not configured"})
	}
	id := strings.TrimSpace(c.Params("id"))
	nodes, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	for _, n := range nodes {
		if n.ID == id {
			return c.JSON(nodeDetail(n))
		}
	}
	return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "节点不存在：" + id})
}

// adminUpdateNodeHandler PUT /admin/nodes/:id —— 修改已有节点。
// id 取路径参数不可改，其余字段（含两类凭据）按请求体整组覆盖。
func adminUpdateNodeHandler(c fiber.Ctx) error {
	if appDB == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database not configured"})
	}
	id := strings.TrimSpace(c.Params("id"))

	var req setupNodeReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	n := NodeRecord{
		ID:       id,
		Label:    strings.TrimSpace(req.Label),
		URL:      strings.TrimSpace(req.URL),
		WS:       req.WS,
		Stack:    strings.TrimSpace(req.Stack),
		Location: req.Location,
		APIToken: strings.TrimSpace(req.APIToken),
		WSKey:    strings.TrimSpace(req.WSKey),
	}
	if err := normalizeNode(&n); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if n.Label == "" {
		n.Label = n.ID
	}

	var exists int
	if err := appDB.QueryRow(q(appDBDriver, `SELECT COUNT(1) FROM nodes WHERE id = ?`), id).Scan(&exists); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if exists == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "节点不存在：" + id})
	}

	if err := saveNode(appDB, n); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	nodes, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	applyNodes(nodes)
	log.Printf("[admin] node updated: %s (ws=%v, location=%v)", n.ID, n.WS, n.Location)
	return c.JSON(nodeDetail(n))
}

// adminDeleteNodeHandler DELETE /admin/nodes/:id —— 删除节点及其专属数据。
// 历史拨测明细（report_stats / report_probes）保留，供运维回溯；
// 节点专属的托管配置文档与连接统计随节点一起删掉，避免留下无主数据。
func adminDeleteNodeHandler(c fiber.Ctx) error {
	if appDB == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database not configured"})
	}
	id := strings.TrimSpace(c.Params("id"))
	if id == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "节点标识不能为空"})
	}

	var exists int
	if err := appDB.QueryRow(q(appDBDriver, `SELECT COUNT(1) FROM nodes WHERE id = ?`), id).Scan(&exists); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if exists == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "节点不存在：" + id})
	}

	tx, err := appDB.Begin()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`DELETE FROM nodes WHERE id = ?`,
		`DELETE FROM node_config_docs WHERE node_id = ?`,
		`DELETE FROM node_conn_stats WHERE node_id = ?`,
	} {
		if _, err := tx.Exec(q(appDBDriver, stmt), id); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if err := tx.Commit(); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	forgetNodeAttempt(id)
	nodes, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	applyNodes(nodes)
	log.Printf("[admin] node deleted: %s", id)
	return c.JSON(fiber.Map{"ok": true, "id": id})
}

// adminReorderNodesHandler POST /admin/nodes/order —— 重排节点池顺序。
//
// 顺序就是优先级：转发按数组顺序重试，/nodes 输出与服务端重建的各栈池都沿用这个顺序。
// 请求体 {"ids": [...]} 必须提交库中**全部**节点：少传的节点会保留旧的 sort_order，
// 结果可能落到新顺序中间，优先级与运维看到的列表不一致，所以这里直接拒绝而不是猜。
func adminReorderNodesHandler(c fiber.Ctx) error {
	if appDB == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "database not configured"})
	}

	var req struct {
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if len(req.IDs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ids 不能为空"})
	}

	nodes, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	known := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		known[n.ID] = true
	}

	ids := make([]string, 0, len(req.IDs))
	seen := make(map[string]bool, len(req.IDs))
	for _, raw := range req.IDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "节点标识不能为空"})
		}
		if !known[id] {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "节点不存在：" + id})
		}
		if seen[id] {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "重复的节点标识：" + id})
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) != len(nodes) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error": fmt.Sprintf("需要提交全部 %d 个节点的顺序，收到 %d 个", len(nodes), len(ids)),
		})
	}

	tx, err := appDB.Begin()
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	defer tx.Rollback()
	for i, id := range ids {
		if _, err := tx.Exec(q(appDBDriver, `UPDATE nodes SET sort_order = ? WHERE id = ?`), i, id); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if err := tx.Commit(); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	updated, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	applyNodes(updated)
	log.Printf("[admin] node order updated: %d nodes", len(ids))
	return c.JSON(fiber.Map{"ok": true, "ids": ids})
}
