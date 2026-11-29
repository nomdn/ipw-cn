package main

// ipw-boce 的上报收集：POST /report 收节点数据并落库。
// 查询接口（/api/v1/*）与个人 Token（/admin/me/token）暂不实现。
// 刻意不做 SLA 任务、分享状态页和定时调度。

import (
	"encoding/json"
	"log"
	"os"
	"time"

	"github.com/gofiber/fiber/v3"
)

var reportStore *Store

func initReport(store *Store) {
	reportStore = store
}

// 单次 /report 请求允许携带的最大条目数。节点按 report-interval-seconds 周期上报，
// 正常一个周期的 stats（按分钟 × 接口类型分桶）与 probes（拨测明细）都是小几十到小几百条；
// 这里给个远超正常用量但又不至于让一次请求无限撑大内存/数据库写入的上限。
// fiber 的默认 BodyLimit 只挡"体积"，挡不住"大量小字段的条目数"，两者互补。
const (
	maxReportStats  = 5000
	maxReportProbes = 5000
)

// reportHandler 接收节点上报。鉴权用 report-token，与节点侧配置一致。
func reportHandler(c fiber.Ctx) error {
	expect := os.Getenv("REPORT_TOKEN")
	if expect != "" {
		h := c.Get("Authorization")
		if h != "Bearer "+expect {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"statusCode": 401, "statusMessage": "invalid report token",
			})
		}
	}

	var payload ReportPayload
	if err := json.Unmarshal(c.Body(), &payload); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"statusCode": 400, "statusMessage": "invalid report body: " + err.Error(),
		})
	}
	if len(payload.Stats) > maxReportStats || len(payload.Probes) > maxReportProbes {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"statusCode": 400, "statusMessage": "report payload too large: too many stats/probes entries",
		})
	}

	// 丢弃未来太久的分钟桶（漂移容忍 1 小时），防止脏数据污染汇总。
	nowMinute := time.Now().UTC().Unix() / 60
	stats := payload.Stats[:0]
	for _, m := range payload.Stats {
		if m.Minute > nowMinute+60 {
			log.Printf("drop future stat from %s minute=%d", m.NodeID, m.Minute)
			continue
		}
		// 节点漏填 nodeId 时用 instance 兜底，避免数据挂到空节点下查不出来。
		if m.NodeID == "" {
			m.NodeID = payload.Instance
		}
		stats = append(stats, m)
	}
	payload.Stats = stats
	for i := range payload.Probes {
		if payload.Probes[i].NodeID == "" {
			payload.Probes[i].NodeID = payload.Instance
		}
	}

	reportStore.AddReport(payload)
	return c.JSON(fiber.Map{"ok": true, "stats": len(payload.Stats), "probes": len(payload.Probes)})
}
