// zoekt-downloader: 独立的 Windows 项目下载工具（配合 good_project 代码搜索引擎使用）。
//
// 使用场景: 在有外网的 Windows 机器上运行，扫描 GitHub TOP 项目并勾选下载，
// 然后把 repos/ 目录 + manifest.json 拷贝到内网部署目录（$GP_ROOT）下，
// 跑 scripts/incremental_index.sh + scripts/build_graph.sh 即可完成内网更新。
//
// 特性:
//   - 单 exe，无 Python/GitHub Token 依赖（未认证限速 10 次/分，可选填 Token 加速）
//   - Web 页面（http://localhost:6120）: 扫描维度选择、结果过滤勾选、批量浅克隆
//   - manifest.json 与 scripts/collect.py 格式完全兼容，可互相增量复用
//   - 数据目录 = exe 所在目录（repos/ + manifest.json）
//
// 编译: Dockerfile 交叉编译 GOOS=windows 产物为 zoekt-downloader.exe
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed static
var staticFiles embed.FS

const addr = ":6120"

// ---------------------------------------------------------------------------
// 数据模型（manifest 条目与 scripts/collect.py slim_repo 完全一致）
// ---------------------------------------------------------------------------

type Repo struct {
	FullName      string   `json:"full_name"`
	Name          string   `json:"name"`
	Owner         string   `json:"owner"`
	Description   string   `json:"description"`
	Language      string   `json:"language"`
	Stars         int      `json:"stars"`
	Forks         int      `json:"forks"`
	SizeKB        int      `json:"size_kb"`
	Topics        []string `json:"topics"`
	License       string   `json:"license"`
	HTMLURL       string   `json:"html_url"`
	CloneURL      string   `json:"clone_url"`
	DefaultBranch string   `json:"default_branch"`
	PushedAt      string   `json:"pushed_at"`
	Category      string   `json:"category"`
}

// GitHub Search API 返回结构
type ghItem struct {
	FullName    string `json:"full_name"`
	Name        string `json:"name"`
	Owner       struct {
		Login string `json:"login"`
	} `json:"owner"`
	Description string `json:"description"`
	Language    string `json:"language"`
	Stars       int    `json:"stargazers_count"`
	Forks       int    `json:"forks_count"`
	Size        int    `json:"size"`
	Topics      []string `json:"topics"`
	License     *struct {
		SPDXID string `json:"spdx_id"`
	} `json:"license"`
	HTMLURL   string `json:"html_url"`
	CloneURL  string `json:"clone_url"`
	Branch    string `json:"default_branch"`
	PushedAt  string `json:"pushed_at"`
}

type ghSearchResp struct {
	TotalCount int       `json:"total_count"`
	Items      []ghItem  `json:"items"`
}

// itemToRepo 把 GitHub 搜索条目转成 manifest 条目
func itemToRepo(it ghItem, category string) Repo {
	lic := ""
	if it.License != nil {
		lic = it.License.SPDXID
	}
	br := it.Branch
	if br == "" {
		br = "main"
	}
	return Repo{
		FullName: it.FullName, Name: it.Name, Owner: it.Owner.Login,
		Description: it.Description, Language: it.Language, Stars: it.Stars,
		Forks: it.Forks, SizeKB: it.Size, Topics: it.Topics, License: lic,
		HTMLURL: it.HTMLURL, CloneURL: it.CloneURL, DefaultBranch: br,
		PushedAt: it.PushedAt, Category: category,
	}
}

// ---------------------------------------------------------------------------
// 全局状态
// ---------------------------------------------------------------------------

var (
	dataDir   string // exe 所在目录
	reposDir  string
	manifestP string

	scanMu    sync.Mutex
	scanState = map[string]any{"running": false, "log": []string{}, "count": 0, "done": 0, "total": 0}

	dlMu    sync.Mutex
	dlState = map[string]any{"running": false, "current": "", "ok": 0, "fail": 0, "total": 0, "log": []string{}}

	ghToken = os.Getenv("GITHUB_TOKEN") // 页面可覆盖
)

// ---------------------------------------------------------------------------
// GitHub API
// ---------------------------------------------------------------------------

func ghSearch(q string, perPage int) (*ghSearchResp, error) {
	u := fmt.Sprintf("https://api.github.com/search/repositories?q=%s&sort=stars&order=desc&per_page=%d",
		url.QueryEscape(q), perPage)
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "zoekt-downloader/1.0")
	if ghToken != "" {
		req.Header.Set("Authorization", "Bearer "+ghToken)
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("github api %d: %s", resp.StatusCode, truncateStr(string(body), 120))
	}
	var r ghSearchResp
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}

// ---------------------------------------------------------------------------
// 扫描任务
// ---------------------------------------------------------------------------

type scanRequest struct {
	Languages []string `json:"languages"`
	Topics    []string `json:"topics"`
	TopN      int      `json:"top_n"`
	MinStars int      `json:"min_stars"`
	Token     string   `json:"token"`
}

func scanHandler(w http.ResponseWriter, r *http.Request) {
	var req scanRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	scanMu.Lock()
	if scanState["running"] == true {
		scanMu.Unlock()
		jsonReply(w, map[string]any{"error": "scan already running"})
		return
	}
	if req.Token != "" {
		ghToken = req.Token
	}
	scanState = map[string]any{"running": true, "log": []string{}, "count": 0, "done": 0,
		"total": len(req.Languages) + len(req.Topics)}
	scanMu.Unlock()

	go runScan(req)
	jsonReply(w, map[string]any{"started": true})
}

func runScan(req scanRequest) {
	defer func() {
		scanMu.Lock()
		scanState["running"] = false
		scanMu.Unlock()
	}()

	// 未认证限速 10 req/min → 6.5s；有 token 30 req/min → 2s
	interval := 6500 * time.Millisecond
	if ghToken != "" {
		interval = 2 * time.Second
	}

	seen := map[string]bool{}
	// 载入 manifest 已有项目（合并展示，不重复扫描计数）
	manifest := loadManifest()
	for _, r := range manifest {
		seen[r.FullName] = true
	}

	doQuery := func(q, category string) {
		scanMu.Lock()
		scanState["done"] = scanState["done"].(int) + 1
		scanMu.Unlock()

		perPage := req.TopN
		if perPage < 1 {
			perPage = 1
		}
		if perPage > 50 {
			perPage = 50
		}
		resp, err := ghSearch(q, perPage)
		scanMu.Lock()
		if err != nil {
			scanState["log"] = append(scanState["log"].([]string), "FAIL "+q+": "+err.Error())
			scanMu.Unlock()
			return
		}
		added := 0
		for _, it := range resp.Items {
			if seen[it.FullName] || it.Stars < req.MinStars {
				continue
			}
			seen[it.FullName] = true
			lic := ""
			if it.License != nil {
				lic = it.License.SPDXID
			}
			br := it.Branch
			if br == "" {
				br = "main"
			}
			manifest = append(manifest, Repo{
				FullName: it.FullName, Name: it.Name, Owner: it.Owner.Login,
				Description: it.Description, Language: it.Language, Stars: it.Stars,
				Forks: it.Forks, SizeKB: it.Size, Topics: it.Topics, License: lic,
				HTMLURL: it.HTMLURL, CloneURL: it.CloneURL, DefaultBranch: br,
				PushedAt: it.PushedAt, Category: category,
			})
			added++
		}
		scanState["log"] = append(scanState["log"].([]string),
			fmt.Sprintf("OK %s (%d new)", q, added))
		scanState["count"] = scanState["count"].(int) + added
		scanMu.Unlock()

		time.Sleep(interval)
	}

	minStars := req.MinStars
	if minStars <= 0 {
		minStars = 500
	}
	pushed := "pushed:>2024-01-01"
	for _, lang := range req.Languages {
		doQuery(fmt.Sprintf("language:%s stars:>=%d %s", lang, minStars, pushed), "lang:"+lang)
	}
	for _, topic := range req.Topics {
		doQuery(fmt.Sprintf("topic:%s stars:>=%d %s", topic, minStars, pushed), "topic:"+topic)
	}

	// 按星数降序写回 manifest
	sort.SliceStable(manifest, func(i, j int) bool { return manifest[i].Stars > manifest[j].Stars })
	saveManifest(manifest)
}

// ---------------------------------------------------------------------------
// manifest 读写（与 scripts/collect.py 格式兼容）
// ---------------------------------------------------------------------------

func loadManifest() []Repo {
	data, err := os.ReadFile(manifestP)
	if err != nil {
		return []Repo{}
	}
	var repos []Repo
	if json.Unmarshal(data, &repos) != nil {
		return []Repo{}
	}
	return repos
}

func saveManifest(repos []Repo) {
	data, _ := json.MarshalIndent(repos, "", "  ")
	_ = os.WriteFile(manifestP, data, 0644)
}

func projectsHandler(w http.ResponseWriter, r *http.Request) {
	repos := loadManifest()
	type row struct {
		Repo
		Downloaded bool `json:"downloaded"`
	}
	rows := make([]row, 0, len(repos))
	for _, rp := range repos {
		rows = append(rows, row{Repo: rp, Downloaded: repoDownloaded(rp.FullName)})
	}
	jsonReply(w, rows)
}

func repoDownloaded(fullName string) bool {
	name := strings.ReplaceAll(fullName, "/", "__")
	if _, err := os.Stat(filepath.Join(reposDir, name, ".git")); err == nil {
		return true
	}
	return false
}

// ---------------------------------------------------------------------------
// 关注清单 watchlist（哨兵采集，借鉴 Opyt Frontier：队列 staged 待审，不自动下载）
// ---------------------------------------------------------------------------

type WatchEntry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Keywords []string `json:"keywords"`
	Language string   `json:"language"`
	MinStars int      `json:"min_stars"`
	AddedAt  string   `json:"added_at"`
}

type watchlistFile struct {
	Entries []WatchEntry `json:"entries"`
}

type watchCandidate struct {
	Repo
	Score   float64 `json:"score"`
	Reason  string  `json:"reason"`
	EntryID string  `json:"entry_id"`
}

var (
	watchP     string
	watchMu    sync.Mutex
	watchState = map[string]any{"running": false, "log": []string{}, "done": 0, "total": 0}
	watchQueue []watchCandidate // 哨兵扫描产出的待审队列
)

func loadWatchlist() []WatchEntry {
	data, err := os.ReadFile(watchP)
	if err != nil {
		return []WatchEntry{}
	}
	var f watchlistFile
	if json.Unmarshal(data, &f) != nil {
		return []WatchEntry{}
	}
	return f.Entries
}

func saveWatchlist(entries []WatchEntry) {
	data, _ := json.MarshalIndent(watchlistFile{Entries: entries}, "", "  ")
	_ = os.WriteFile(watchP, data, 0644)
}

var idSanitizer = regexp.MustCompile(`[^a-z0-9]+`)

func watchlistHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		jsonReply(w, loadWatchlist())
	case "POST":
		var e WatchEntry
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil || len(e.Keywords) == 0 {
			http.Error(w, "bad request: keywords required", 400)
			return
		}
		e.ID = strings.Trim(idSanitizer.ReplaceAllString(strings.ToLower(e.Name+e.Keywords[0]), "-"), "-")
		if e.ID == "" {
			e.ID = fmt.Sprintf("w%d", time.Now().Unix())
		}
		e.AddedAt = time.Now().Format("2006-01-02")
		if e.MinStars <= 0 {
			e.MinStars = 1000
		}
		entries := loadWatchlist()
		for _, x := range entries {
			if x.ID == e.ID {
				http.Error(w, "duplicate entry", 409)
				return
			}
		}
		entries = append(entries, e)
		saveWatchlist(entries)
		jsonReply(w, entries)
	}
}

func watchlistDeleteHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		http.Error(w, "bad request", 400)
		return
	}
	entries := loadWatchlist()
	out := entries[:0]
	for _, e := range entries {
		if e.ID != req.ID {
			out = append(out, e)
		}
	}
	saveWatchlist(out)
	jsonReply(w, out)
}

// scoreWatchItem 哨兵评分: 3×关键词命中名称 + 2×命中描述 + 1×命中 topics
// + min(stars/1万, 3) 热度 + 语言匹配 1
func scoreWatchItem(it ghItem, e WatchEntry, kw string) (float64, string) {
	k := strings.ToLower(kw)
	var score float64
	var hits []string
	if strings.Contains(strings.ToLower(it.FullName), k) {
		score += 3
		hits = append(hits, "name")
	}
	if strings.Contains(strings.ToLower(it.Description), k) {
		score += 2
		hits = append(hits, "desc")
	}
	for _, t := range it.Topics {
		if strings.Contains(strings.ToLower(t), k) {
			score += 1
			hits = append(hits, "topics")
			break
		}
	}
	if score == 0 {
		return 0, "" // 至少要有一个关键词命中
	}
	score += math.Min(float64(it.Stars)/10000.0, 3)
	if e.Language != "" && strings.EqualFold(it.Language, e.Language) {
		score += 1
	}
	return score, kw + "→" + strings.Join(hits, "+")
}

func watchScanHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	if req.Token != "" {
		ghToken = req.Token
	}
	watchMu.Lock()
	if watchState["running"] == true {
		watchMu.Unlock()
		jsonReply(w, map[string]any{"error": "watch scan already running"})
		return
	}
	watchState = map[string]any{"running": true, "log": []string{}, "done": 0, "total": 0}
	watchMu.Unlock()
	go runWatchScan()
	jsonReply(w, map[string]any{"started": true})
}

func runWatchScan() {
	defer func() {
		watchMu.Lock()
		watchState["running"] = false
		watchMu.Unlock()
	}()

	entries := loadWatchlist()
	if len(entries) == 0 {
		watchMu.Lock()
		watchState["log"] = append(watchState["log"].([]string), "关注清单为空，请先添加关注条目")
		watchMu.Unlock()
		return
	}

	interval := 6500 * time.Millisecond
	if ghToken != "" {
		interval = 2 * time.Second
	}

	manifest := loadManifest()
	have := map[string]bool{}
	for _, rp := range manifest {
		have[rp.FullName] = true
	}
	total := 0
	for _, e := range entries {
		total += len(e.Keywords)
	}
	watchMu.Lock()
	watchState["total"] = total
	watchMu.Unlock()

	logf := func(s string) {
		watchMu.Lock()
		watchState["log"] = append(watchState["log"].([]string), s)
		watchMu.Unlock()
	}

	queue := map[string]*watchCandidate{}
	for _, e := range entries {
		for _, kw := range e.Keywords {
			watchMu.Lock()
			watchState["done"] = watchState["done"].(int) + 1
			watchMu.Unlock()

			q := `"` + kw + `"`
			if e.Language != "" {
				q += " language:" + e.Language
			}
			if e.MinStars > 0 {
				q += fmt.Sprintf(" stars:>=%d", e.MinStars)
			}
			q += " pushed:>2025-01-01"

			resp, err := ghSearch(q, 30)
			if err != nil {
				logf(fmt.Sprintf("FAIL [%s] %s: %s", e.Name, kw, err.Error()))
				time.Sleep(interval)
				continue
			}
			added := 0
			for _, it := range resp.Items {
				if have[it.FullName] || repoDownloaded(it.FullName) {
					continue // 已收库/已下载的不进待审队列
				}
				score, reason := scoreWatchItem(it, e, kw)
				if score <= 0 {
					continue
				}
				if c, ok := queue[it.FullName]; ok {
					if score > c.Score { // 同一仓库取最高分关键词
						c.Score, c.Reason, c.EntryID = score, reason, e.ID
					}
				} else {
					queue[it.FullName] = &watchCandidate{
						Repo: itemToRepo(it, "watch:"+e.ID), Score: score, Reason: reason, EntryID: e.ID,
					}
				}
				added++
			}
			logf(fmt.Sprintf("OK  [%s] %s (%d candidates)", e.Name, kw, added))
			time.Sleep(interval)
		}
	}

	list := make([]watchCandidate, 0, len(queue))
	for _, c := range queue {
		list = append(list, *c)
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Score > list[j].Score })
	if len(list) > 100 {
		list = list[:100]
	}
	watchMu.Lock()
	watchQueue = list
	watchState["queue"] = list // 供前端轮询拉取
	watchMu.Unlock()
	logf(fmt.Sprintf("哨兵扫描完成: %d 个候选（已排除库内 %d 个项目）", len(list), len(manifest)))
}

// watchDownloadHandler 把勾选的候选合并进 manifest，再走统一下载管线
func watchDownloadHandler(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Repos  []string `json:"repos"`
		Mirror string   `json:"mirror"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Repos) == 0 {
		http.Error(w, "bad request", 400)
		return
	}

	manifest := loadManifest()
	byName := map[string]bool{}
	for _, rp := range manifest {
		byName[rp.FullName] = true
	}
	qBy := map[string]Repo{}
	watchMu.Lock()
	for _, c := range watchQueue {
		qBy[c.FullName] = c.Repo
	}
	watchMu.Unlock()

	merged := 0
	for _, fn := range req.Repos {
		if !byName[fn] {
			if rp, ok := qBy[fn]; ok {
				manifest = append(manifest, rp)
				byName[fn] = true
				merged++
			}
		}
	}
	if merged > 0 {
		sort.SliceStable(manifest, func(i, j int) bool { return manifest[i].Stars > manifest[j].Stars })
		saveManifest(manifest)
	}

	if !startDownloadList(req.Repos, req.Mirror) {
		jsonReply(w, map[string]any{"error": "download already running"})
		return
	}
	jsonReply(w, map[string]any{"started": true, "merged": merged})
}

// ---------------------------------------------------------------------------
// 下载任务（浅克隆，多镜像尝试，与 scripts/collect.py 逻辑一致）
// ---------------------------------------------------------------------------

type dlRequest struct {
	Repos  []string `json:"repos"` // full_name 列表
	Mirror string   `json:"mirror"`
}

func downloadHandler(w http.ResponseWriter, r *http.Request) {
	var req dlRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Repos) == 0 {
		http.Error(w, "bad request", 400)
		return
	}
	if !startDownloadList(req.Repos, req.Mirror) {
		jsonReply(w, map[string]any{"error": "download already running"})
		return
	}
	jsonReply(w, map[string]any{"started": true})
}

// startDownloadList 启动批量浅克隆；已在运行则返回 false
func startDownloadList(fullNames []string, mirror string) bool {
	dlMu.Lock()
	if dlState["running"] == true {
		dlMu.Unlock()
		return false
	}
	dlState = map[string]any{"running": true, "current": "", "ok": 0, "fail": 0,
		"total": len(fullNames), "log": []string{}}
	dlMu.Unlock()

	manifest := loadManifest()
	byName := map[string]Repo{}
	for _, rp := range manifest {
		byName[rp.FullName] = rp
	}

	go func() {
		defer func() {
			dlMu.Lock()
			dlState["running"] = false
			dlMu.Unlock()
		}()
		for _, fn := range fullNames {
			rp, ok := byName[fn]
			if !ok {
				continue
			}
			dlMu.Lock()
			dlState["current"] = fn
			dlMu.Unlock()
			if err := cloneOne(rp, mirror); err != nil {
				dlMu.Lock()
				dlState["fail"] = dlState["fail"].(int) + 1
				dlState["log"] = append(dlState["log"].([]string), "FAIL "+fn+": "+err.Error())
				dlMu.Unlock()
			} else {
				dlMu.Lock()
				dlState["ok"] = dlState["ok"].(int) + 1
				dlState["log"] = append(dlState["log"].([]string), "OK   "+fn)
				dlMu.Unlock()
			}
		}
	}()
	return true
}

func cloneOne(rp Repo, mirror string) error {
	name := strings.ReplaceAll(rp.FullName, "/", "__")
	dest := filepath.Join(reposDir, name)
	if repoDownloaded(rp.FullName) {
		return nil // 已存在，跳过
	}
	var urls []string
	if mirror != "" {
		m := strings.TrimRight(mirror, "/")
		full := m + "/" + rp.FullName + ".git"
		urls = append(urls, full, full) // 镜像失败重试一次
	}
	urls = append(urls, rp.CloneURL) // 直连兜底

	var lastErr error
	for _, u := range urls {
		cmd := exec.Command("git", "-c", "http.lowSpeedLimit=1000", "-c", "http.lowSpeedTime=30",
			"clone", "--depth", "1", "--single-branch", u, dest)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("%s (%s)", truncateStr(string(out), 120), err)
		os.RemoveAll(dest)
		time.Sleep(2 * time.Second)
	}
	return lastErr
}

// ---------------------------------------------------------------------------
// 状态查询 + 静态页面
// ---------------------------------------------------------------------------

func statusHandler(w http.ResponseWriter, r *http.Request) {
	scanMu.Lock()
	scanCopy := copyState(scanState)
	scanMu.Unlock()
	dlMu.Lock()
	dlCopy := copyState(dlState)
	dlMu.Unlock()
	watchMu.Lock()
	watchCopy := copyState(watchState)
	watchMu.Unlock()
	jsonReply(w, map[string]any{"scan": scanCopy, "download": dlCopy, "watch": watchCopy,
		"data_dir": dataDir, "manifest_count": len(loadManifest())})
}

func copyState(m map[string]any) map[string]any {
	cp := make(map[string]any, len(m))
	for k, v := range m {
		if s, ok := v.([]string); ok {
			// 只保留最近 30 条
			if len(s) > 30 {
				s = s[len(s)-30:]
			}
			cp[k] = s
		} else {
			cp[k] = v
		}
	}
	return cp
}

func jsonReply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	dataDir = filepath.Dir(exe)
	reposDir = filepath.Join(dataDir, "repos")
	manifestP = filepath.Join(dataDir, "manifest.json")
	watchP = filepath.Join(dataDir, "watchlist.json")
	_ = os.MkdirAll(reposDir, 0755)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/scan", scanHandler)
	mux.HandleFunc("/api/projects", projectsHandler)
	mux.HandleFunc("/api/download", downloadHandler)
	mux.HandleFunc("/api/status", statusHandler)
	mux.HandleFunc("/api/watchlist", watchlistHandler)
	mux.HandleFunc("/api/watchlist/delete", watchlistDeleteHandler)
	mux.HandleFunc("/api/scan/watch", watchScanHandler)
	mux.HandleFunc("/api/watch/download", watchDownloadHandler)

	sub, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/", http.FileServer(http.FS(sub)))

	fmt.Println("================================================================")
	fmt.Println(" zoekt-downloader  项目下载工具")
	fmt.Printf(" 数据目录: %s\n", dataDir)
	fmt.Printf(" 页面地址: http://localhost%s  (浏览器将自动打开)\n", addr)
	fmt.Println(" 依赖: 需要系统安装 git (Git for Windows)")
	fmt.Println("================================================================")
	go func() {
		time.Sleep(500 * time.Millisecond)
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler",
			"http://localhost"+addr).Start()
	}()
	log.Fatal(http.ListenAndServe(addr, mux))
}
