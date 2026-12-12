package main

// 数据库连接与建表。支持 sqlite / mysql / postgres 三种，统一走 database/sql。
// 配置来源（优先级：环境变量 > setting.json > 默认值）：
//   DB_TYPE  = sqlite（默认）| mysql | postgres
//   DB_DSN   = sqlite 填文件路径；mysql 填 user:pass@tcp(host:3306)/dbname；postgres 填 postgres://user:pass@host:5432/dbname?sslmode=disable
// 由 readConfig 解析后写入全局变量 DB_TYPE / DB_DSN，这里直接取用。
// sqlite 的 DB_DSN 留空时，落到 DATA_DIR/middleware-plus.db。

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib" // 注册名 pgx
	_ "modernc.org/sqlite"             // 注册名 sqlite，纯 Go，不需要 CGO
)

// dbDriver 返回 database/sql 的驱动名。
func dbDriver(dbType string) string {
	switch strings.ToLower(strings.TrimSpace(dbType)) {
	case "mysql", "mariadb":
		return "mysql"
	case "postgres", "postgresql", "pg":
		return "pgx"
	default:
		return "sqlite"
	}
}

// resolveDSN 解析连接串，sqlite 缺省路径落在 DATA_DIR 下。
func resolveDSN(dbType, dsn string) string {
	if strings.TrimSpace(dsn) != "" {
		// sqlite 自定义 DSN 若是普通文件路径，先把父目录建好；":memory:" / "file:" 等形式跳过。
		if dbDriver(dbType) == "sqlite" && dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
			if dir := filepath.Dir(dsn); dir != "." && dir != "" {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					log.Printf("[db] create dsn dir %s failed: %v", dir, err)
				}
			}
		}
		return dsn
	}
	dir := DATA_DIR
	if dir == "" {
		dir = "./data"
	}
	// 老版本 newStore 会建这个目录，改成数据库后由这里负责，否则 sqlite 打不开文件。
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Printf("[db] create data dir %s failed: %v", dir, err)
	}
	return filepath.Join(dir, "middleware-plus.db")
}

// applySQLitePragmas 给 sqlite 文件 DSN 补并发相关的 pragma：
//   - journal_mode=WAL：允许一个写事务与若干并发读事务共存。默认的 rollback-journal 模式下
//     写会独占整个库，读写互斥；不加它的话，不管连接池开多大，读写照样全部排队串行。
//   - busy_timeout：另一个连接正持有写锁时等一会儿重试，而不是立刻报 "database is locked"
//     （热点路径上的 N+1 查询越多，命中这个错误的概率越高）。
// ":memory:" 没有文件锁/多进程并发这些问题，也不支持 WAL，跳过。
func applySQLitePragmas(dsn string) string {
	if dsn == ":memory:" || strings.Contains(dsn, "_pragma=") {
		return dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
}

// openDB 连接数据库并建表。失败返回 error，由调用方决定是否致命。
func openDB() (*sql.DB, string, error) {
	// readConfig 已按 env DB_TYPE/DB_DSN > setting.json db-type/db-dsn 填好全局变量。
	typ := DB_TYPE
	driver := dbDriver(typ)
	dsn := resolveDSN(typ, DB_DSN)
	if driver == "sqlite" {
		dsn = applySQLitePragmas(dsn)
	}

	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, driver, fmt.Errorf("open %s: %w", driver, err)
	}
	// SQLite：":memory:" 的数据只存在单个连接里，多连接各看各的空库，必须单连接；
	// 文件库配上 WAL 后可以放开到少量并发连接（仍远小于 mysql/pg 的池规模），
	// 否则 WAL 本身允许的"写的同时读"在 database/sql 这层也会被单连接重新压成串行。
	if driver == "sqlite" {
		if dsn == ":memory:" {
			db.SetMaxOpenConns(1)
		} else {
			db.SetMaxOpenConns(4)
		}
	}
	db.SetConnMaxLifetime(time.Hour)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, driver, fmt.Errorf("ping %s: %w", driver, err)
	}
	if err := initSchema(db, driver); err != nil {
		db.Close()
		return nil, driver, err
	}
	log.Printf("[db] connected: driver=%s dsn=%s", driver, maskDSN(dsn))
	return db, driver, nil
}

// q 把 SQL 里的 ? 占位符按方言转换：pgx 要 $1/$2/...，mysql/sqlite 原生用 ?。
// 所有带参数的 SQL 都过一遍这个函数，避免为每种库写一套语句。
func q(driver, sqlText string) string {
	if driver != "pgx" {
		return sqlText
	}
	var b strings.Builder
	b.Grow(len(sqlText) + 8)
	n := 0
	inSingle := false
	for i := 0; i < len(sqlText); i++ {
		ch := sqlText[i]
		if ch == '\'' {
			inSingle = !inSingle
			b.WriteByte(ch)
			continue
		}
		if ch == '?' && !inSingle {
			n++
			b.WriteByte('$')
			b.WriteString(toString(int64(n)))
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// maskDSN 日志里遮掉密码，只留连接位置。
func maskDSN(dsn string) string {
	if i := strings.Index(dsn, "://"); i >= 0 {
		rest := dsn[i+3:]
		if at := strings.Index(rest, "@"); at >= 0 {
			user := rest[:at]
			if colon := strings.Index(user, ":"); colon >= 0 {
				user = user[:colon]
			}
			return dsn[:i+3] + user + ":***" + rest[at:]
		}
	}
	if at := strings.Index(dsn, "@"); at >= 0 {
		left := dsn[:at]
		if colon := strings.Index(left, ":"); colon >= 0 {
			return left[:colon] + ":***" + dsn[at:]
		}
	}
	return dsn
}

// initSchema 建表：上报统计、拨测明细、节点信息、管理账号、配置项。
// 节点 token 明文存放，不做加密——方便运维直接核对与导入。
// setting.json 只留端口与数据库连接，其余配置（超时/限流/CORS/JWT/SMTP 等）存 settings 表。
func initSchema(db *sql.DB, driver string) error {
	stmts := []struct{ name, sql string }{
		{"report_stats", `CREATE TABLE IF NOT EXISTS report_stats (
			minute BIGINT NOT NULL,
			node_id VARCHAR(255) NOT NULL,
			api_type VARCHAR(64) NOT NULL,
			total BIGINT NOT NULL DEFAULT 0,
			errors BIGINT NOT NULL DEFAULT 0,
			latency_sum_ms BIGINT NOT NULL DEFAULT 0,
			latency_max_ms BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (minute, node_id, api_type)
		)`},
		{"report_probes", `CREATE TABLE IF NOT EXISTS report_probes (
			created_at BIGINT NOT NULL,
			node_id VARCHAR(255) NOT NULL,
			api_type VARCHAR(64) NOT NULL,
			raw TEXT NOT NULL DEFAULT '',
			status INT NOT NULL DEFAULT 0,
			latency_ms BIGINT NOT NULL DEFAULT 0,
			body TEXT NOT NULL DEFAULT '',
			source VARCHAR(32) NOT NULL DEFAULT '',
			error TEXT NOT NULL DEFAULT ''
		)`},
		// stack 只表示拨测/转发用的协议栈（DualStack / IPv4 / IPv6）；
		// location 是独立能力位，节点可以既做拨测又承接 IP 归属地查询。
		// sort_order 是节点在池里的顺序：转发按数组顺序重试，所以它同时就是优先级。
		// 数值小的排前面；相等的（老库刚补列时全是 0）按 id 兜底，保证顺序稳定。
		{"nodes", `CREATE TABLE IF NOT EXISTS nodes (
			id VARCHAR(255) PRIMARY KEY,
			label VARCHAR(255) NOT NULL DEFAULT '',
			url TEXT NOT NULL DEFAULT '',
			ws SMALLINT NOT NULL DEFAULT 0,
			stack VARCHAR(32) NOT NULL DEFAULT 'DualStack',
			location SMALLINT NOT NULL DEFAULT 0,
			api_token TEXT NOT NULL DEFAULT '',
			ws_key TEXT NOT NULL DEFAULT '',
			sort_order BIGINT NOT NULL DEFAULT 0,
			updated_at BIGINT NOT NULL DEFAULT 0
		)`},
		// 管理后台账号：username 为主键，密码只存 bcrypt 哈希，绝不存明文。
		{"users", `CREATE TABLE IF NOT EXISTS users (
			username VARCHAR(255) PRIMARY KEY,
			password_hash TEXT NOT NULL,
			created_at BIGINT NOT NULL DEFAULT 0
		)`},
		// 节点远端配置托管：每个节点一份脱敏后的 JSON 文档，token 是不可猜的读取凭证
		// （节点裸 GET /remote-config/<token> 拉取，见 node_config_hub.go）。
		// stripped 记录哪些键因是凭据被剔除，供控制台如实展示。
		{"node_config_docs", `CREATE TABLE IF NOT EXISTS node_config_docs (
			node_id VARCHAR(255) PRIMARY KEY,
			token VARCHAR(64) NOT NULL DEFAULT '',
			doc TEXT NOT NULL DEFAULT '',
			rev BIGINT NOT NULL DEFAULT 0,
			updated_at BIGINT NOT NULL DEFAULT 0,
			updated_by VARCHAR(255) NOT NULL DEFAULT '',
			stripped TEXT NOT NULL DEFAULT ''
		)`},
		// 节点连接统计：连接/掉线次数与最后上报的版本。掉线次数要跨中间件重启保留，
		// 否则运维在控制台重启一次，「这节点掉过几次」就全清零了（见 node_ops.go）。
		{"node_conn_stats", `CREATE TABLE IF NOT EXISTS node_conn_stats (
			node_id VARCHAR(255) PRIMARY KEY,
			connects BIGINT NOT NULL DEFAULT 0,
			disconnects BIGINT NOT NULL DEFAULT 0,
			last_version VARCHAR(64) NOT NULL DEFAULT '',
			first_connected_at BIGINT NOT NULL DEFAULT 0,
			last_connected_at BIGINT NOT NULL DEFAULT 0,
			last_disconnected_at BIGINT NOT NULL DEFAULT 0
		)`},
		// 配置项 KV：setting.json 只保留端口与数据库连接，其余配置都放这里。
		// value 存 JSON 字符串（数字/布尔/对象都按 JSON 编码），读写统一走 json.Marshal/Unmarshal。
		{"settings", `CREATE TABLE IF NOT EXISTS settings (
			key VARCHAR(255) PRIMARY KEY,
			value TEXT NOT NULL,
			updated_at BIGINT NOT NULL DEFAULT 0
		)`},
	}
	for _, s := range stmts {
		if _, err := db.Exec(s.sql); err != nil {
			return fmt.Errorf("create table %s: %w", s.name, err)
		}
	}
	// 拨测明细按时间查，加索引（有的库对 TEXT 建索引有限制，这里只索引 created_at）。
	if _, err := db.Exec(`CREATE INDEX IF NOT EXISTS idx_report_probes_created ON report_probes(created_at)`); err != nil {
		// MySQL 不支持 IF NOT EXISTS 的 CREATE INDEX，忽略重复索引错误即可。
		log.Printf("[db] create probe index: %v", err)
	}
	migrateNodesLocation(db)
	migrateNodesSortOrder(db)
	return nil
}

// migrateNodesSortOrder 给老库补 sort_order 列。
// 补列后所有节点都是 0，顺序仍按 id 兜底（与补列前一致）；运维在控制台拖一次就会写成 0..N-1。
func migrateNodesSortOrder(db *sql.DB) {
	_, err := db.Exec(`ALTER TABLE nodes ADD COLUMN sort_order BIGINT NOT NULL DEFAULT 0`)
	if err != nil && !isDuplicateColumn(err) {
		log.Printf("[db] add nodes.sort_order: %v", err)
	}
}

// migrateNodesLocation 给老库补 location 列，并把旧的 stack='location' 迁成
// 「DualStack + location=1」。老版本把归属地当成协议栈的一种，节点只能二选一；
// 现在归属地是独立能力位，迁移后这些节点既做拨测又接归属地查询。
func migrateNodesLocation(db *sql.DB) {
	_, err := db.Exec(`ALTER TABLE nodes ADD COLUMN location SMALLINT NOT NULL DEFAULT 0`)
	if err != nil && !isDuplicateColumn(err) {
		log.Printf("[db] add nodes.location: %v", err)
	}
	if _, err := db.Exec(`UPDATE nodes SET stack = 'DualStack', location = 1 WHERE LOWER(stack) = 'location'`); err != nil {
		log.Printf("[db] migrate legacy location nodes: %v", err)
	}
}

// isDuplicateColumn 判断列已存在的报错（三种库文案不同，统一按关键字匹配）。
func isDuplicateColumn(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate column") || strings.Contains(msg, "already exists")
}
