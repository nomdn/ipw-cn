package main

// 向导第一步的数据库连接：前端只选类型、填主机/端口/用户名/密码/库名，
// DSN 由后端拼装（MySQL 走 go-sql-driver 的 Config.FormatDSN，密码里有 @ / 也不会串），
// 库不存在时自动建库，最后把拼好的 DSN 写回 setting.json。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	gomysql "github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v3"
)

// dbConnectReq 是「选类型 + 填字段」形式的连接参数。
// dbDsn 仅作高级选项：填了就优先用它，其余字段忽略。
type dbConnectReq struct {
	DBType   string `json:"dbType"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
	SSLMode  string `json:"sslmode"`
	DataDir  string `json:"dataDir"`
	DBDSN    string `json:"dbDsn"`
}

// dbParams 是补齐默认值之后的连接参数。
type dbParams struct {
	Type     string // sqlite / mysql / postgres
	Host     string
	Port     int
	User     string
	Password string
	Database string
	SSLMode  string
	DataDir  string
	RawDSN   string
}

// normalizeDBParams 补默认值：端口、默认用户名、默认库名，让用户少填几格。
func normalizeDBParams(req dbConnectReq) dbParams {
	p := dbParams{
		Type:     strings.ToLower(strings.TrimSpace(req.DBType)),
		Host:     strings.TrimSpace(req.Host),
		Port:     req.Port,
		User:     strings.TrimSpace(req.User),
		Password: req.Password,
		Database: strings.TrimSpace(req.Database),
		SSLMode:  strings.ToLower(strings.TrimSpace(req.SSLMode)),
		DataDir:  strings.TrimSpace(req.DataDir),
		RawDSN:   strings.TrimSpace(req.DBDSN),
	}
	switch p.Type {
	case "mysql", "mariadb":
		p.Type = "mysql"
		if p.Host == "" {
			p.Host = "127.0.0.1"
		}
		if p.Port <= 0 {
			p.Port = 3306
		}
		if p.User == "" {
			p.User = "root"
		}
		if p.Database == "" {
			p.Database = "middleware_plus"
		}
	case "postgres", "postgresql", "pg":
		p.Type = "postgres"
		if p.Host == "" {
			p.Host = "127.0.0.1"
		}
		if p.Port <= 0 {
			p.Port = 5432
		}
		if p.User == "" {
			p.User = "postgres"
		}
		if p.Database == "" {
			p.Database = "middleware_plus"
		}
		if p.SSLMode == "" {
			p.SSLMode = "disable"
		}
	default:
		p.Type = "sqlite"
		if p.DataDir == "" {
			p.DataDir = DATA_DIR
		}
		if strings.TrimSpace(p.DataDir) == "" {
			p.DataDir = "./data"
		}
	}
	return p
}

// sqlitePath 返回 sqlite 的库文件路径（高级选项填了 DSN 就用它），并确保目录存在。
func sqlitePath(p dbParams) string {
	path := p.RawDSN
	if path == "" {
		path = filepath.Join(p.DataDir, "middleware-plus.db")
	} else if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		// 自定义文件名时也让它落在 dataDir 下，避免写到进程当前目录。
		if !filepath.IsAbs(path) && !strings.ContainsAny(path, `/\`) {
			path = filepath.Join(p.DataDir, path)
		}
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if dir := filepath.Dir(path); dir != "." && dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				log.Printf("[setup] create dir %s failed: %v", dir, err)
			}
		}
	}
	return path
}

// mysqlCfg 组装 MySQL 连接参数；dbName 传空用于「先连服务器再建库」。
func mysqlCfg(p dbParams, dbName string) *gomysql.Config {
	cfg := gomysql.NewConfig()
	cfg.User = p.User
	cfg.Passwd = p.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(p.Host, strconv.Itoa(p.Port))
	cfg.DBName = dbName
	cfg.ParseTime = true
	cfg.Loc = time.Local
	cfg.Timeout = 5 * time.Second
	cfg.ReadTimeout = 15 * time.Second
	cfg.WriteTimeout = 15 * time.Second
	cfg.Params = map[string]string{"charset": "utf8mb4"}
	return cfg
}

// pgDSN 组装 PostgreSQL 连接串；dbName 传空用于「先连 postgres 库再建库」。
func pgDSN(p dbParams, dbName string) string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(p.User, p.Password),
		Host:   net.JoinHostPort(p.Host, strconv.Itoa(p.Port)),
		Path:   "/" + dbName,
	}
	q := u.Query()
	q.Set("sslmode", p.SSLMode)
	q.Set("connect_timeout", "5")
	u.RawQuery = q.Encode()
	return u.String()
}

// setupDSN 返回要写进 setting.json 的完整连接串。
func setupDSN(p dbParams) string {
	switch dbDriver(p.Type) {
	case "mysql":
		if p.RawDSN != "" {
			return p.RawDSN
		}
		return mysqlCfg(p, p.Database).FormatDSN()
	case "pgx":
		if p.RawDSN != "" {
			return p.RawDSN
		}
		return pgDSN(p, p.Database)
	default:
		return sqlitePath(p)
	}
}

// openAndPing 打开连接池并 ping 一次；Ping 会真正建立 TCP 连接，能立刻暴露鉴权/网络问题。
func openAndPing(driver, dsn string) (*sql.DB, error) {
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, err
	}
	if driver == "sqlite" {
		db.SetMaxOpenConns(1)
	}
	done := make(chan error, 1)
	go func() { done <- db.Ping() }()
	select {
	case err := <-done:
		if err != nil {
			db.Close()
			return nil, err
		}
	case <-time.After(8 * time.Second):
		db.Close()
		return nil, fmt.Errorf("连接超时，检查主机与端口是否可达")
	}
	return db, nil
}

// isUnknownDatabase 判断错误是不是「库不存在」，只有这种错误才值得自动建库。
func isUnknownDatabase(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "unknown database") || strings.Contains(msg, "1049") {
		return true
	}
	// pgx: SQLSTATE 3D000 = invalid_catalog_name，文案形如 database "x" does not exist
	if strings.Contains(msg, "3d000") {
		return true
	}
	return strings.Contains(msg, "does not exist") && strings.Contains(msg, "database")
}

// createDatabase 自动建库：MySQL 连服务器不带库名，PostgreSQL 连 postgres 库。
func createDatabase(p dbParams) error {
	switch dbDriver(p.Type) {
	case "mysql":
		db, err := openAndPing("mysql", mysqlCfg(p, "").FormatDSN())
		if err != nil {
			return err
		}
		defer db.Close()
		stmt := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci",
			strings.ReplaceAll(p.Database, "`", "``"))
		_, err = db.Exec(stmt)
		return err
	case "pgx":
		var lastErr error
		// 有的实例没有 postgres 库（极少见），退回 template1。
		for _, maintenance := range []string{"postgres", "template1"} {
			db, err := openAndPing("pgx", pgDSN(p, maintenance))
			if err != nil {
				lastErr = err
				continue
			}
			stmt := fmt.Sprintf(`CREATE DATABASE "%s"`, strings.ReplaceAll(p.Database, `"`, `""`))
			_, err = db.Exec(stmt)
			db.Close()
			if err == nil {
				return nil
			}
			if strings.Contains(strings.ToLower(err.Error()), "already exists") {
				return nil
			}
			lastErr = err
		}
		return lastErr
	}
	return fmt.Errorf("该数据库类型不支持自动建库")
}

// openSetupDB 连接数据库；库不存在时（autoCreate=true）自动建库后重试。
// 返回 dsn 与「是否新建了库」，供前端提示。
func openSetupDB(p dbParams, autoCreate bool) (db *sql.DB, driver, dsn string, created bool, err error) {
	driver = dbDriver(p.Type)
	dsn = setupDSN(p)
	db, err = openAndPing(driver, dsn)
	if err == nil {
		return db, driver, dsn, false, nil
	}
	if driver == "sqlite" || !autoCreate || !isUnknownDatabase(err) {
		return nil, driver, dsn, false, err
	}
	if cerr := createDatabase(p); cerr != nil {
		return nil, driver, dsn, false, fmt.Errorf("%s（自动建库也失败：%s）", err.Error(), cerr.Error())
	}
	log.Printf("[setup] database created: %s/%s", p.Type, p.Database)
	db, err = openAndPing(driver, dsn)
	if err != nil {
		return nil, driver, dsn, false, err
	}
	return db, driver, dsn, true, nil
}

// dbVersion 取一句版本信息，测试成功时显示给用户确认连的是哪台库。
func dbVersion(db *sql.DB, driver string) string {
	var sqlText string
	switch driver {
	case "mysql":
		sqlText = "SELECT VERSION()"
	case "pgx":
		sqlText = "SHOW server_version"
	default:
		sqlText = "SELECT sqlite_version()"
	}
	var v string
	if err := db.QueryRow(sqlText).Scan(&v); err != nil {
		return ""
	}
	if driver == "sqlite" {
		return "SQLite " + v
	}
	if driver == "pgx" {
		return "PostgreSQL " + v
	}
	return "MySQL " + v
}

// humanizeDBError 把常见连接错误翻成人话，避免向导里甩一坨驱动原文。
func humanizeDBError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "access denied") && strings.Contains(low, "to database"):
		return "账号能连上，但没有访问/创建这个库的权限，换一个有权限的账号或先在库里建好：" + msg
	case strings.Contains(low, "permission denied to create database"):
		return "账号没有建库权限，请先在数据库里建好库再填库名：" + msg
	case strings.Contains(low, "access denied") || strings.Contains(low, "password authentication failed") ||
		strings.Contains(low, "role") && strings.Contains(low, "does not exist"):
		return "用户名或密码不对：" + msg
	case strings.Contains(low, "refused") || strings.Contains(low, "no connection could be made") ||
		strings.Contains(low, "cannot assign requested address"):
		return "连不上，主机或端口不通（数据库没启动 / 防火墙拦住 / 端口填错）：" + msg
	case strings.Contains(low, "no such host") || strings.Contains(low, "server misbehaving") ||
		strings.Contains(low, "lookup"):
		return "主机名解析失败，检查地址是否写错：" + msg
	case strings.Contains(low, "timeout") || strings.Contains(low, "超时"):
		return "连接超时，检查主机与端口是否可达：" + msg
	case strings.Contains(low, "ssl") && strings.Contains(low, "not supported"):
		return "对方不支持 SSL，把 SSL 模式改成 disable 再试：" + msg
	}
	return msg
}

// setupTestDatabaseHandler POST /setup/test-database —— 只测连接，不建表、不写文件。
func setupTestDatabaseHandler(c fiber.Ctx) error {
	if !requireSetupStep(c, "database") {
		return nil
	}
	var req dbConnectReq
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	p := normalizeDBParams(req)
	db, driver, dsn, created, err := openSetupDB(p, true)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": humanizeDBError(err)})
	}
	defer db.Close()
	return c.JSON(fiber.Map{
		"ok":      true,
		"dbType":  p.Type,
		"driver":  driver,
		"version": dbVersion(db, driver),
		"dsn":     maskDSN(dsn),
		"created": created,
		"hint":    "连接正常，可以保存继续",
	})
}
