package main

import (
	"net"
	"net/http"
	"strings"
)

// clientIP 取发起方的真实 IP（不带端口）。
//
// 节点常经 nginx / Cloudflare / 隧道反代接入，此时 r.RemoteAddr 是 127.0.0.1 或反代的内网地址，
// 直接展示会让控制台里所有待接入节点都显示成回环。所以：直连来源属于可信代理时，按
// CF-Connecting-IP → X-Real-IP → X-Forwarded-For（最左一段）取真实地址；否则用直连地址。
//
// 未配置 trusted-proxies 时默认信任回环与私网来源——常见部署是 nginx 与中间件同机、或 Docker 内网转发；
// 配置了就严格按列表判断，不再额外放开私网，避免中间件直接暴露在公网时被伪造头部。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.Trim(strings.TrimSpace(r.RemoteAddr), "[]")
	}
	direct := net.ParseIP(host)
	if direct == nil || !isTrustedProxy(direct) {
		return host
	}
	for _, key := range []string{"CF-Connecting-IP", "X-Real-IP"} {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get(key))); ip != nil {
			return ip.String()
		}
	}
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		for _, part := range strings.Split(xff, ",") {
			if ip := net.ParseIP(strings.TrimSpace(part)); ip != nil {
				return ip.String()
			}
		}
	}
	return host
}

// isTrustedProxy 判断直连来源是否为可信代理（trusted-proxies，支持单 IP 与 CIDR）。
func isTrustedProxy(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if strings.TrimSpace(TRUSTED_PROXIES) == "" {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	for _, entry := range strings.Split(TRUSTED_PROXIES, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			if _, block, err := net.ParseCIDR(entry); err == nil && block.Contains(ip) {
				return true
			}
			continue
		}
		if parsed := net.ParseIP(entry); parsed != nil && parsed.Equal(ip) {
			return true
		}
	}
	return false
}
