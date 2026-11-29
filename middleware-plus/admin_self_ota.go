package main

// 控制台自更新：与后台定时 OTA 共用 ota.go 的下载/替换/重启链路，
// 区别是这里由管理员在设置页主动触发，且受 OTA 开关约束（未开启时拒绝）。

import (
	"log"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
)

// adminSelfOTAStatusHandler GET /admin/self-ota/status —— 查询当前版本与最新版本，不改动任何东西。
// 拉取 GitHub Release 失败时把错误返回给前端展示，不影响控制台其他功能。
func adminSelfOTAStatusHandler(c fiber.Ctx) error {
	v, err := otaStatus()
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{
			"error": "查询最新版本失败：" + err.Error(),
		})
	}
	return c.JSON(v)
}

// adminSelfOTAUpdateHandler POST /admin/self-ota/update —— 手动触发一次自更新。
// 受 OTA 开关约束（与后台定时检查同一开关），未开启时明确拒绝而不是静默无反应。
// 更新是异步的：接口先返回，goroutine 里下载替换并重启，避免进程重启把 HTTP 响应吞掉。
func adminSelfOTAUpdateHandler(c fiber.Ctx) error {
	if !otaEnabled() {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"error": "自更新未启用：请先在 setting.json 设置 ota=true（或环境变量 OTA=true）并重启控制台",
		})
	}
	if otaUpdating.Load() {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error": "已有一轮更新在进行中，请稍候",
		})
	}

	go func() {
		// 给 HTTP 响应留出写回客户端的时间；checkOTAUpdate 内部自己占有 otaUpdating。
		time.Sleep(500 * time.Millisecond)
		log.Printf("[ota] manual update triggered from console")
		checkOTAUpdate(GH_PROXY)
	}()

	return c.JSON(fiber.Map{"ok": true, "message": "已开始更新，控制台将短暂重启，请稍后刷新"})
}

// adminSelfOTAConfigHandler GET /admin/self-ota/config —— 返回开关与 GhProxy 等配置状态（不查外网，快）。
// 前端首屏先渲染这份状态，「检查更新」再走 status 接口拉远端。
func adminSelfOTAConfigHandler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"enabled":           otaEnabled(),
		"currentVersion":    strings.TrimSpace(VERSION),
		"ghProxyConfigured": strings.TrimSpace(GH_PROXY) != "",
	})
}
