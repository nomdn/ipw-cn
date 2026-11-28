package main

// 首次启动向导：检测 setting.json / 数据库 / 账号 / 节点是否已配置。
// 前端据此决定显示四步向导（数据库→账号→节点→SMTP）还是登录页。
// setting.json 只存端口与数据库连接，其余配置写进数据库 settings 表。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// setupStatus 是前端探测向导进度的响应。
type setupStatus struct {
	Needed    bool   `json:"needed"`    // true = 还没配置完，显示向导
	Step      string `json:"step"`      // database / admin / node / smtp / done
	DBType    string `json:"dbType"`    // 当前数据库类型（不返回 DSN，避免泄露密码）
	HasAdmin  bool   `json:"hasAdmin"`  // users 表是否有账号
	HasNode   bool   `json:"hasNode"`   // nodes 表是否有节点
	HasSmtp   bool   `json:"hasSmtp"`   // settings 表是否配置过 SMTP
	HasConfig bool   `json:"hasConfig"` // setting.json 是否存在
	Message   string `json:"message"`   // 当前步骤的一句话说明
}

// countRows 统计表行数，表不存在或库未就绪时返回 0。
func countRows(db *sql.DB, table string) int {
	if db == nil {
		return 0
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		return 0
	}
	return n
}

// getSetupStatus 计算向导状态：数据库 → 账号 → 节点 → SMTP。
func getSetupStatus() setupStatus {
	st := setupStatus{
		DBType:    DB_TYPE,
		HasConfig: !CONFIG_MISSING,
		HasAdmin:  countRows(appDB, "users") > 0,
		HasNode:   countRows(appDB, "nodes") > 0,
		HasSmtp:   hasDBSetting(appDB, "smtp"),
	}
	if st.DBType == "" {
		st.DBType = "sqlite"
	}
	switch {
	case !st.HasConfig || st.countDBConfig() == 0:
		st.Step, st.Message = "database", "还没有配置数据库，先选一种数据库连接方式"
	case !st.HasAdmin:
		st.Step, st.Message = "admin", "数据库已连上，创建第一个管理员账号"
	case !st.HasNode:
		st.Step, st.Message = "node", "账号建好了，添加第一个上游节点"
	case !st.HasSmtp:
		st.Step, st.Message = "smtp", "节点接好了，最后配置 SMTP 邮件（可留空跳过）"
	default:
		st.Step, st.Message = "done", "配置完成，可以用账号登录了"
	}
	st.Needed = st.Step != "done"
	return st
}

// countDBConfig 判断数据库是否算「已配置」：
// db-dsn 非空，或 setting.json 里显式写了 db-type（含 sqlite），都算已配置。
// 只有文件里连 db-type 键都没有（首次启动默认模板除外）才需要引导。
func (setupStatus) countDBConfig() int {
	if strings.TrimSpace(DB_DSN) != "" {
		return 1
	}
	if strings.TrimSpace(os.Getenv("DB_TYPE")) != "" || strings.TrimSpace(DB_TYPE_FROM_FILE) != "" {
		return 1
	}
	return 0
}

// setupStatusHandler GET /setup/status —— 前端首屏探测。
func setupStatusHandler(c fiber.Ctx) error {
	return c.JSON(getSetupStatus())
}

// setupStepLabels 用于把步骤 key 说成人话，错误提示里直接用。
var setupStepLabels = map[string]string{
	"database": "数据库",
	"admin":    "管理员",
	"node":     "节点",
	"smtp":     "邮件",
}

// setupStepOrder 是向导的先后顺序，用来区分「还没到这一步」和「这一步已经做过了」。
var setupStepOrder = map[string]int{"database": 1, "admin": 2, "node": 3, "smtp": 4}

// setupStepOpen 判断向导的某一步是否还允许匿名调用。
// 这些都是无鉴权接口，配置完成后必须关掉：否则谁都能把数据库指向自己的实例、
// 或往转发池里塞一个自己的节点。
func setupStepOpen(step string) bool {
	st := getSetupStatus()
	if !st.Needed {
		return false
	}
	// 数据库这一步特例：还没建管理员前都允许改库（第一步填错了不至于卡死，
	// 此时也还没有账号可被劫持）；建了账号之后就只能登录后台改。
	if step == "database" {
		return !st.HasAdmin
	}
	return st.Step == step
}

// requireSetupStep 是上述判断的 Fiber 版本：允许时返回 true；
// 否则写 403 响应并返回 false（不能用 error 判断，c.JSON 成功时本身就返回 nil）。
func requireSetupStep(c fiber.Ctx, step string) bool {
	st := getSetupStatus()
	if !st.Needed {
		_ = c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "配置已完成，向导接口已关闭；要改配置请登录后台", "code": "setup_done", "step": st.Step,
		})
		return false
	}
	if setupStepOpen(step) {
		return true
	}
	msg := "「" + setupStepLabels[step] + "」这一步已完成，请按向导当前步骤继续"
	if setupStepOrder[step] > setupStepOrder[st.Step] {
		msg = "请先完成「" + setupStepLabels[st.Step] + "」这一步，再到" + setupStepLabels[step]
	}
	_ = c.Status(fiber.StatusForbidden).JSON(fiber.Map{
		"error": msg, "code": "setup_step_closed", "step": st.Step,
	})
	return false
}

// setupDatabaseHandler POST /setup/database —— 测试连接、建表、写回 setting.json、切换运行时连接。
// 连接串由后端按字段拼装（见 setup_db.go），前端不接触 DSN；库不存在时自动建库。
func setupDatabaseHandler(c fiber.Ctx) error {
	if !requireSetupStep(c, "database") {
		return nil
	}
	var req dbConnectReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	p := normalizeDBParams(req)
	driver := dbDriver(p.Type)
	db, _, dsn, created, err := openSetupDB(p, true)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": humanizeDBError(err)})
	}
	if err := initSchema(db, driver); err != nil {
		db.Close()
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "init schema failed: " + err.Error()})
	}
	version := dbVersion(db, driver)

	// setting.json 只写数据库三项；其余配置（含 JWT 密钥）落到新库的 settings 表。
	// sqlite 默认文件名由 data-dir 决定，db-dsn 留空即可，配置换机器也能直接用。
	patch := map[string]interface{}{"db-type": p.Type}
	if p.Type == "sqlite" {
		patch["data-dir"] = p.DataDir
		patch["db-dsn"] = p.RawDSN
		DATA_DIR = p.DataDir
	} else {
		patch["db-dsn"] = dsn
	}
	if err := writeSettingJSON(patch); err != nil {
		db.Close()
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "save config failed: " + err.Error()})
	}
	// appDBDriver 要先用新驱动，saveDBSetting 的方言占位符才对。
	appDBDriver = driver
	// 把本次生成的随机 JWT 密钥固化到 settings 表，避免向导完成后重启就得重新登录。
	if strings.TrimSpace(JWT_SECRET_CONFIGURED) == "" && len(JWT_SECRET) > 0 {
		if err := saveDBSetting(db, "jwt-secret", string(JWT_SECRET)); err != nil {
			log.Printf("[setup] WARN save jwt-secret failed: %v", err)
		} else {
			JWT_SECRET_CONFIGURED = string(JWT_SECRET)
		}
	}
	DB_TYPE = p.Type
	DB_DSN = dsn
	DB_TYPE_FROM_FILE = p.Type
	if appDB != nil {
		appDB.Close()
	}
	appDB = db
	appDBDriver = driver

	// 重建上报 store 指向新库，节点表重新加载；非基础配置也从新库 settings 表读一遍。
	initReport(newStore(db, driver))
	if err := loadDBSettings(db); err != nil {
		log.Printf("[setup] WARN reload settings: %v", err)
	}
	initNodeDB(db)
	log.Printf("[setup] database configured: driver=%s dsn=%s", driver, maskDSN(dsn))
	return c.JSON(fiber.Map{
		"ok": true, "dbType": p.Type, "version": version,
		"created": created, "step": "admin",
	})
}

// setupAdminReq 是第二步请求体。
type setupAdminReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// setupAdminHandler POST /setup/admin —— 创建第一个管理员，同时把环境变量方式固化为库记录。
func setupAdminHandler(c fiber.Ctx) error {
	if !requireSetupStep(c, "admin") {
		return nil
	}
	var req setupAdminReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if err := createUser(appDB, req.Username, req.Password); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	log.Printf("[setup] admin created: %s", strings.TrimSpace(req.Username))
	return c.JSON(fiber.Map{"ok": true, "step": "node"})
}

// setupNodeReq 是第三步请求体，字段对齐 nodes 表。
type setupNodeReq struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	URL      string `json:"url"`
	WS       bool   `json:"ws"`
	Stack    string `json:"stack"`
	Location bool   `json:"location"` // 归属地查询能力，与拨测并存
	APIToken string `json:"apiToken"`
	WSKey    string `json:"wsKey"`
}

// setupNodeHandler POST /setup/node —— 写入第一个节点并立即生效于转发池。
func setupNodeHandler(c fiber.Ctx) error {
	if !requireSetupStep(c, "node") {
		return nil
	}
	var req setupNodeReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	n := NodeRecord{
		ID: strings.TrimSpace(req.ID), Label: strings.TrimSpace(req.Label),
		URL: strings.TrimSpace(req.URL), WS: req.WS, Stack: strings.TrimSpace(req.Stack),
		Location: req.Location,
		APIToken: strings.TrimSpace(req.APIToken), WSKey: strings.TrimSpace(req.WSKey),
	}
	if err := normalizeNode(&n); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := saveNode(appDB, n); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	nodes, err := loadNodes(appDB)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	applyNodes(nodes)
	log.Printf("[setup] node added: %s (%s)", n.ID, n.URL)
	return c.JSON(fiber.Map{"ok": true, "step": "smtp"})
}

// setupSmtpHandler POST /setup/smtp —— 第 4 步：保存 SMTP 配置到 settings 表。
// host 留空表示暂不启用邮件，但配置仍写入（标记该步骤已完成）。
func setupSmtpHandler(c fiber.Ctx) error {
	if !requireSetupStep(c, "smtp") {
		return nil
	}
	var cfg SMTPConfig
	if err := json.Unmarshal(c.Body(), &cfg); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.User = strings.TrimSpace(cfg.User)
	cfg.From = strings.TrimSpace(cfg.From)
	cfg.To = strings.TrimSpace(cfg.To)
	cfg.TLS = strings.TrimSpace(cfg.TLS)
	if cfg.Enabled && cfg.Host == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "host required when enabled"})
	}
	if cfg.Port <= 0 {
		cfg.Port = 587
	}
	if cfg.TLS == "" {
		cfg.TLS = "none"
	}
	if err := saveDBSetting(appDB, "smtp", cfg); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	SMTP_CONFIG = cfg
	log.Printf("[setup] smtp configured: host=%s enabled=%v", cfg.Host, cfg.Enabled)
	return c.JSON(fiber.Map{"ok": true, "step": "done"})
}

// writeSettingJSON 把补丁写回 setting.json：已有键原样保留，只覆盖传入的键。
// 文件不存在时新建（此时用最小默认配置）。
func writeSettingJSON(patch map[string]interface{}) error {
	path := os.Getenv("SETTING_FILE")
	if path == "" {
		path = "setting.json"
	}
	data, err := os.ReadFile(path)
	var obj map[string]json.RawMessage
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		obj = make(map[string]json.RawMessage)
	} else if err := json.Unmarshal(data, &obj); err != nil {
		return fmt.Errorf("parse setting.json: %w", err)
	}
	for k, v := range patch {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		obj[k] = b
	}
	out, err := json.MarshalIndent(obj, "", "    ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, append(out, '\n'), 0o644); err != nil {
		return err
	}
	CONFIG_MISSING = false
	CONFIG_SOURCE = path
	return nil
}
