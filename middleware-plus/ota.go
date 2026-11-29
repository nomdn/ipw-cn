package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// OTA 自更新：定期检查 GitHub Release，下载与当前平台匹配的新版二进制替换自身并重启。
// 默认关闭，需显式开启（环境变量 OTA 或 setting.json 的 ota）。
// 交接逻辑与后端 src/ota.go 保持一致：
// 预检 → 原子替换 → 优雅停机 → 拉起新进程 → 健康检查确认 → 老进程退出；失败回滚 .old。

const (
	otaReleaseAPI    = "https://api.github.com/repos/nomdn/ipw-cn/releases/latest"
	otaFirstDelay    = 5 * time.Minute // 启动后首次检查的延迟（错开启动高峰）
	otaCheckInterval = 6 * time.Hour   // 常规检查间隔
	otaMinSize       = 1 * 1024 * 1024 // 下载文件最小体积，防止拿到错误页/占位文件
)

var (
	otaMu       sync.Mutex
	otaLastRun  time.Time
	otaUpdating atomic.Bool // 有一次更新在进行中（含后台定时检查），防止控制台重复触发
)

type otaRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Size               int64  `json:"size"`
	} `json:"assets"`
}

// otaEnabled 判断是否启用 OTA（"true" / "1" / "yes" / "on" 视为开启）
func otaEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(OTA)) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}

// initOTA 在后台启动 OTA 检查循环，未启用时直接返回
func initOTA(ghproxy string) {
	if !otaEnabled() {
		return
	}
	log.Printf("[ota] enabled, current_version=%s check_interval=%s", VERSION, otaCheckInterval)

	go func() {
		// 首次延迟，避免启动瞬间与节点建连/数据库等启动任务抢资源
		time.Sleep(otaFirstDelay)
		for {
			checkOTAUpdate(ghproxy)
			jitter := time.Duration(rand.Int63n(int64(time.Hour)))
			time.Sleep(otaCheckInterval + jitter)
		}
	}()
}

// otaAssetNames 按优先级返回当前平台可能的发布资产名（与 build_and_release.yml 打包产物一致）。
// Release 里是压缩包（linux/darwin/freebsd 为 .tar.gz，windows 为 .zip），
// 包内才是裸二进制 + console/ + setting.json.example，所以这里匹配压缩包名。
func otaAssetNames() []string {
	ext := "tar.gz"
	if runtime.GOOS == "windows" {
		ext = "zip"
	}
	arch := runtime.GOARCH
	// GOARCH=arm 时无法在运行时区分 GOARM（armv7/armv6），依次尝试
	if runtime.GOOS == "linux" && arch == "arm" {
		return []string{
			"middleware-plus-linux-armv7." + ext,
			"middleware-plus-linux-armv6." + ext,
			"middleware-plus-linux-arm." + ext,
		}
	}
	return []string{fmt.Sprintf("middleware-plus-%s-%s.%s", runtime.GOOS, arch, ext)}
}

// otaBinaryName 返回压缩包内当前平台的裸二进制名（打包脚本里 bin 的命名）。
func otaBinaryName() string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("middleware-plus-%s-%s.exe", runtime.GOOS, runtime.GOARCH)
	}
	return fmt.Sprintf("middleware-plus-%s-%s", runtime.GOOS, runtime.GOARCH)
}

// compareVersion 比较版本号：latest > current 返回正数，相等返回 0，否则返回负数；
// 非数字段按字典序比较。latest 为空（无法获取远端版本）时返回 0，不做更新。
func compareVersion(latest, current string) int {
	if strings.TrimSpace(latest) == "" {
		return 0
	}
	trim := func(s string) string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "v")
		s = strings.TrimPrefix(s, "V")
		if i := strings.IndexAny(s, "-+"); i >= 0 { // 忽略预发布后缀
			s = s[:i]
		}
		return s
	}
	a := strings.Split(trim(latest), ".")
	b := strings.Split(trim(current), ".")
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		var xe, ye error
		if i < len(a) {
			x, xe = strconv.Atoi(a[i])
		}
		if i < len(b) {
			y, ye = strconv.Atoi(b[i])
		}
		switch {
		case xe == nil && ye == nil:
			if x != y {
				return x - y
			}
		case xe == nil: // 只有当前版本非数字
			return 1
		case ye == nil:
			return -1
		default: // 两段都非数字，按字典序
			if a[i] != b[i] {
				if a[i] > b[i] {
					return 1
				}
				return -1
			}
		}
	}
	return 0
}

// majorSame 判断 latest 与 current 的 major 段是否相同。
// 任一段无法解析（如本地构建 VERSION 为空）时返回 true（放行，不拦截更新）。
func majorSame(latest, current string) bool {
	parseMajor := func(s string) (int, bool) {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "v")
		s = strings.TrimPrefix(s, "V")
		if i := strings.IndexAny(s, "-+."); i >= 0 {
			s = s[:i]
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0, false
		}
		return n, true
	}
	lm, lok := parseMajor(latest)
	cm, cok := parseMajor(current)
	if !lok || !cok {
		return true
	}
	return lm == cm
}

// fetchLatestRelease 查询 GitHub 最新 Release 信息
func fetchLatestRelease() (*otaRelease, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, otaReleaseAPI, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "middleware-plus-ota")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var rel otaRelease
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return nil, err
	}
	if rel.TagName == "" {
		return nil, fmt.Errorf("empty tag_name")
	}
	return &rel, nil
}

// findAssetURL 在 Release 资产中查找当前平台的下载链接，同时返回资产大小用于完整性校验
func findAssetURL(rel *otaRelease) (string, string, int64) {
	for _, want := range otaAssetNames() {
		for _, a := range rel.Assets {
			if a.Name == want {
				return a.BrowserDownloadURL, a.Name, a.Size
			}
		}
	}
	return "", "", 0
}

// otaStatusView 控制台「自更新」卡片的状态视图。
type otaStatusView struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	HasUpdate      bool   `json:"hasUpdate"`
	MajorBlocked   bool   `json:"majorBlocked"`   // 跨大版本，自动更新会跳过，需人工升级
	AssetAvailable bool   `json:"assetAvailable"` // 当前平台在最新 Release 里有匹配资产
	Enabled        bool   `json:"enabled"`        // 是否允许定时自动检查（OTA 开关）
	Updating       bool   `json:"updating"`
	LastCheckMS    int64  `json:"lastCheckAt"` // 上次检查时间（unix 毫秒），0 表示还没查过
}

// otaStatus 只查询不改动：拉最新 Release 并对比当前版本，供控制台「检查更新」展示。
// 失败时返回错误由接口透传给前端展示，不写状态。
func otaStatus() (otaStatusView, error) {
	v := otaStatusView{
		CurrentVersion: VERSION,
		Enabled:        otaEnabled(),
		Updating:       otaUpdating.Load(),
	}
	otaMu.Lock()
	if !otaLastRun.IsZero() {
		v.LastCheckMS = otaLastRun.UnixMilli()
	}
	otaMu.Unlock()

	rel, err := fetchLatestRelease()
	if err != nil {
		return v, err
	}
	v.LatestVersion = rel.TagName
	v.HasUpdate = compareVersion(rel.TagName, VERSION) > 0
	v.MajorBlocked = !majorSame(rel.TagName, VERSION)
	v.AssetAvailable = func() bool {
		u, _, _ := findAssetURL(rel)
		return u != ""
	}()
	return v, nil
}

// checkOTAUpdate 执行一次检查：有新版本则下载替换并重启
func checkOTAUpdate(ghproxy string) {
	if !otaUpdating.CompareAndSwap(false, true) {
		return // 已有一轮更新在进行，避免并发替换同一二进制
	}
	defer otaUpdating.Store(false)

	otaMu.Lock()
	defer otaMu.Unlock()
	otaLastRun = time.Now()

	rel, err := fetchLatestRelease()
	if err != nil {
		log.Printf("[ota] WARN check failed: %v", err)
		return
	}

	if compareVersion(rel.TagName, VERSION) <= 0 {
		return
	}

	// major 版本变化（如 3.x → 4.x）通常含破坏性变更，不自动更新，需人工升级
	if !majorSame(rel.TagName, VERSION) {
		log.Printf("[ota] skipped: major version upgrade requires manual action (latest=%s current=%s)", rel.TagName, VERSION)
		return
	}

	assetURL, assetName, assetSize := findAssetURL(rel)
	if assetURL == "" {
		log.Printf("[ota] WARN no matching asset for this platform (goos=%s goarch=%s)", runtime.GOOS, runtime.GOARCH)
		return
	}

	log.Printf("[ota] new version found: tag=%s current=%s asset=%s", rel.TagName, VERSION, assetName)

	exePath, err := os.Executable()
	if err != nil {
		log.Printf("[ota] ERROR cannot locate executable: %v", err)
		return
	}
	exePath, err = filepath.EvalSymlinks(exePath)
	if err != nil {
		log.Printf("[ota] ERROR cannot resolve executable path: %v", err)
		return
	}

	// 下载到同目录（保证与目标同分区，rename 原子替换），
	// 临时文件使用远端资产名 + .tmp 后缀，避免与运行中的 exe 冲突
	archivePath := filepath.Join(filepath.Dir(exePath), assetName+".tmp")
	if err := downloadOTA(ghproxy+assetURL, archivePath, assetSize); err != nil {
		log.Printf("[ota] ERROR download failed: %v", err)
		os.Remove(archivePath)
		return
	}
	defer os.Remove(archivePath)

	// Release 资产是压缩包，从中解出裸二进制到同目录的临时文件。
	tmpPath := filepath.Join(filepath.Dir(exePath), otaBinaryName()+".new")
	if err := extractOTABinary(archivePath, tmpPath); err != nil {
		log.Printf("[ota] ERROR extract failed: %v", err)
		os.Remove(tmpPath)
		return
	}
	defer os.Remove(tmpPath)

	// 预检：停机前先试运行新二进制（-v 打印版本即退出），确认文件可执行、架构匹配。
	// 损坏/被杀毒隔离的文件若直到交接时才发现，子进程会秒退导致服务中断
	if err := preflightBinary(tmpPath); err != nil {
		log.Printf("[ota] ERROR preflight failed, keep current version: %v", err)
		return
	}

	if err := replaceBinary(tmpPath, exePath); err != nil {
		log.Printf("[ota] ERROR replace failed: %v", err)
		return
	}

	log.Printf("[ota] binary replaced, restarting (tag=%s)", rel.TagName)
	restartSelf(exePath)
}

// preflightBinary 试运行新二进制（-v 自检：打印版本后立即退出，不读配置不占端口），
// 确认文件可执行、架构匹配。10s 超时防损坏文件卡死。
func preflightBinary(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Stdout/Stderr 为 nil 时输出直接丢弃
	return exec.CommandContext(ctx, path, "-v").Run()
}

// downloadOTA 下载二进制到临时文件，并做体积校验（Release 声明的资产大小精确比对 + 最小体积兜底）。
// 注意：GitHub Release 未提供签名/哈希清单，无法做内容级认证，体积校验只能防截断与错装文件。
func downloadOTA(url, dst string, expectSize int64) error {
	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, resp.Body)
	closeErr := f.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(dst) // 残缺文件不留
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	fi, err := os.Stat(dst)
	if err != nil {
		return err
	}
	if fi.Size() < otaMinSize {
		os.Remove(dst)
		return fmt.Errorf("downloaded file too small: %d bytes", fi.Size())
	}
	if expectSize > 0 && fi.Size() != expectSize {
		os.Remove(dst)
		return fmt.Errorf("downloaded size mismatch: got %d, want %d", fi.Size(), expectSize)
	}
	return nil
}

// extractOTABinary 从 Release 压缩包里解出裸二进制写到 dst。
// 包内结构：middleware-plus-<os>-<arch>[.exe] + console/ + setting.json.example。
// 只取裸二进制一项，跳过目录与其它文件；按文件名精确匹配，天然避开路径穿越。
func extractOTABinary(archivePath, dst string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()

	want := otaBinaryName()
	if strings.HasSuffix(archivePath, ".zip") {
		return extractFromZip(f, want, dst)
	}
	return extractFromTarGz(f, want, dst)
}

// extractFromTarGz 从 .tar.gz 中提取指定名字的普通文件。
func extractFromTarGz(r io.Reader, want, dst string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		// tar 里的名字可能是 ./middleware-plus-linux-amd64，统一去掉 ./ 前缀
		name := strings.TrimPrefix(h.Name, "./")
		if h.Typeflag != tar.TypeReg || name != want {
			continue
		}
		return writeBinaryFromReader(tr, dst, h.Size)
	}
	return fmt.Errorf("binary %q not found in tar.gz", want)
}

// extractFromZip 从 .zip 中提取指定名字的普通文件。
func extractFromZip(r io.ReaderAt, want, dst string) error {
	size, err := r.(io.Seeker).Seek(0, io.SeekEnd)
	if err != nil {
		return err
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Name != want {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeBinaryFromReader(rc, dst, int64(f.UncompressedSize64))
		rc.Close()
		return err
	}
	return fmt.Errorf("binary %q not found in zip", want)
}

// writeBinaryFromReader 把压缩包条目写成目标文件，并核对解压后体积（防截断）。
func writeBinaryFromReader(r io.Reader, dst string, expectSize int64) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(out, r)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		os.Remove(dst)
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	}
	if n < otaMinSize {
		os.Remove(dst)
		return fmt.Errorf("extracted binary too small: %d bytes", n)
	}
	if expectSize > 0 && n != expectSize {
		os.Remove(dst)
		return fmt.Errorf("extracted size mismatch: got %d, want %d", n, expectSize)
	}
	return nil
}

// replaceBinary 用新二进制替换当前可执行文件：
// 1) 当前二进制改名为 .old（Windows 下运行中的 exe 不能删除，但可以重命名）
// 2) 新文件 rename 到原位置；失败则回滚
func replaceBinary(tmpPath, exePath string) error {
	oldPath := exePath + ".old"
	_ = os.Remove(oldPath)

	if err := os.Rename(exePath, oldPath); err != nil {
		return fmt.Errorf("backup current binary: %w", err)
	}
	if err := os.Rename(tmpPath, exePath); err != nil {
		_ = os.Rename(oldPath, exePath) // 回滚
		return fmt.Errorf("install new binary: %w", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(exePath, 0o755); err != nil {
			log.Printf("[ota] WARN chmod failed: %v", err)
		}
	}
	return nil
}

// restartSelf 用新二进制重启进程：
//   - Unix：syscall.Exec 原地替换进程镜像（PID 不变，systemd/Docker 无感；Go 的 socket 带
//     CLOEXEC，exec 瞬间旧监听关闭、新进程正常重绑）
//   - Windows：运行中的 exe 只能重命名不能替换，采用优雅交接：
//     1) 优雅停机：停止接收新请求并等待在途请求完成，端口释放
//     2) 拉起新进程：端口已空闲，子进程可正常绑定
//     3) 轮询子进程健康检查通过后老进程才退出；失败回滚 .old 恢复服务
func restartSelf(exePath string) {
	if runtime.GOOS == "windows" {
		gracefulShutdown()

		cmd := exec.Command(exePath, os.Args[1:]...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Env = os.Environ()
		if err := cmd.Start(); err != nil {
			log.Printf("[ota] ERROR restart failed, waiting for supervisor: %v", err)
			os.Exit(1)
		}

		if waitChildReady(cmd, 10*time.Minute) {
			log.Printf("[ota] new process ready, old process exiting (new_pid=%d)", cmd.Process.Pid)
			os.Exit(0)
		}
		log.Printf("[ota] ERROR new process not ready (exited or timed out), rolling back (new_pid=%d)", cmd.Process.Pid)

		// 回滚：新版本起不来，用 .old 备份恢复服务，而不是陪它一起下线
		if rollbackToOld(exePath) {
			log.Printf("[ota] WARN rolled back to previous version, old process exiting")
			os.Exit(0)
		}
		os.Exit(1)
	}

	if err := syscall.Exec(exePath, os.Args, os.Environ()); err != nil {
		log.Printf("[ota] ERROR exec failed, wait for supervisor to restart: %v", err)
		os.Exit(1)
	}
}

// gracefulShutdown 优雅停止 HTTP 服务：停止接收新请求，等待在途请求完成（上限 30s）。
// 供 Windows OTA 在拉起新进程前调用，确保监听端口先释放、子进程能正常绑定。
func gracefulShutdown() {
	if fiberApp == nil {
		return
	}
	otaShutdownStarted.Store(true)
	log.Printf("[ota] graceful shutdown started, waiting for in-flight requests")
	if err := fiberApp.ShutdownWithTimeout(30 * time.Second); err != nil {
		log.Printf("[ota] WARN graceful shutdown: %v", err)
	}
}

// waitChildReady 轮询新进程的健康检查接口（GET /），确认其完成端口绑定并对外服务。
// 返回 true = 就绪；false = 子进程启动期间退出（立即判定失败）或超时未就绪。
// 判定失败的依据是"子进程退出"（进程死了立即返回），而不是固定超时——
// 10 分钟兜底只为覆盖慢启动场景。
func waitChildReady(cmd *exec.Cmd, timeout time.Duration) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	url := "http://127.0.0.1:" + PORT + "/"
	deadline := time.Now().Add(timeout)

	// 监听子进程退出：起不来直接失败，不用干等超时
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	for {
		if resp, err := client.Get(url); err == nil {
			resp.Body.Close()
			return true
		}
		select {
		case <-exited:
			return false
		case <-time.After(300 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// rollbackToOld 用 .old 备份恢复服务：新版本起不来时，把旧二进制换回原位并重新拉起。
// 返回 true 表示旧版本已就绪。恢复失败时尽力把新二进制挪回原位后返回 false。
func rollbackToOld(exePath string) bool {
	oldPath := exePath + ".old"
	if _, err := os.Stat(oldPath); err != nil {
		log.Printf("[ota] ERROR rollback skipped: no .old backup: %v", err)
		return false
	}
	failed := exePath + ".failed"
	_ = os.Remove(failed)
	if err := os.Rename(exePath, failed); err != nil {
		log.Printf("[ota] ERROR rollback: cannot move failed binary: %v", err)
		return false
	}
	if err := os.Rename(oldPath, exePath); err != nil {
		log.Printf("[ota] ERROR rollback: cannot restore old binary: %v", err)
		_ = os.Rename(failed, exePath) // 尽力恢复现场
		return false
	}
	cmd := exec.Command(exePath, os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Start(); err != nil {
		log.Printf("[ota] ERROR rollback: cannot start old binary: %v", err)
		return false
	}
	if waitChildReady(cmd, 10*time.Minute) {
		log.Printf("[ota] WARN rollback serving traffic on previous version (pid=%d)", cmd.Process.Pid)
		return true
	}
	log.Printf("[ota] ERROR rollback: old binary also failed to become ready")
	return false
}
