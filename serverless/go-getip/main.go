// getip 返回访问者的真实出口 IP，纯文本回显，方便 curl。
//
// 套 CDN / 反代后，socket 的 RemoteAddr 是 CDN 回源地址，不是访问者 IP，
// 所以从 CDN/代理注入的头里取。getip 只是把 IP 回显给请求方自己看，伪造头
// 最多骗到调用方自己，没有鉴权后果，因此默认采信头、开箱即用适配公网 CDN 回源；
// 需要收紧时配置 TRUSTED_PROXIES，只认可信来源转发过来的头。
//
// 诊断增强：默认把每个请求的 RemoteAddr、Host、全部请求头及各候选 IP 头解析结果
// 以 JSON 行输出到 stdout（由 systemd/journald 收集）；GETIP_LOG=0 可关闭。
// ?debug=1 直接以 JSON 回显完整诊断信息，?format=json 仅回显 {"ip": "..."}。
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ipHeaders 按优先级排列。
// 关键：aaWAF/OpenResty 默认把 X-Real-IP 设为 $remote_addr（CDN/EdgeOne 回源节点 IP），
// 它排在前面就会返回节点 IP 而非访客 IP，所以 X-Real-IP 必须放最后兜底。
// 本场景 EdgeOne -> aaWAF，aaWAF 面板自定义的 WAF-X-Real-IP = $http_eo_connecting_ip
// 才是访客真实出口 IP；X-Aawaf-For / X-Forwarded-For 取最左合法段（原始客户端）。
var ipHeaders = []string{
	"WAF-X-Real-IP",
	"EO-Connecting-IP",
	"CF-Connecting-IP",
	"EO-Client-IP",
	"X-Aawaf-For",
	"X-Forwarded-For",
	"Forwarded",
	"X-Real-IP",
}

// diagHeaders 是诊断时额外解析的候选头（不改变 ipHeaders 优先级，仅用于观察）。
var diagHeaders = []string{
	"CF-Connecting-IP", "EO-Client-IP", "EO-Connecting-IP", "WAF-X-Real-IP",
	"X-Aawaf-IP", "X-Aawaf-For", "X-Real-IP", "X-Forwarded-For", "Forwarded",
	"X-Forwarded-Proto", "CDN-Loop", "EO-LOG-UUID", "True-Client-IP",
}

var trustedProxies = strings.TrimSpace(os.Getenv("TRUSTED_PROXIES"))
var logEnabled = strings.TrimSpace(os.Getenv("GETIP_LOG")) != "0"

var logMu sync.Mutex
var logFile *os.File

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	if p := strings.TrimSpace(os.Getenv("GETIP_LOG_FILE")); p != "" {
		if f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			logFile = f
			defer f.Close()
		}
	}
	http.HandleFunc("/", handler)
	if err := http.ListenAndServe(":"+port, nil); err != nil {
		panic(err)
	}
}

func handler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	ip := clientIP(r)
	headers := dumpHeaders(r)
	candidates := candidateIPs(r)
	logRequest(r, ip, candidates, headers)

	q := r.URL.Query()
	if q.Get("debug") == "1" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]any{
			"ip":          ip,
			"remote_addr": r.RemoteAddr,
			"host":        r.Host,
			"uri":         r.URL.RequestURI(),
			"candidates":  candidates,
			"headers":     headers,
		})
		return
	}
	// 默认纯文本方便 curl；?format=json 给需要结构化的调用方。
	if q.Get("format") == "json" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		json.NewEncoder(w).Encode(map[string]string{"ip": ip})
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(ip))
}

func logRequest(r *http.Request, ip string, candidates, headers map[string]string) {
	if !logEnabled {
		return
	}
	rec := map[string]any{
		"time":        time.Now().Format(time.RFC3339),
		"remote_addr": r.RemoteAddr,
		"host":        r.Host,
		"uri":         r.URL.RequestURI(),
		"ip":          ip,
		"candidates":  candidates,
		"headers":     headers,
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return
	}
	line := string(b) + "\n"
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Fprint(os.Stdout, line)
	if logFile != nil {
		fmt.Fprint(logFile, line)
	}
}

func dumpHeaders(r *http.Request) map[string]string {
	out := make(map[string]string)
	keys := make([]string, 0, len(r.Header))
	for k := range r.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out[k] = strings.Join(r.Header[k], ", ")
	}
	return out
}

// candidateIPs 逐个解析诊断候选头，得到各自第一个合法 IP（便于定位是哪个头错）。
func candidateIPs(r *http.Request) map[string]string {
	out := make(map[string]string)
	for _, key := range diagHeaders {
		value := strings.TrimSpace(r.Header.Get(key))
		if value == "" {
			continue
		}
		if key == "Forwarded" {
			value = forwardedFor(value)
		}
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if h, _, splitErr := net.SplitHostPort(part); splitErr == nil {
				part = h
			}
			part = strings.Trim(part, "[]\"")
			if ip := net.ParseIP(part); ip != nil {
				out[key] = ip.String()
				break
			}
		}
	}
	return out
}

// clientIP 取访问者真实 IP（不带端口）。
// 未配置 TRUSTED_PROXIES 时直接采信头；配置后仅当直连来源在名单内才采信，否则回落
// RemoteAddr。头按 ipHeaders 顺序取第一个合法 IP（可能带端口，先剥端口再校验）。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = strings.Trim(strings.TrimSpace(r.RemoteAddr), "[]")
	}
	if trustedProxies != "" {
		direct := net.ParseIP(host)
		if direct == nil || !trustedProxy(direct) {
			return host
		}
	}
	for _, key := range ipHeaders {
		value := strings.TrimSpace(r.Header.Get(key))
		if value == "" {
			continue
		}
		if key == "Forwarded" {
			value = forwardedFor(value)
		}
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			// X-Forwarded-For 可能带端口（IPv4 冒号、IPv6 []:port），先剥端口。
			if h, _, splitErr := net.SplitHostPort(part); splitErr == nil {
				part = h
			}
			part = strings.Trim(part, "[]\"")
			if ip := net.ParseIP(part); ip != nil {
				return ip.String()
			}
		}
	}
	return host
}

// forwardedFor 解析 RFC 7239 Forwarded 头，取第一个 for= 的值（支持引号包裹）。
func forwardedFor(value string) string {
	for _, part := range strings.Split(value, ";") {
		part = strings.TrimSpace(part)
		if len(part) >= 4 && strings.EqualFold(part[:4], "for=") {
			return strings.Trim(part[4:], "\"")
		}
	}
	return ""
}

// trustedProxy 判断直连来源是否为可信代理（TRUSTED_PROXIES，支持单 IP 与 CIDR）。
func trustedProxy(ip net.IP) bool {
	for _, entry := range strings.Split(trustedProxies, ",") {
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
