package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/coder/websocket"
	"github.com/gofiber/fiber/v3"
)

// ==================== 重启（收集中心下发，节点执行） ====================
//
// 与 OTA 的区别：不换二进制，只把当前进程重启一遍。用于「改完需重启的配置后让它生效」、
// 「卡住的节点来一下」，比走一次 OTA 轻得多（OTA 要下载、校验、替换文件）。
//
// 两个入口，语义与 config / ota 一致：
//   - WS：type=restart {requestId} → 先回 restart_result {requestId, ok, stage:"restarting"}，
//     再重启。重启必然断开连接，所以「最终结果」只能以节点重连注册为准。
//   - HTTP：POST /v1/restart（access-token 鉴权；未配置时同 /v1/ota 一样整个关闭）。
//
// 重启方式复用 ota.go 的 restartSelf：Unix 原地 exec（PID 不变），Windows 走优雅交接
// （先停机释放端口 → 拉起新进程 → 健康检查通过后老进程退出），失败时同样交给 supervisor。

// restartRequest 重启下发报文（WS restart 消息的 data 与 POST /v1/restart 的 body 同构）
type restartRequest struct {
	RequestID string `json:"requestId"`
	Reason    string `json:"reason,omitempty"` // 可选，仅用于日志
}

// restartExecutable 解析当前可执行文件路径（符号链接按真实文件处理，
// 否则 exec 的可能是软链本身，替换/重启行为与预期不一致）。
func restartExecutable() (string, error) {
	exePath, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exePath)
}

// wsHandleRestart 处理收集中心下发的重启指令（ws.go type=restart 调用）。
// 先同步回 ack 再重启：连接马上就会断，晚一步回包就发不出去了。
func wsHandleRestart(c *websocket.Conn, data []byte) {
	var req restartRequest
	_ = json.Unmarshal(data, &req)

	reply := func(ok bool, stage, errMsg string) {
		if c == nil {
			return
		}
		wsSend(c, wsMsg{Type: "restart_result", Data: wsRaw(map[string]any{
			"requestId": req.RequestID, "ok": ok, "stage": stage, "error": errMsg,
		})})
	}

	exePath, err := restartExecutable()
	if err != nil {
		reply(false, "accepted", "cannot locate executable: "+err.Error())
		return
	}

	reply(true, "restarting", "")
	slog.Info("[restart] admin requested restart via WS", "reason", req.Reason)
	go func() {
		time.Sleep(300 * time.Millisecond) // 留给 WS 把 restarting 帧写出去
		restartSelf(exePath)
	}()
}

// registerRestartRoute 注册 POST /v1/restart（收集中心 HTTP 回退通道）。
// 鉴权与 /v1/config、/v1/ota 一致：access-token 未配置时整个 HTTP 管理面关闭，
// 避免把「重启」这种可致服务中断的操作暴露在裸奔端口上。
func registerRestartRoute(r *fiber.App) {
	g := r.Group("/v1/restart")
	if ACCESS_TOKEN == "" {
		slog.Warn("restart HTTP API disabled: access-token not set, use WS channel instead")
		g.Post("", func(c fiber.Ctx) error {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{
				"error": "重启接口已关闭：节点未配置 access-token，请通过 WS 通道下发",
			})
		})
		return
	}
	g.Use(tokenCheck())
	g.Post("", func(c fiber.Ctx) error {
		var req restartRequest
		_ = c.Bind().JSON(&req)
		exePath, err := restartExecutable()
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
				"error": "cannot locate executable: " + err.Error(),
			})
		}
		slog.Info("[restart] admin requested restart via HTTP", "reason", req.Reason)
		go func() {
			time.Sleep(300 * time.Millisecond) // 让 202 先回到对端
			restartSelf(exePath)
		}()
		return c.Status(http.StatusAccepted).JSON(fiber.Map{"ok": true, "started": true})
	})
}
