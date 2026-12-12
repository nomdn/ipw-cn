package main

// 节点列表接口：把本实例实际转发用的节点池，按前端 config/index.ts 的配置格式导出，
// 供前端运行时拉取节点列表（替代硬编码在 config 里的节点池）。
//
// 格式与前端保持一致：
//
//	{
//	  "APIBaseURL": {
//	    "IPv6":      [{ "label", "id", "url" }],
//	    "IPv4":      [{ "label", "id", "url" }],
//	    "DualStack": [{ "label", "id", "url" }]
//	  },
//	  "IPLocationAPI": [{ "label", "id", "url" }]
//	}
//
// 只输出 label / id / url 三字段（前端节点池配置就是这三项），
// 不输出 ws / api-keys / ws-keys 等中间件内部信息。
// 数据取自内存池 API_BASE_URLS / IP_LOCATION_APIS —— 即本实例当前真正在用的配置
// （setting.json / 环境变量 / 远端配置合并后的结果），不是写死的副本。

import (
	"github.com/gofiber/fiber/v3"
)

// nodeListItem 对齐前端节点池的单条 { label, id, url }
type nodeListItem struct {
	Label string `json:"label"`
	ID    string `json:"id"`
	URL   string `json:"url"`
}

// nodeListStacks 对齐前端 APIBaseURL 的三栈结构
type nodeListStacks struct {
	IPv6      []nodeListItem `json:"IPv6"`
	IPv4      []nodeListItem `json:"IPv4"`
	DualStack []nodeListItem `json:"DualStack"`
}

// nodeListConfig 整体结构对齐前端 config 的 { APIBaseURL, IPLocationAPI }
type nodeListConfig struct {
	APIBaseURL    nodeListStacks `json:"APIBaseURL"`
	IPLocationAPI []nodeListItem `json:"IPLocationAPI"`
}

// nodeListHandler GET /nodes —— 返回前端格式的节点池配置
func nodeListHandler(c fiber.Ctx) error {
	toItems := func(list []apiInfo) []nodeListItem {
		out := make([]nodeListItem, 0, len(list))
		for _, n := range list {
			out = append(out, nodeListItem{Label: n.Label, ID: n.ID, URL: n.URL})
		}
		return out
	}
	return c.JSON(nodeListConfig{
		APIBaseURL: nodeListStacks{
			IPv6:      toItems(API_BASE_URLS.IPv6),
			IPv4:      toItems(API_BASE_URLS.IPv4),
			DualStack: toItems(API_BASE_URLS.DualStack),
		},
		IPLocationAPI: toItems(IP_LOCATION_APIS),
	})
}
