// zoekt-ui: 代码搜索前端 + MCP 状态监控面板。
//
// 职责:
//   - 提供现代化 Web UI（嵌入的静态单页应用，替代 Zoekt 自带 Bootstrap 3 界面）
//   - 反向代理 zoekt webserver 的 /api/*（浏览器同源访问，无 CORS 问题）
//   - /status 聚合 zoekt 与 zoekt-mcp 的健康状态、仓库统计、MCP 工具调用指标
//
// 环境变量:
//   - ZOEKT_URL   zoekt webserver 地址（默认 http://localhost:6070）
//   - MCP_URL     zoekt-mcp HTTP 地址（默认 http://localhost:6080）
//   - UI_ADDR     监听地址（默认 :6090）
package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFiles embed.FS

var (
	zoektURL = "http://localhost:6070"
	mcpURL   = "http://localhost:6080"
	graphURL = "http://localhost:6110"
	client   = &http.Client{Timeout: 8 * time.Second}
)

// gpRoot 是数据根目录（repos/ 与 data/zoekt-index/ 所在处）。
// 原生部署默认当前工作目录；容器部署通过 GP_ROOT=/gp + 卷映射使用宿主机目录。
var gpRoot = "."

// indexMode 索引执行方式:
//   - auto（默认）: PATH 中有 zoekt-git-index（容器镜像自带）→ 直接执行；否则 docker run 索引镜像
//   - direct / docker: 强制指定
var indexMode = "auto"

func replyJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ---------------------------------------------------------------------------
// zoekt 仓库统计（带缓存，60s 刷新一次）
// ---------------------------------------------------------------------------

type zoektRepoEntry struct {
	Repository struct {
		Name             string `json:"Name"`
		LatestCommitDate string `json:"LatestCommitDate"`
	} `json:"Repository"`
	Stats struct {
		Documents     int   `json:"Documents"`
		ContentBytes  int64 `json:"ContentBytes"`
		NewLinesCount int64 `json:"NewLinesCount"`
	} `json:"Stats"`
}

type zoektRepoList struct {
	List struct {
		Repos []zoektRepoEntry `json:"Repos"`
	} `json:"List"`
}

var (
	statsMu    sync.Mutex
	statsCache *repoSummary
	statsTime  time.Time
)

type repoSummary struct {
	RepoCount    int     `json:"repo_count"`
	Documents    int     `json:"documents"`
	ContentMB    float64 `json:"content_mb"`
	NewLines     int64   `json:"new_lines"`
	LastRefresh  string  `json:"last_refresh"`
}

func fetchRepoSummary() *repoSummary {
	statsMu.Lock()
	if statsCache != nil && time.Since(statsTime) < 60*time.Second {
		defer statsMu.Unlock()
		return statsCache
	}
	statsMu.Unlock()

	body := `{"q":"repo:.*"}`
	resp, err := client.Post(zoektURL+"/api/list", "application/json", strings.NewReader(body))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	var list zoektRepoList
	if json.Unmarshal(data, &list) != nil {
		return nil
	}

	sum := &repoSummary{LastRefresh: time.Now().Format("15:04:05")}
	for _, r := range list.List.Repos {
		sum.RepoCount++
		sum.Documents += r.Stats.Documents
		sum.ContentMB += float64(r.Stats.ContentBytes) / (1024 * 1024)
		sum.NewLines += r.Stats.NewLinesCount
	}

	statsMu.Lock()
	statsCache = sum
	statsTime = time.Now()
	statsMu.Unlock()
	return sum
}

// ---------------------------------------------------------------------------
// /status 聚合端点
// ---------------------------------------------------------------------------

type mcpToolStats struct {
	Calls       int64     `json:"calls"`
	Errors      int64     `json:"errors"`
	LastCall    time.Time `json:"last_call"`
	LastLatency int64     `json:"last_latency_ms"`
}

type mcpMetrics struct {
	Server        string                  `json:"server"`
	Version       string                  `json:"version"`
	Transport     string                  `json:"transport"`
	UptimeSeconds int                     `json:"uptime_seconds"`
	StartTime     string                  `json:"start_time"`
	Tools         map[string]mcpToolStats `json:"tools"`
}

type statusResponse struct {
	GeneratedAt string `json:"generated_at"`

	Zoekt struct {
		OK         bool          `json:"ok"`
		LatencyMs  int64         `json:"latency_ms"`
		Error      string        `json:"error,omitempty"`
		RepoStats  *repoSummary  `json:"repo_stats,omitempty"`
	} `json:"zoekt"`

	MCP struct {
		OK         bool          `json:"ok"`
		LatencyMs  int64         `json:"latency_ms"`
		Error      string        `json:"error,omitempty"`
		Metrics    *mcpMetrics   `json:"metrics,omitempty"`
	} `json:"mcp"`

	Graph struct {
		OK        bool          `json:"ok"`
		LatencyMs int64         `json:"latency_ms"`
		Error     string        `json:"error,omitempty"`
		Stats     *graphStats   `json:"stats,omitempty"`
	} `json:"graph"`
}

type graphStats struct {
	Symbols      int64            `json:"symbols"`
	Calls        int64            `json:"calls"`
	Imports      int64            `json:"imports"`
	Repos        int64            `json:"repos"`
	SymbolsByLang map[string]int64 `json:"symbols_by_lang"`
}

func probeZoekt() statusResponse {
	var s statusResponse
	start := time.Now()
	resp, err := client.Get(zoektURL + "/healthz")
	s.Zoekt.LatencyMs = time.Since(start).Milliseconds()
	if err != nil || resp == nil || resp.StatusCode != 200 {
		if err != nil {
			s.Zoekt.Error = err.Error()
		} else {
			s.Zoekt.Error = fmt.Sprintf("healthz returned %d", resp.StatusCode)
		}
		return s
	}
	resp.Body.Close()
	s.Zoekt.OK = true
	s.Zoekt.RepoStats = fetchRepoSummary()
	return s
}

func probeMCP() statusResponse {
	var s statusResponse
	start := time.Now()
	resp, err := client.Get(mcpURL + "/metrics")
	s.MCP.LatencyMs = time.Since(start).Milliseconds()
	if err != nil || resp == nil || resp.StatusCode != 200 {
		if err != nil {
			s.MCP.Error = err.Error()
		} else {
			s.MCP.Error = fmt.Sprintf("/metrics returned %d", resp.StatusCode)
		}
		return s
	}
	defer resp.Body.Close()
	var m mcpMetrics
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		s.MCP.Error = "invalid metrics: " + err.Error()
		return s
	}
	s.MCP.OK = true
	s.MCP.Metrics = &m
	return s
}

func probeGraph() statusResponse {
	var s statusResponse
	start := time.Now()
	resp, err := client.Get(graphURL + "/graph/api/stats")
	s.Graph.LatencyMs = time.Since(start).Milliseconds()
	if err != nil || resp == nil || resp.StatusCode != 200 {
		if err != nil {
			s.Graph.Error = err.Error()
		} else {
			s.Graph.Error = fmt.Sprintf("stats returned %d", resp.StatusCode)
		}
		return s
	}
	defer resp.Body.Close()
	var st graphStats
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		s.Graph.Error = "invalid stats: " + err.Error()
		return s
	}
	s.Graph.OK = true
	s.Graph.Stats = &st
	return s
}

func statusHandler(w http.ResponseWriter, r *http.Request) {
	out := statusResponse{GeneratedAt: time.Now().Format("15:04:05")}
	zc := make(chan statusResponse, 1)
	mc := make(chan statusResponse, 1)
	gc := make(chan statusResponse, 1)
	go func() { zc <- probeZoekt() }()
	go func() { mc <- probeMCP() }()
	go func() { gc <- probeGraph() }()
	zs, ms, gs := <-zc, <-mc, <-gc

	out.Zoekt = zs.Zoekt
	out.MCP = ms.MCP
	out.Graph = gs.Graph

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// ---------------------------------------------------------------------------
// 管理认证：上传 / 删除 / 建索引 需要登录（管理页密码）
//   密码来源: MANAGE_TOKEN 环境变量 > data/manage_token 文件（首次自动生成，权限 0600）
//   登录后签发 HMAC-SHA256 过期时间戳 cookie（30 天），无需存储会话
// ---------------------------------------------------------------------------

const manageCookie = "gp_manage"

var (
	tokenMu    sync.Mutex
	tokenValue string
)

func manageToken() string {
	tokenMu.Lock()
	defer tokenMu.Unlock()
	if tokenValue != "" {
		return tokenValue
	}
	if v := strings.TrimSpace(os.Getenv("MANAGE_TOKEN")); v != "" {
		tokenValue = v
		return v
	}
	path := filepath.Join(gpRoot, "data", "manage_token")
	if b, err := os.ReadFile(path); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			tokenValue = v
			return v
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		log.Fatal("生成管理密码失败: ", err)
	}
	v := hex.EncodeToString(raw[:])
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		if err := os.WriteFile(path, []byte(v+"\n"), 0o600); err != nil {
			log.Fatalf("写入管理密码文件 %s 失败: %v", path, err)
		}
	}
	log.Printf("[manage] 已生成管理密码: %s（保存在 %s，可用 MANAGE_TOKEN 环境变量覆盖；容器部署可用 docker logs 查看）", v, path)
	tokenValue = v
	return v
}

func signManage(exp time.Time) string {
	msg := strconv.FormatInt(exp.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(manageToken()))
	mac.Write([]byte(msg))
	return msg + "." + hex.EncodeToString(mac.Sum(nil))
}

func manageAuthed(r *http.Request) bool {
	c, err := r.Cookie(manageCookie)
	if err != nil || c.Value == "" {
		return false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	mac := hmac.New(sha256.New, []byte(manageToken()))
	mac.Write([]byte(parts[0]))
	expected := mac.Sum(nil)
	got, err := hex.DecodeString(parts[1])
	if err != nil {
		return false
	}
	return hmac.Equal(expected, got)
}

// requireManage 包裹写操作端点：未登录返回 401
func requireManage(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !manageAuthed(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "未登录或登录已过期"})
			return
		}
		next(w, r)
	}
}

func manageStatusHandler(w http.ResponseWriter, r *http.Request) {
	replyJSON(w, map[string]any{"logged_in": manageAuthed(r)})
}

func manageLoginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		replyJSON(w, map[string]any{"error": "请求格式错误"})
		return
	}
	tok := manageToken()
	if subtle.ConstantTimeCompare([]byte(body.Password), []byte(tok)) != 1 {
		time.Sleep(300 * time.Millisecond) // 拖慢暴力尝试
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "密码错误"})
		return
	}
	exp := time.Now().Add(30 * 24 * time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name: manageCookie, Value: signManage(exp), Path: "/",
		Expires: exp, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
	log.Printf("[manage] 登录成功 %s", r.RemoteAddr)
	replyJSON(w, map[string]any{"ok": true})
}

func manageLogoutHandler(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: manageCookie, Value: "", Path: "/", MaxAge: -1})
	replyJSON(w, map[string]any{"ok": true})
}

// ---------------------------------------------------------------------------
// 零散上传：接收项目压缩包（.zip/.tar.gz/.tgz，一次最多 10 个），解压到 repos/
// ---------------------------------------------------------------------------

const maxUploadFiles = 10

type pendingRepo struct {
	Name   string `json:"name"`
	HasGit bool   `json:"has_git"`
	SizeMB int64  `json:"size_mb"`
}

func uploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<30) // 单次上传总量上限 4GB
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		replyJSON(w, map[string]any{"error": "解析表单失败: " + err.Error()})
		return
	}
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		replyJSON(w, map[string]any{"error": "未选择文件"})
		return
	}
	if len(files) > maxUploadFiles {
		replyJSON(w, map[string]any{"error": fmt.Sprintf("一次最多上传 %d 个文件", maxUploadFiles)})
		return
	}

	reposDir := filepath.Join(gpRoot, "repos")
	if err := os.MkdirAll(reposDir, 0o755); err != nil {
		replyJSON(w, map[string]any{"error": "repos 目录不可用: " + err.Error()})
		return
	}
	// 临时目录放在数据盘内（与 repos/ 同文件系统，rename 不会跨设备失败）
	tmpRoot := filepath.Join(gpRoot, ".upload-tmp")
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		replyJSON(w, map[string]any{"error": "创建临时目录失败: " + err.Error()})
		return
	}
	tmpBase, err := os.MkdirTemp(tmpRoot, "u-")
	if err != nil {
		replyJSON(w, map[string]any{"error": "创建临时目录失败: " + err.Error()})
		return
	}
	defer os.RemoveAll(tmpBase)

	var added, skipped, failed []string
	for _, fh := range files {
		name, err := saveAndExtract(fh, tmpBase, reposDir)
		switch {
		case err != nil:
			failed = append(failed, fh.Filename+": "+err.Error())
		case name == "":
			skipped = append(skipped, fh.Filename)
		default:
			added = append(added, name)
		}
	}
	log.Printf("[upload] added=%d skipped=%d failed=%d", len(added), len(skipped), len(failed))
	replyJSON(w, map[string]any{"added": added, "skipped": skipped, "failed": failed})
}

// saveAndExtract 保存并解压一个压缩包，返回落地的 repo 目录名；已存在时返回 ("", nil)
func saveAndExtract(fh *multipart.FileHeader, tmpBase, reposDir string) (string, error) {
	src, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()

	workDir, err := os.MkdirTemp(tmpBase, "x-")
	if err != nil {
		return "", err
	}
	lower := strings.ToLower(fh.Filename)
	base := filepath.Base(fh.Filename)

	var archivePath, repoName string
	switch {
	case strings.HasSuffix(lower, ".zip"):
		archivePath = filepath.Join(workDir, "src.zip")
		repoName = base[:len(base)-len(".zip")]
	case strings.HasSuffix(lower, ".tar.gz"):
		archivePath = filepath.Join(workDir, "src.tar.gz")
		repoName = base[:len(base)-len(".tar.gz")]
	case strings.HasSuffix(lower, ".tgz"):
		archivePath = filepath.Join(workDir, "src.tgz")
		repoName = base[:len(base)-len(".tgz")]
	default:
		return "", fmt.Errorf("不支持的格式（支持 .zip / .tar.gz / .tgz）")
	}

	// 流式落盘
	dst, err := os.Create(archivePath)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return "", err
	}
	dst.Close()

	// 解压到 extracted/（纯 Go 实现，不依赖系统 unzip/tar 命令）
	exDir := filepath.Join(workDir, "extracted")
	if err := os.MkdirAll(exDir, 0o755); err != nil {
		return "", err
	}
	if err := extractArchive(archivePath, exDir); err != nil {
		return "", fmt.Errorf("解压失败: %v", err)
	}

	// 判断顶层结构：单个顶层目录 → 用目录名；散内容 → 用压缩包名
	entries, err := os.ReadDir(exDir)
	if err != nil || len(entries) == 0 {
		return "", fmt.Errorf("压缩包为空或无法读取")
	}
	var topDirs []string
	for _, e := range entries {
		if e.IsDir() {
			topDirs = append(topDirs, e.Name())
		}
	}
	srcDir := exDir
	if len(topDirs) == 1 && len(entries) == 1 {
		repoName = topDirs[0]
		srcDir = filepath.Join(exDir, topDirs[0])
	}
	repoName = sanitizeRepoName(repoName)
	if repoName == "" {
		return "", fmt.Errorf("无法确定项目名")
	}

	dest := filepath.Join(reposDir, repoName)
	if _, err := os.Stat(dest); err == nil {
		return "", nil // 已存在 → 跳过（不覆盖已有项目）
	}
	if err := moveDir(srcDir, dest); err != nil {
		return "", fmt.Errorf("落地失败: %w", err)
	}
	return repoName, nil
}

// moveDir 优先 rename（同文件系统零拷贝）；跨设备失败时（容器内 repos 是独立挂载点）
// 回退为递归复制
func moveDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	return copyDir(src, dst)
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return nil // 符号链接等非普通文件跳过
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		return copyToFile(in, target, fi.Mode().Perm())
	})
}

// extractArchive 按扩展名分流：.zip → zip，.tar.gz/.tgz → tar+gzip
func extractArchive(archivePath, dest string) error {
	if strings.HasSuffix(archivePath, ".zip") {
		return extractZip(archivePath, dest)
	}
	return extractTarGz(archivePath, dest)
}

// safeJoin 防路径穿越（zip-slip）：解压目标必须落在 dest 目录内
func safeJoin(dest, name string) (string, error) {
	target := filepath.Join(dest, name)
	base := filepath.Clean(dest)
	if target != base && !strings.HasPrefix(target, base+string(os.PathSeparator)) {
		return "", fmt.Errorf("压缩包内含非法路径 %q", name)
	}
	return target, nil
}

func extractZip(src, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()
	for _, f := range r.File {
		// 规范化分隔符：部分打包工具（如 PowerShell 5.1 Compress-Archive）写反斜杠路径，
		// 目录条目也不带规范的 "/" 后缀，需统一后才能判断类型
		name := strings.ReplaceAll(f.Name, "\\", "/")
		target, err := safeJoin(dest, name)
		if err != nil {
			return err
		}
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = copyToFile(rc, target, f.Mode().Perm())
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func extractTarGz(src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safeJoin(dest, hdr.Name)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, os.FileMode(hdr.Mode).Perm()); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := copyToFile(tr, target, os.FileMode(hdr.Mode).Perm()); err != nil {
				return err
			}
		}
	}
}

func copyToFile(r io.Reader, target string, perm os.FileMode) error {
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// sanitizeRepoName 规范化 repo 目录名（与 owner__repo 风格兼容）
func sanitizeRepoName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return strings.Trim(b.String(), "._-")
}

func truncStr(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// ---------------------------------------------------------------------------
// 仓库清单 / 项目删除：管理页的项目管理数据源
// ---------------------------------------------------------------------------

type repoEntry struct {
	Name    string `json:"name"`
	HasGit  bool   `json:"has_git"`
	Indexed bool   `json:"indexed"`
	SizeMB  int64  `json:"size_mb"` // 仅未索引项目计算体积（已索引项目全量扫描太慢）
}

// listRepoEntries 返回 repos/ 下全部项目及索引状态
func listRepoEntries() []repoEntry {
	reposDir := filepath.Join(gpRoot, "repos")
	indexDir := filepath.Join(gpRoot, "data", "zoekt-index")
	entries, err := os.ReadDir(reposDir)
	if err != nil {
		return nil
	}
	var list []repoEntry
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		name := e.Name()
		shards, _ := filepath.Glob(filepath.Join(indexDir, name+"_v*.zoekt"))
		indexed := len(shards) > 0
		hasGit := false
		if fi, err := os.Stat(filepath.Join(reposDir, name, ".git")); err == nil && fi.IsDir() {
			hasGit = true
		}
		var size int64
		if !indexed {
			filepath.WalkDir(filepath.Join(reposDir, name), func(_ string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if fi, err := d.Info(); err == nil {
						size += fi.Size()
					}
				}
				return nil
			})
		}
		list = append(list, repoEntry{Name: name, HasGit: hasGit, Indexed: indexed, SizeMB: size / (1024 * 1024)})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func reposListHandler(w http.ResponseWriter, r *http.Request) {
	replyJSON(w, map[string]any{"repos": listRepoEntries()})
}

// projectDeleteHandler 删除项目：移除 repos/<name> 源码目录与全部索引分片（不可恢复）
func projectDeleteHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		replyJSON(w, map[string]any{"error": "请求格式错误"})
		return
	}
	raw := strings.TrimSpace(body.Name)
	name := sanitizeRepoName(raw)
	if name == "" || name != raw || strings.ContainsAny(raw, `/\`) {
		replyJSON(w, map[string]any{"error": "非法项目名"})
		return
	}
	repoDir := filepath.Join(gpRoot, "repos", name)
	if fi, err := os.Stat(repoDir); err != nil || !fi.IsDir() {
		replyJSON(w, map[string]any{"error": "项目不存在: " + name})
		return
	}
	if buildState["running"] == true {
		replyJSON(w, map[string]any{"error": "索引构建进行中，请等待完成后再删除"})
		return
	}
	if err := os.RemoveAll(repoDir); err != nil {
		replyJSON(w, map[string]any{"error": "删除源码目录失败: " + err.Error()})
		return
	}
	shards, _ := filepath.Glob(filepath.Join(gpRoot, "data", "zoekt-index", name+"_v*.zoekt"))
	for _, s := range shards {
		if err := os.Remove(s); err != nil {
			replyJSON(w, map[string]any{"error": "删除索引分片失败: " + err.Error()})
			return
		}
	}
	log.Printf("[delete] %s（源码目录 + %d 个索引分片）", name, len(shards))
	replyJSON(w, map[string]any{"ok": true, "name": name, "shards_removed": len(shards)})
}

// ---------------------------------------------------------------------------
// 图谱按仓库增量重建（管理页触发，单飞后台执行，状态轮询）
// ---------------------------------------------------------------------------

var (
	graphRebuildMu    sync.Mutex
	graphRebuildState = map[string]any{"running": false, "repo": "", "error": "",
		"log_tail": []string{}, "started_at": "", "finished_at": ""}
)

// graphBin 定位 zoekt-graph 二进制：GRAPH_BIN 环境变量 > 数据根内 > PATH（ui 镜像内置）
func graphBin() string {
	if v := os.Getenv("GRAPH_BIN"); v != "" {
		return v
	}
	p := filepath.Join(gpRoot, "services", "zoekt-graph", "zoekt-graph")
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
		return p
	}
	if found, err := exec.LookPath("zoekt-graph"); err == nil {
		return found
	}
	return ""
}

func graphRebuildHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		replyJSON(w, map[string]any{"error": "请求格式错误"})
		return
	}
	raw := strings.TrimSpace(body.Name)
	name := sanitizeRepoName(raw)
	if name == "" || name != raw || strings.ContainsAny(raw, `/\`) {
		replyJSON(w, map[string]any{"error": "非法项目名"})
		return
	}
	if fi, err := os.Stat(filepath.Join(gpRoot, "repos", name)); err != nil || !fi.IsDir() {
		replyJSON(w, map[string]any{"error": "项目不存在: " + name})
		return
	}
	bin := graphBin()
	if bin == "" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"error": "未找到 zoekt-graph 二进制（原生部署检查 $GP_ROOT/services/zoekt-graph/，容器部署需 ui 镜像内置）"})
		return
	}
	graphRebuildMu.Lock()
	if graphRebuildState["running"] == true {
		graphRebuildMu.Unlock()
		replyJSON(w, map[string]any{"error": "图谱重建进行中: " + fmt.Sprint(graphRebuildState["repo"])})
		return
	}
	graphRebuildState = map[string]any{"running": true, "repo": name, "error": "",
		"log_tail": []string{}, "started_at": time.Now().Format("15:04:05"), "finished_at": ""}
	graphRebuildMu.Unlock()

	go func() {
		cmd := exec.Command(bin, "build",
			"-repos", filepath.Join(gpRoot, "repos"),
			"-db", filepath.Join(gpRoot, "data", "graph.db"),
			"-repo", name)
		out, err := cmd.CombinedOutput()
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		const tailN = 40
		if len(lines) > tailN {
			lines = lines[len(lines)-tailN:]
		}
		graphRebuildMu.Lock()
		graphRebuildState["running"] = false
		graphRebuildState["log_tail"] = lines
		graphRebuildState["finished_at"] = time.Now().Format("15:04:05")
		if err != nil {
			graphRebuildState["error"] = fmt.Sprintf("%v: %s", err, truncStr(string(out), 160))
		}
		graphRebuildMu.Unlock()
		log.Printf("[graph-rebuild] %s 完成 err=%v", name, err)
	}()
	replyJSON(w, map[string]any{"started": true, "repo": name})
}

func graphRebuildStatusHandler(w http.ResponseWriter, r *http.Request) {
	graphRebuildMu.Lock()
	cp := make(map[string]any, len(graphRebuildState))
	for k, v := range graphRebuildState {
		cp[k] = v
	}
	if logs, ok := graphRebuildState["log_tail"].([]string); ok {
		cp["log_tail"] = append([]string{}, logs...)
	}
	graphRebuildMu.Unlock()
	replyJSON(w, cp)
}

// ---------------------------------------------------------------------------
// 索引构建：只对 repos/ 中尚无分片的项目建索引（已索引项目不受影响）
// ---------------------------------------------------------------------------

func listPending() []pendingRepo {
	var list []pendingRepo
	for _, e := range listRepoEntries() {
		if !e.Indexed {
			list = append(list, pendingRepo{Name: e.Name, HasGit: e.HasGit, SizeMB: e.SizeMB})
		}
	}
	return list
}

func indexPendingHandler(w http.ResponseWriter, r *http.Request) {
	replyJSON(w, map[string]any{"pending": listPending()})
}

var (
	buildMu    sync.Mutex
	buildState = map[string]any{"running": false, "log": []string{}, "total": 0, "done": 0, "ok": 0, "fail": 0, "started_at": ""}
)

func indexStatusHandler(w http.ResponseWriter, r *http.Request) {
	buildMu.Lock()
	cp := make(map[string]any, len(buildState))
	for k, v := range buildState {
		cp[k] = v
	}
	if logs, ok := buildState["log"].([]string); ok {
		cp["log"] = append([]string{}, logs...)
	}
	buildMu.Unlock()
	replyJSON(w, cp)
}

func indexBuildHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	buildMu.Lock()
	if buildState["running"] == true {
		buildMu.Unlock()
		replyJSON(w, map[string]any{"error": "索引构建进行中，请等待完成"})
		return
	}
	pending := listPending()
	if len(pending) == 0 {
		buildMu.Unlock()
		replyJSON(w, map[string]any{"started": false, "message": "没有待索引项目"})
		return
	}
	buildState = map[string]any{
		"running": true, "log": []string{}, "total": len(pending),
		"done": 0, "ok": 0, "fail": 0, "started_at": time.Now().Format("15:04:05"),
	}
	buildMu.Unlock()

	go runIndexBuild(pending)
	replyJSON(w, map[string]any{"started": true, "total": len(pending)})
}

func buildLog(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	buildMu.Lock()
	logs := buildState["log"].([]string)
	buildState["log"] = append(logs, time.Now().Format("15:04:05")+" "+line)
	buildMu.Unlock()
	log.Printf("[index-build] %s", line)
}

// indexCommand 返回对单个仓库建索引的命令：
//   - direct: 容器内直接执行 zoekt-git-index（镜像自带，无 docker 嵌套）
//   - docker: 原生部署通过 docker run 调用索引镜像
func indexCommand(repoName string) *exec.Cmd {
	repoDir := filepath.Join(gpRoot, "repos", repoName)
	if useDirectIndex() {
		return exec.Command("zoekt-git-index",
			"-index", filepath.Join(gpRoot, "data", "zoekt-index"),
			"-branches", "HEAD", "-allow_missing_branches", repoDir)
	}
	return exec.Command("docker", "run", "--rm",
		"-v", filepath.Join(gpRoot, "data", "zoekt-index")+":/data/index",
		"-v", filepath.Join(gpRoot, "repos")+":/repos:ro",
		"good_project-indexer",
		"zoekt-git-index", "-index", "/data/index", "-branches", "HEAD",
		"-allow_missing_branches", "/repos/"+repoName)
}

func useDirectIndex() bool {
	switch indexMode {
	case "direct":
		return true
	case "docker":
		return false
	}
	_, err := exec.LookPath("zoekt-git-index")
	return err == nil
}

func runIndexBuild(pending []pendingRepo) {
	defer func() {
		buildMu.Lock()
		buildState["running"] = false
		buildMu.Unlock()
	}()

	mode := "docker"
	if useDirectIndex() {
		mode = "direct"
	}
	buildLog("索引方式: %s（共 %d 个项目）", mode, len(pending))
	for i, p := range pending {
		buildMu.Lock()
		buildState["done"] = i
		buildMu.Unlock()

		if !p.HasGit {
			buildLog("[%d/%d] 跳过 %s: 压缩包不含 .git，无法建立 zoekt 索引", i+1, len(pending), p.Name)
			buildMu.Lock()
			buildState["fail"] = buildState["fail"].(int) + 1
			buildMu.Unlock()
			continue
		}
		buildLog("[%d/%d] 索引 %s (%d MB) ...", i+1, len(pending), p.Name, p.SizeMB)
		out, err := indexCommand(p.Name).CombinedOutput()
		if err != nil {
			buildMu.Lock()
			buildState["fail"] = buildState["fail"].(int) + 1
			buildMu.Unlock()
			buildLog("FAIL %s: %s", p.Name, truncStr(string(out), 200))
		} else {
			buildMu.Lock()
			buildState["ok"] = buildState["ok"].(int) + 1
			buildMu.Unlock()
			buildLog("OK %s", p.Name)
		}
	}
	buildMu.Lock()
	buildState["done"] = len(pending)
	buildMu.Unlock()
	buildLog("完成：成功 %d，失败/跳过 %d", buildState["ok"], buildState["fail"])
}

// ---------------------------------------------------------------------------
// main
// ---------------------------------------------------------------------------

func main() {
	if v := os.Getenv("ZOEKT_URL"); v != "" {
		zoektURL = strings.TrimRight(v, "/")
	}
	if v := os.Getenv("MCP_URL"); v != "" {
		mcpURL = strings.TrimRight(v, "/")
	}
	if v := os.Getenv("GRAPH_URL"); v != "" {
		graphURL = strings.TrimRight(v, "/")
	}
	if v := os.Getenv("GP_ROOT"); v != "" {
		gpRoot = v
	}
	if v := os.Getenv("INDEX_MODE"); v != "" {
		indexMode = v
	}
	// 启动即生成管理密码文件（部署后可直接 cat data/manage_token 获取）
	manageToken()
	addr := os.Getenv("UI_ADDR")
	if addr == "" {
		addr = ":6090"
	}

	// zoekt API 反向代理: /zoekt/api/* -> zoektURL/api/*
	zoektParsed, err := url.Parse(zoektURL)
	if err != nil {
		log.Fatalf("invalid ZOEKT_URL: %v", err)
	}
	proxy := httputil.NewSingleHostReverseProxy(zoektParsed)
	proxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "zoekt backend unreachable: " + err.Error()})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/zoekt/", func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = strings.TrimPrefix(r.URL.Path, "/zoekt")
		if r.URL.Path == "" {
			r.URL.Path = "/"
		}
		proxy.ServeHTTP(w, r)
	})

	// graph API 反向代理: /graph/* -> graphURL/graph/*
	graphParsed, err := url.Parse(graphURL)
	if err != nil {
		log.Fatalf("invalid GRAPH_URL: %v", err)
	}
	graphProxy := httputil.NewSingleHostReverseProxy(graphParsed)
	graphProxy.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "graph backend unreachable: " + err.Error()})
	}
	mux.Handle("/graph/", graphProxy)
	mux.HandleFunc("/status", statusHandler)

	// 管理页：登录（上传/删除/建索引等写操作需登录）；查询类端点保持开放
	mux.HandleFunc("/manage/status", manageStatusHandler)
	mux.HandleFunc("/manage/login", manageLoginHandler)
	mux.HandleFunc("/manage/logout", manageLogoutHandler)
	mux.HandleFunc("/upload", requireManage(uploadHandler))
	mux.HandleFunc("/repos/list", reposListHandler)
	mux.HandleFunc("/project/delete", requireManage(projectDeleteHandler))
	mux.HandleFunc("/graph/rebuild", requireManage(graphRebuildHandler))
	mux.HandleFunc("/graph/rebuild/status", graphRebuildStatusHandler)
	mux.HandleFunc("/index/pending", indexPendingHandler)
	mux.HandleFunc("/index/build", requireManage(indexBuildHandler))
	mux.HandleFunc("/index/status", indexStatusHandler)

	// 静态前端
	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))

	log.Printf("zoekt-ui listening on http://localhost%s (zoekt: %s, mcp: %s)",
		addr, zoektURL, mcpURL)
	log.Fatal(http.ListenAndServe(addr, mux))
}
