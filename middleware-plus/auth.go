package main

// 管理后台登录：账号存 users 表（bcrypt 哈希），登录成功签发 HS256 JWT。
// JWT 用 golang-jwt/jwt/v5 实现，符合 RFC 7519，可被任何标准 JWT 库验证。
// 保护范围：/admin/* 管理接口（/admin/login 除外），/report 上报口不动。

import (
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// JWT 配置：env JWT_SECRET > setting.json jwt-secret；未配置时随机生成（重启后 token 失效）。
var (
	JWT_SECRET []byte
	JWT_TTL    time.Duration
)

const defaultJWTTTL = 24 * time.Hour

// initAuth 初始化 JWT 密钥与 TTL，并在 users 表为空时按 ADMIN_USER/ADMIN_PASSWORD 建种子账号。
func initAuth(db *sql.DB) {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = JWT_SECRET_CONFIGURED
	}
	if strings.TrimSpace(secret) == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			log.Fatalf("[auth] generate jwt secret: %v", err)
		}
		secret = base64.RawURLEncoding.EncodeToString(b)
		log.Printf("[auth] WARN jwt-secret not configured, generated a random one; tokens invalidate on restart")
	}
	JWT_SECRET = []byte(secret)

	JWT_TTL = defaultJWTTTL
	if raw := os.Getenv("JWT_TTL_HOURS"); raw != "" {
		var hours int
		if _, err := fmt.Sscanf(raw, "%d", &hours); err != nil || hours <= 0 {
			log.Printf("[auth] WARN invalid JWT_TTL_HOURS=%q, use default 24h", raw)
		} else {
			JWT_TTL = time.Duration(hours) * time.Hour
		}
	}

	// 种子账号：仅当 users 表为空且不是首次启动时创建。
	// 首次启动（没有 setting.json）要由前端向导引导建账号；且向导可能切换数据库，
	// 提前建的种子账号会留在旧库里，所以这里直接跳过。
	if CONFIG_MISSING {
		return
	}
	user := os.Getenv("ADMIN_USER")
	pass := os.Getenv("ADMIN_PASSWORD")
	if user == "" || pass == "" {
		return
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		log.Printf("[auth] count users failed: %v", err)
		return
	}
	if count > 0 {
		return
	}
	if err := createUser(db, user, pass); err != nil {
		log.Printf("[auth] seed admin failed: %v", err)
		return
	}
	log.Printf("[auth] seed admin created: %s", user)
}

// createUser 新增账号，密码 bcrypt 哈希后入库。
func createUser(db *sql.DB, username, password string) error {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return fmt.Errorf("username and password required")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	_, err = db.Exec(q(appDBDriver, `INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)`),
		username, string(hash), nowMillis())
	return err
}

// verifyUser 校验用户名密码，返回是否通过。
func verifyUser(db *sql.DB, username, password string) bool {
	var hash string
	err := db.QueryRow(q(appDBDriver, `SELECT password_hash FROM users WHERE username = ?`), username).Scan(&hash)
	if err != nil {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// jwtClaims 是 token 载荷：sub 用户名 + 标准 RegisteredClaims（iat/exp）。
type jwtClaims struct {
	Username string `json:"username"`
	jwt.RegisteredClaims
}

// signJWT 签发 HS256 token，有效期 JWT_TTL。
func signJWT(username string) (string, error) {
	now := time.Now()
	claims := jwtClaims{
		Username: username,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(JWT_TTL)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(JWT_SECRET)
}

// parseJWT 校验签名与过期时间，返回载荷。失败原因不对外暴露细节。
func parseJWT(token string) (jwtClaims, error) {
	var out jwtClaims
	parsed, err := jwt.ParseWithClaims(token, &out, func(t *jwt.Token) (interface{}, error) {
		if t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return JWT_SECRET, nil
	})
	if err != nil || !parsed.Valid {
		return out, fmt.Errorf("invalid token")
	}
	if out.Username == "" {
		return out, fmt.Errorf("invalid claims")
	}
	return out, nil
}

// loginHandler POST /admin/login —— 公开接口，校验账号密码后签发 token。
//
// /admin/login 故意不受 main.go 里的通用限流约束（避免仪表盘自身的刷新请求被误伤），
// 但这意味着裸的 bcrypt 比对之外没有任何针对"猜密码"的防护。这里加一个独立的失败计数/
// 锁定：同一 (来源 IP, 用户名) 组合连续失败达到上限后锁定一段时间，期间直接拒绝、不再碰
// bcrypt（bcrypt 本身的计算成本只能拖慢单次尝试，拖不住长时间的低速持续尝试）。
const (
	loginMaxFailures   = 5
	loginLockoutWindow = 15 * time.Minute
)

type loginAttempt struct {
	count       int
	lastFailure time.Time
	lockedUntil time.Time
}

var (
	loginAttemptsMu sync.Mutex
	loginAttempts   = map[string]*loginAttempt{}
)

func loginKey(c fiber.Ctx, username string) string {
	return c.IP() + "|" + strings.ToLower(strings.TrimSpace(username))
}

// checkLoginLocked 返回该 key 是否仍在锁定期内，以及剩余时长。
func checkLoginLocked(key string) (bool, time.Duration) {
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	a, ok := loginAttempts[key]
	if !ok || a.lockedUntil.IsZero() {
		return false, 0
	}
	remain := time.Until(a.lockedUntil)
	if remain <= 0 {
		delete(loginAttempts, key) // 锁定期已过，清空重新计数
		return false, 0
	}
	return true, remain
}

// recordLoginFailure 记一次失败：超过 loginLockoutWindow 没有新失败则重新起计（滑动窗口），
// 达到 loginMaxFailures 后锁定 loginLockoutWindow。
func recordLoginFailure(key string) {
	loginAttemptsMu.Lock()
	defer loginAttemptsMu.Unlock()
	now := time.Now()
	a, ok := loginAttempts[key]
	if !ok || now.Sub(a.lastFailure) > loginLockoutWindow {
		a = &loginAttempt{}
		loginAttempts[key] = a
	}
	a.count++
	a.lastFailure = now
	if a.count >= loginMaxFailures {
		a.lockedUntil = now.Add(loginLockoutWindow)
	}
	// 顺带清掉早已过期、且从未触发锁定的陈旧条目，避免 map 随乱试的用户名无限增长
	if len(loginAttempts) > 10000 {
		for k, v := range loginAttempts {
			if v.lockedUntil.IsZero() && now.Sub(v.lastFailure) > loginLockoutWindow {
				delete(loginAttempts, k)
			}
		}
	}
}

// clearLoginFailures 登录成功后清空该 key 的失败计数。
func clearLoginFailures(key string) {
	loginAttemptsMu.Lock()
	delete(loginAttempts, key)
	loginAttemptsMu.Unlock()
}

func loginHandler(c fiber.Ctx) error {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	key := loginKey(c, req.Username)
	if locked, remain := checkLoginLocked(key); locked {
		return c.Status(fiber.StatusTooManyRequests).JSON(fiber.Map{
			"error": fmt.Sprintf("too many failed login attempts, try again in %d seconds", int(remain.Seconds())+1),
		})
	}
	if !verifyUser(appDB, req.Username, req.Password) {
		recordLoginFailure(key)
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "invalid username or password"})
	}
	clearLoginFailures(key)
	token, err := signJWT(req.Username)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "sign token failed"})
	}
	return c.JSON(fiber.Map{
		"token":     token,
		"tokenType": "Bearer",
		"expiresIn": int64(JWT_TTL.Seconds()),
		"username":  req.Username,
	})
}

// jwtAuth 是 /admin/* 的鉴权中间件：只认 Authorization: Bearer <token>。
func jwtAuth(c fiber.Ctx) error {
	h := c.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	claims, err := parseJWT(strings.TrimPrefix(h, "Bearer "))
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "unauthorized"})
	}
	c.Locals("username", claims.Username)
	return c.Next()
}

// meHandler GET /admin/me —— 返回当前登录用户，前端用它确认 token 有效。
func meHandler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"username": c.Locals("username")})
}

// listUsersHandler GET /admin/users —— 账号列表（不含密码哈希）。
func listUsersHandler(c fiber.Ctx) error {
	rows, err := appDB.Query(`SELECT username, created_at FROM users ORDER BY username`)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	defer rows.Close()
	list := make([]fiber.Map, 0)
	for rows.Next() {
		var username string
		var created int64
		if err := rows.Scan(&username, &created); err != nil {
			return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
		}
		list = append(list, fiber.Map{"username": username, "createdAt": created})
	}
	return c.JSON(fiber.Map{"users": list})
}

// addUserHandler POST /admin/users —— 新增账号。
func addUserHandler(c fiber.Ctx) error {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.Unmarshal(c.Body(), &req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	if err := createUser(appDB, req.Username, req.Password); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"ok": true, "username": req.Username})
}

// deleteUserHandler DELETE /admin/users/:username —— 删除账号，禁止删掉当前登录的自己。
func deleteUserHandler(c fiber.Ctx) error {
	username := c.Params("username")
	if username == c.Locals("username") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "cannot delete yourself"})
	}
	res, err := appDB.Exec(q(appDBDriver, `DELETE FROM users WHERE username = ?`), username)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "user not found"})
	}
	return c.JSON(fiber.Map{"ok": true})
}
