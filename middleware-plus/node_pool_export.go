package main

// 节点池配置导出：把控制台里登记的节点，转成 middleware-go setting.json 能直接用的片段。
//
// 为什么从内存池（API_BASE_URLS / IP_LOCATION_APIS / API_KEYS / WS_KEYS）而不是查库取数：
// 这四个全局量就是本实例实际转发用的数据，导出它等于「导出控制台当前真正在用的配置」，
// 不会因为库里有脏行、或 setting.json 模式没建库而对不上。
//
// 注意：api-keys / ws-keys 是明文凭据，接口必须挂在 JWT 之后，不放进任何公开读取口。

import (
	"encoding/json"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// poolExportNode 是粘到 middleware-go 节点池里的一条：
// 字段与 middleware-go 的 apiInfo 对齐（label / id / url / ws），
// url 为空（纯 WS 节点）时不写这个键，避免 setting.json 里出现一串空串。
type poolExportNode struct {
	Label string `json:"label"`
	ID    string `json:"id"`
	URL   string `json:"url,omitempty"`
	WS    bool   `json:"ws,omitempty"`
}

// poolExportStacks 对应 middleware-go 的 api-base-url 三栈结构。
type poolExportStacks struct {
	DualStack []poolExportNode `json:"DualStack"`
	IPv4      []poolExportNode `json:"IPv4"`
	IPv6      []poolExportNode `json:"IPv6"`
}

// nodePoolExport 是最终可粘贴的 JSON 结构，字段顺序即 middleware-go setting.json 的阅读顺序。
type nodePoolExport struct {
	APIBaseURL poolExportStacks  `json:"api-base-url"`
	IPLocation []poolExportNode  `json:"ip-location-api"`
	APIKeys    map[string]string `json:"api-keys"`
	WSKeys     map[string]string `json:"ws-keys"`
}

// poolExportSummary 给页面展示用（不含凭据本身，只说明有没有）。
type poolExportSummary struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Stack     string `json:"stack"`
	WS        bool   `json:"ws"`
	Location  bool   `json:"location"`
	HasAPIKey bool   `json:"hasApiKey"`
	HasWSKey  bool   `json:"hasWsKey"`
}

type nodePoolExportResp struct {
	JSON        string              `json:"json"`        // 已按 4 空格缩进，前端原样复制
	NodeCount   int                 `json:"nodeCount"`   // 导出的节点数（去重后）
	APIKeyCount int                 `json:"apiKeyCount"` // 其中带 api-key 的个数
	WSKeyCount  int                 `json:"wsKeyCount"`  // 其中带 ws-key 的个数
	Nodes       []poolExportSummary `json:"nodes"`
	Scope       string              `json:"scope"` // all / selected，仅用于页面文案
}

// adminNodePoolExportHandler GET /admin/node-pool/export?nodeIds=a,b
// 不带 nodeIds 时导出全部节点；带则只导出这些节点（页面按当前模式传）。
func adminNodePoolExportHandler(c fiber.Ctx) error {
	var only map[string]bool
	scope := "all"
	if raw := strings.TrimSpace(c.Query("nodeIds")); raw != "" {
		if ids := dedupeIDs(strings.Split(raw, ",")); len(ids) > 0 {
			only = make(map[string]bool, len(ids))
			for _, id := range ids {
				only[id] = true
			}
			scope = "selected"
		}
	}
	keep := func(id string) bool { return id != "" && (only == nil || only[id]) }

	// pick 过滤 + 转成导出结构；每条列表各自去重（同一个 id 只会出现在一个栈里）。
	pick := func(list []apiInfo, seen map[string]bool) []poolExportNode {
		out := make([]poolExportNode, 0, len(list))
		for _, n := range list {
			if !keep(n.ID) || seen[n.ID] {
				continue
			}
			seen[n.ID] = true
			label := n.Label
			if label == "" {
				label = n.ID
			}
			out = append(out, poolExportNode{Label: label, ID: n.ID, URL: n.URL, WS: bool(n.WS)})
		}
		return out
	}

	doc := nodePoolExport{
		APIBaseURL: poolExportStacks{
			DualStack: pick(API_BASE_URLS.DualStack, map[string]bool{}),
			IPv4:      pick(API_BASE_URLS.IPv4, map[string]bool{}),
			IPv6:      pick(API_BASE_URLS.IPv6, map[string]bool{}),
		},
		IPLocation: pick(IP_LOCATION_APIS, map[string]bool{}),
		APIKeys:    map[string]string{},
		WSKeys:     map[string]string{},
	}

	// 汇总与凭据：按三栈顺序遍历（归属地是叠加能力，不在这里重复计数）。
	summaries := make([]poolExportSummary, 0, 16)
	for _, group := range []struct {
		list  []apiInfo
		stack string
	}{
		{API_BASE_URLS.DualStack, "DualStack"},
		{API_BASE_URLS.IPv4, "IPv4"},
		{API_BASE_URLS.IPv6, "IPv6"},
	} {
		for _, n := range group.list {
			if !keep(n.ID) {
				continue
			}
			token, wsKey := lookupAPIKey(n.ID), lookupWSKey(n.ID)
			if token != "" {
				doc.APIKeys[n.ID] = token
			}
			if wsKey != "" {
				doc.WSKeys[n.ID] = wsKey
			}
			label := n.Label
			if label == "" {
				label = n.ID
			}
			summaries = append(summaries, poolExportSummary{
				ID: n.ID, Label: label, Stack: group.stack,
				WS: bool(n.WS), Location: inApiList(IP_LOCATION_APIS, n.ID),
				HasAPIKey: token != "", HasWSKey: wsKey != "",
			})
		}
	}

	by, err := json.MarshalIndent(doc, "", "    ")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(nodePoolExportResp{
		JSON:        string(by),
		NodeCount:   len(summaries),
		APIKeyCount: len(doc.APIKeys),
		WSKeyCount:  len(doc.WSKeys),
		Nodes:       summaries,
		Scope:       scope,
	})
}

// inApiList 判断节点是否在这条列表里（归属地列表用它标 location 能力）。
func inApiList(list []apiInfo, id string) bool { return findNode(list, id) != nil }
