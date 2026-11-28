package main

// ==================== 由中间件托管节点的远端配置 ====================
//
// 节点侧本来就有「从 remote-config-url 拉一份 JSON 覆盖本地配置」的能力（见 src/config_api.go
// 的 applyRemoteConfig / refreshRemoteConfig）。本文件让中间件自己成为这个 URL 的提供方：
//
//	保存配置（persist=true）时
//	  1. 把本次下发后的**完整生效配置**脱敏（凭据键整键剔除）序列化成 JSON 存库；
//	  2. 通过 GET /remote-config/<token> 公开可读（token 是不可猜的能力凭证，等价于一条签名链接）；
//	  3. 顺手把 remote-config-url 写进下发 payload —— 节点会把它落到自己的 setting.json；
//	→ 节点重启时自己来拉这份文档，配置不会回到「上次手改之前」的旧状态。
//
// 为什么脱敏是「剔除」而不是写成 ***：
//
//	这份文档会被节点直接 applyConfigMap 消费。写 *** 等于给节点一个假值（还会被当成
//	"远端配置里出现的凭据键"报警），而远端本来就不该也不能覆盖凭据
//	（configRemoteProtectedKeys：access-token / report-token，加上 node-key 绝不能外泄——
//	拿到 node-key 就能冒充这个节点连上 WS 收拨测指令）。所以整键不写进文档。
//
// 与「远端配置」字段的关系：
//
//	节点自己的 remote-config-url 可以是任何地址。管理员在本页显式填了别的地址时，
//	这里不覆盖（尊重显式操作），只在保存结果的 HubSkipped 里说明原因。

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// hubSettingBaseURL settings 表里存「托管对外地址」的键。
const hubSettingBaseURL = "hub-base-url"

// hubSecretKeys 托管文档里整键剔除的凭据（与节点侧 configSecretKeys 同口径）。
// 这份文档由公开 URL 提供：泄露 access-token 等于交出节点管理面，泄露 node-key 等于
// 可冒充该节点连上 WS —— 两样都不能出现。
var hubSecretKeys = map[string]bool{
	"access-token": true,
	"node-key":     true,
	"report-token": true,
}

func hubSortedKeys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// hubDocument 是托管文档的元信息（回给前端），不含凭据。
type hubDocument struct {
	NodeID    string         `json:"nodeId"`
	Token     string         `json:"token"`
	URL       string         `json:"url"`
	Rev       int64          `json:"rev"`
	UpdatedAt int64          `json:"updatedAt"`
	UpdatedBy string         `json:"updatedBy,omitempty"`
	Keys      []string       `json:"keys,omitempty"`
	Stripped  []string       `json:"stripped,omitempty"`
	Config    map[string]any `json:"config,omitempty"` // 预览用，就是对外提供的那份 JSON
}

// hubRow 是 node_config_docs 的一行。
type hubRow struct {
	NodeID    string
	Token     string
	Doc       string
	Rev       int64
	UpdatedAt int64
	UpdatedBy string
	Stripped  []string
}

// hubBaseURL 返回节点能访问到的本服务地址（托管文档 URL 的前缀）。
// 优先用 settings 里的「托管对外地址」（反向代理 / 容器端口映射场景下自动探测不准），
// 否则按本次管理请求的 Host 推断。
func hubBaseURL(c fiber.Ctx) string {
	if v := strings.TrimRight(strings.TrimSpace(HUB_BASE_URL), "/"); v != "" {
		return v
	}
	if c == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(c.BaseURL()), "/")
}

func hubDocURL(base, token string) string {
	return strings.TrimRight(base, "/") + "/remote-config/" + token
}

func newHubToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// hubGetRow 读某个节点的托管文档；不存在返回 (nil, nil)。
func hubGetRow(nodeID string) (*hubRow, error) {
	if appDB == nil {
		return nil, errors.New("数据库未初始化")
	}
	var r hubRow
	var stripped string
	err := appDB.QueryRow(
		q(appDBDriver, `SELECT node_id, token, doc, rev, updated_at, updated_by, stripped FROM node_config_docs WHERE node_id = ?`),
		nodeID,
	).Scan(&r.NodeID, &r.Token, &r.Doc, &r.Rev, &r.UpdatedAt, &r.UpdatedBy, &stripped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if stripped != "" {
		_ = json.Unmarshal([]byte(stripped), &r.Stripped)
	}
	return &r, nil
}

// hubEnsureToken 取节点的托管 token，没有就生成一个（并发下用 insert-ignore 兜底）。
func hubEnsureToken(nodeID string) (string, error) {
	if appDB == nil {
		return "", errors.New("数据库未初始化")
	}
	if row, err := hubGetRow(nodeID); err != nil {
		return "", err
	} else if row != nil && row.Token != "" {
		return row.Token, nil
	}
	tok, err := newHubToken()
	if err != nil {
		return "", err
	}
	stmt := q(appDBDriver, `INSERT INTO node_config_docs (node_id, token, doc, rev, updated_at, updated_by, stripped) VALUES (?, ?, '', 0, ?, '', '')`)
	if appDBDriver == "mysql" {
		stmt = q(appDBDriver, `INSERT IGNORE INTO node_config_docs (node_id, token, doc, rev, updated_at, updated_by, stripped) VALUES (?, ?, '', 0, ?, '', '')`)
	} else {
		stmt += ` ON CONFLICT (node_id) DO NOTHING`
	}
	if _, err := appDB.Exec(stmt, nodeID, tok, nowMillis()); err != nil {
		return "", err
	}
	// 竞态时以库里已有的为准
	row, err := hubGetRow(nodeID)
	if err != nil {
		return "", err
	}
	if row == nil || row.Token == "" {
		return "", errors.New("托管 token 写入失败")
	}
	return row.Token, nil
}

// hubRotateToken 换一个 token（旧地址立刻失效，节点要重新保存一次配置才会拿到新地址）。
func hubRotateToken(nodeID string) (string, error) {
	if _, err := hubEnsureToken(nodeID); err != nil {
		return "", err
	}
	tok, err := newHubToken()
	if err != nil {
		return "", err
	}
	if _, err := appDB.Exec(
		q(appDBDriver, `UPDATE node_config_docs SET token = ?, updated_at = ? WHERE node_id = ?`),
		tok, nowMillis(), nodeID,
	); err != nil {
		return "", err
	}
	return tok, nil
}

// hubDesensitize 生成可以公开托管的那份配置：剔除凭据键与空值，其余原样保留。
//
// 剔除凭据键而不是打码：这份 JSON 会被节点当作真实配置应用，打码值会污染节点内存；
// 远端下发本来就跳过这些键（见 configRemoteProtectedKeys），写进去只会多一条告警。
func hubDesensitize(cfg map[string]any) (map[string]any, []string) {
	clean := make(map[string]any, len(cfg))
	var stripped []string
	for key, v := range cfg {
		if hubSecretKeys[key] {
			stripped = append(stripped, key)
			continue
		}
		switch val := v.(type) {
		case nil:
			continue
		case string:
			// 快照里凭据会回显成 ***；空串在节点侧等于"不覆盖"，留着只是噪音
			if strings.TrimSpace(val) == "" || strings.TrimSpace(val) == "***" {
				if strings.TrimSpace(val) == "***" {
					stripped = append(stripped, key)
				}
				continue
			}
			clean[key] = val
		default:
			clean[key] = val
		}
	}
	sort.Strings(stripped)
	return clean, stripped
}

// hubPublish 把一次下发后的配置快照写成托管文档（rev 自增）。
func hubPublish(nodeID, by string, cfg map[string]any) (*hubDocument, error) {
	if appDB == nil {
		return nil, errors.New("数据库未初始化")
	}
	if _, err := hubEnsureToken(nodeID); err != nil {
		return nil, err
	}
	clean, stripped := hubDesensitize(cfg)
	doc, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return nil, err
	}
	strippedJSON, _ := json.Marshal(stripped)
	if _, err := appDB.Exec(
		q(appDBDriver, `UPDATE node_config_docs SET doc = ?, rev = rev + 1, updated_at = ?, updated_by = ?, stripped = ? WHERE node_id = ?`),
		string(doc), nowMillis(), by, string(strippedJSON), nodeID,
	); err != nil {
		return nil, err
	}
	row, err := hubGetRow(nodeID)
	if err != nil || row == nil {
		return nil, orErr(err, errors.New("托管文档写入后读取失败"))
	}
	return row.toDocument(), nil
}

func orErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func (r *hubRow) toDocument() *hubDocument {
	out := &hubDocument{
		NodeID:    r.NodeID,
		Token:     r.Token,
		Rev:       r.Rev,
		UpdatedAt: r.UpdatedAt,
		UpdatedBy: r.UpdatedBy,
		Stripped:  r.Stripped,
	}
	if r.Doc != "" {
		var cfg map[string]any
		if json.Unmarshal([]byte(r.Doc), &cfg) == nil {
			out.Config = cfg
			out.Keys = hubSortedKeys(cfg)
		}
	}
	return out
}

// ==================== 公开读取：节点来拉配置 ====================

// hubPublicHandler GET /remote-config/:token —— 公开接口，token 即能力凭证。
// 节点侧 fetchRemoteConfig 是裸 GET（不带任何头），所以这里也不能要求鉴权。
func hubPublicHandler(c fiber.Ctx) error {
	token := strings.TrimSpace(c.Params("token"))
	// 容忍 xxx.json 这种写法（手工贴地址时容易带后缀）
	token = strings.TrimSuffix(token, ".json")
	if token == "" || appDB == nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "not found"})
	}
	var doc, updatedBy string
	var rev, updatedAt int64
	err := appDB.QueryRow(
		q(appDBDriver, `SELECT doc, rev, updated_at, updated_by FROM node_config_docs WHERE token = ?`), token,
	).Scan(&doc, &rev, &updatedAt, &updatedBy)
	if errors.Is(err, sql.ErrNoRows) || doc == "" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "not found"})
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	// 节点每次启动 / 刷新都要拿到最新一份，绝不能被中间缓存住
	c.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSONCharsetUTF8)
	c.Set(fiber.HeaderCacheControl, "no-store, max-age=0")
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("X-Hub-Revision", fmt.Sprint(rev))
	return c.SendString(doc)
}

// ==================== 管理端 ====================

// adminHubInfoHandler GET /admin/node-config/hosted?nodeId= —— 托管文档的现状。
func adminHubInfoHandler(c fiber.Ctx) error {
	nodeID := strings.TrimSpace(c.Query("nodeId"))
	if nodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	return hubInfoResp(c, nodeID)
}

// hubInfoResp 组装托管现状（管理端 GET 与 POST 共用一个出口）。
func hubInfoResp(c fiber.Ctx, nodeID string) error {
	base := hubBaseURL(c)
	// configured 是「页面上该填什么」（空 = 自动），baseUrl 是「实际生效的前缀」——
	// 两者分开，前端输入框才不会在自动模式下把推断出来的地址当成已配置的值回填。
	configured := strings.TrimSpace(HUB_BASE_URL)
	resp := fiber.Map{
		"nodeId":     nodeID,
		"exists":     false,
		"baseUrl":    base,
		"configured": configured,
		"autoBase":   configured == "",
	}
	row, err := hubGetRow(nodeID)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if row == nil {
		return c.JSON(resp)
	}
	doc := row.toDocument()
	doc.URL = hubDocURL(base, row.Token)
	if base == "" {
		doc.URL = ""
	}
	resp["exists"] = row.Doc != ""
	resp["hub"] = doc
	return c.JSON(resp)
}

// adminHubSettingsHandler POST /admin/node-config/hub —— 设置托管对外地址 / 轮换 token。
type hubSettingsReq struct {
	NodeID      string  `json:"nodeId"`
	BaseURL     *string `json:"baseUrl"`     // nil=不改；""=恢复自动（按请求 Host 推断）
	RotateToken bool    `json:"rotateToken"` // true=换一个不可猜的新地址（旧地址立刻失效）
}

func adminHubSettingsHandler(c fiber.Ctx) error {
	var req hubSettingsReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	req.NodeID = strings.TrimSpace(req.NodeID)
	if req.NodeID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "nodeId 必填"})
	}
	if req.BaseURL != nil {
		v := strings.TrimRight(strings.TrimSpace(*req.BaseURL), "/")
		if v == "" {
			if _, err := appDB.Exec(q(appDBDriver, `DELETE FROM settings WHERE key = ?`), hubSettingBaseURL); err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "清除托管地址失败：" + err.Error()})
			}
			HUB_BASE_URL = ""
		} else {
			if !strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "托管地址必须以 http:// 或 https:// 开头"})
			}
			if err := saveDBSetting(appDB, hubSettingBaseURL, v); err != nil {
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "保存托管地址失败：" + err.Error()})
			}
			HUB_BASE_URL = v
		}
	}
	if req.RotateToken {
		if _, err := hubRotateToken(req.NodeID); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "轮换 token 失败：" + err.Error()})
		}
		log.Printf("[hub] token rotated for node %s", req.NodeID)
	}
	return hubInfoResp(c, req.NodeID)
}
