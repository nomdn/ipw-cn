package main

// 配置分层：setting.json 只存最基础项（port / ws-port / db-*）。
// 其余配置（超时/限流/CORS/JWT/SMTP 等）存数据库 settings 表，由这里加载。
// 优先级统一为：环境变量 > 数据库 settings 表 > 代码默认值。

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
)

// SMTPConfig 是邮件发送配置，密码明文入库（与节点 token 一致，方便运维核对）。
type SMTPConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	From     string `json:"from"`
	To       string `json:"to"`  // 默认收件人（告警/通知发到哪）
	TLS      string `json:"tls"` // none / starttls / ssl
}

var SMTP_CONFIG SMTPConfig

// loadDBSettings 从 settings 表读取配置覆盖全局变量，env 优先级最高。
// 在 openDB 之后、initAuth 之前调用——JWT 密钥要从这里取。
func loadDBSettings(db *sql.DB) error {
	rows, err := db.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return err
	}
	kv := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return err
		}
		kv[k] = v
	}
	rows.Close()

	// 先从库里取（json 解码），env 再覆盖。
	getStr := func(key, env string, def string) string {
		v := def
		if raw, ok := kv[key]; ok {
			var s string
			if json.Unmarshal([]byte(raw), &s) == nil {
				v = s
			}
		}
		if e := os.Getenv(env); e != "" {
			v = e
		}
		return v
	}
	getInt := func(key, env string, def int) (int, error) {
		v := def
		if raw, ok := kv[key]; ok {
			var n int
			if json.Unmarshal([]byte(raw), &n) == nil {
				v = n
			}
		}
		if e := os.Getenv(env); e != "" {
			n, err := strconv.Atoi(e)
			if err != nil {
				return 0, fmt.Errorf("parse %s: %w", env, err)
			}
			v = n
		}
		return v, nil
	}

	// JWT 密钥：env JWT_SECRET > settings.jwt-secret > 空（initAuth 会随机生成）
	JWT_SECRET_CONFIGURED = getStr("jwt-secret", "JWT_SECRET", "")

	// HTTP 超时
	if n, err := getInt("http-timeout-seconds", "HTTP_TIMEOUT", 30); err != nil {
		return err
	} else {
		HTTP_TIMEOUT = n
	}
	// 限流：默认 120，显式 0 = 不限流
	if n, err := getInt("rate-limit", "RATE_LIMIT", 120); err != nil {
		return err
	} else {
		RATE_LIMIT = n
	}
	// CORS / 可信代理 / gh-proxy / ota / 远端配置
	CORS = getStr("cors", "CORS", "")
	ACCEPT_DOMAINS = nil
	if CORS != "" {
		ACCEPT_DOMAINS = splitAndTrim(CORS, ",")
	}
	TRUSTED_PROXIES = getStr("trusted-proxies", "TRUSTED_PROXIES", "")
	GH_PROXY = getStr("gh-proxy", "GH_PROXY", "")
	OTA = getStr("ota", "OTA", "")
	REMOTE_CONFIG_URL = getStr("remote-config-url", "REMOTE_CONFIG_URL", "")
	// 托管地址：本服务对节点暴露的地址（如 http://10.0.0.5:8091）。留空则按管理请求的 Host 推断，
	// 反向代理 / 容器端口映射下要显式配置，否则节点拿到的地址连不上。
	HUB_BASE_URL = getStr(hubSettingBaseURL, "HUB_BASE_URL", "")

	// remote-ignore-config：JSON 数组
	REMOTE_IGNORE_CONFIG = nil
	if raw, ok := kv["remote-ignore-config"]; ok {
		var list []string
		if json.Unmarshal([]byte(raw), &list) == nil {
			REMOTE_IGNORE_CONFIG = list
		}
	}
	if e := os.Getenv("REMOTE_IGNORE_CONFIG"); e != "" {
		var list []string
		if err := json.Unmarshal([]byte(e), &list); err != nil {
			return fmt.Errorf("parse REMOTE_IGNORE_CONFIG: %w", err)
		}
		REMOTE_IGNORE_CONFIG = list
	}

	// 节点池与 key 表也可由环境变量注入（库里有节点时以库为准，initNodeDB 会覆盖）。
	if err := envJSON("API_BASE_URLS", &API_BASE_URLS); err != nil {
		return err
	}
	// 兼容老配置迁移：DB 里若存了 api-base-url 节点池，env 没给时用它。
	if !stackNonEmpty(API_BASE_URLS) {
		_ = kvNodePool(kv, "api-base-url", &API_BASE_URLS)
	}
	if err := envJSON("IP_LOCATION_APIS", &IP_LOCATION_APIS); err != nil {
		return err
	}
	if len(IP_LOCATION_APIS) == 0 {
		_ = kvNodePool(kv, "ip-location-api", &IP_LOCATION_APIS)
	}
	if err := envJSON("API_KEYS", &API_KEYS); err != nil {
		return err
	}
	if len(API_KEYS) == 0 {
		_ = kvNodePool(kv, "api-keys", &API_KEYS)
	}
	if err := envJSON("WS_KEYS", &WS_KEYS); err != nil {
		return err
	}
	if len(WS_KEYS) == 0 {
		_ = kvNodePool(kv, "ws-keys", &WS_KEYS)
	}

	// SMTP：库里存整个 JSON 对象，env 逐字段覆盖（SMTP_*）。
	SMTP_CONFIG = SMTPConfig{TLS: "none", Port: 587}
	if raw, ok := kv["smtp"]; ok {
		if err := json.Unmarshal([]byte(raw), &SMTP_CONFIG); err != nil {
			log.Printf("[settings] WARN invalid smtp config in db: %v", err)
		}
	}
	if v := os.Getenv("SMTP_ENABLED"); v != "" {
		SMTP_CONFIG.Enabled = strings.EqualFold(v, "true") || v == "1"
	}
	if v := os.Getenv("SMTP_HOST"); v != "" {
		SMTP_CONFIG.Host = v
	}
	if v := os.Getenv("SMTP_PORT"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("parse SMTP_PORT: %w", err)
		}
		SMTP_CONFIG.Port = n
	}
	if v := os.Getenv("SMTP_USER"); v != "" {
		SMTP_CONFIG.User = v
	}
	if v := os.Getenv("SMTP_PASSWORD"); v != "" {
		SMTP_CONFIG.Password = v
	}
	if v := os.Getenv("SMTP_FROM"); v != "" {
		SMTP_CONFIG.From = v
	}
	if v := os.Getenv("SMTP_TO"); v != "" {
		SMTP_CONFIG.To = v
	}
	if v := os.Getenv("SMTP_TLS"); v != "" {
		SMTP_CONFIG.TLS = v
	}

	// 远端配置：拉下来后覆盖内存全局变量（不落库，重启需重新拉取）。
	if err := applyRemoteToGlobals(); err != nil {
		log.Printf("[settings] WARN remote config: %v", err)
	}
	return nil
}

// hasDBSetting 判断 settings 表里某个 key 是否存在（向导判断 SMTP 是否已配置）。
func hasDBSetting(db *sql.DB, key string) bool {
	if db == nil {
		return false
	}
	var one int
	err := db.QueryRow(q(appDBDriver, `SELECT 1 FROM settings WHERE key = ?`), key).Scan(&one)
	return err == nil
}

// kvNodePool 从 settings 表读一个 JSON 值到 target（兼容老配置迁移的场景）。
func kvNodePool(kv map[string]string, key string, target interface{}) bool {
	raw, ok := kv[key]
	if !ok || raw == "" {
		return false
	}
	return json.Unmarshal([]byte(raw), target) == nil
}

// saveDBSetting 写一个配置项到 settings 表（值按 JSON 编码）。
func saveDBSetting(db *sql.DB, key string, value interface{}) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	stmt := q(appDBDriver, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)`)
	if appDBDriver == "mysql" {
		stmt += ` ON DUPLICATE KEY UPDATE value=VALUES(value), updated_at=VALUES(updated_at)`
	} else {
		stmt += ` ON CONFLICT (key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`
	}
	_, err = db.Exec(stmt, key, string(b), nowMillis())
	return err
}

// applyRemoteToGlobals 拉取远端配置后覆盖内存中的全局变量。
// 远端格式沿用 setting.json（含全字段）；只覆盖非基础项，端口与数据库连接不覆盖。
func applyRemoteToGlobals() error {
	if REMOTE_CONFIG_URL == "" {
		return nil
	}
	body, err := fetchRemoteConfig(REMOTE_CONFIG_URL)
	if err != nil {
		return err
	}
	var remote middlewareConfig
	if err := json.Unmarshal(body, &remote); err != nil {
		return err
	}
	ignored := func(key string) bool {
		for _, k := range REMOTE_IGNORE_CONFIG {
			if k == key {
				return true
			}
		}
		return false
	}
	if !ignored("http-timeout-seconds") && remote.HTTPTimeoutSeconds != 0 {
		HTTP_TIMEOUT = remote.HTTPTimeoutSeconds
	}
	if !ignored("rate-limit") && remote.RateLimit != nil {
		RATE_LIMIT = *remote.RateLimit
	}
	if !ignored("cors") && remote.Cors != "" {
		CORS = remote.Cors
		ACCEPT_DOMAINS = splitAndTrim(CORS, ",")
	}
	if !ignored("trusted-proxies") && remote.TrustedProxies != "" {
		TRUSTED_PROXIES = remote.TrustedProxies
	}
	if !ignored("gh-proxy") && remote.GhProxy != "" {
		GH_PROXY = remote.GhProxy
	}
	if !ignored("ota") && remote.Ota != "" {
		OTA = remote.Ota
	}
	// JWT 密钥、SMTP、数据库连接不随远端覆盖（凭据类）。
	log.Printf("[settings] remote config applied from %s", REMOTE_CONFIG_URL)
	return nil
}
