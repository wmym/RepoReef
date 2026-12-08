// zoekt-mcp: Zoekt 代码搜索引擎的 MCP (Model Context Protocol) 服务器。
//
// 通过 zoekt-webserver 的 JSON API (/api/search, /api/list) 提供三个工具:
//   - search_code: 全文/正则/符号代码搜索
//   - list_repos:  列出已索引仓库
//   - get_file:    获取指定仓库的文件内容
//
// 传输模式:
//   - stdio (默认): 供 Claude Code / Cursor 等客户端以子进程方式拉起
//   - Streamable HTTP: 设置环境变量 ZOEKT_MCP_HTTP_ADDR (如 ":6080") 启用，
//     端点为 http://host:port/mcp，供团队多人远程使用
//
// 许可证: Apache-2.0 (依赖 mark3labs/mcp-go 为 MIT)
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

const version = "1.6.0"

var zoektBase string
var graphBase string // zoekt-graph 代码图谱服务（可选）
var httpClient = &http.Client{Timeout: 60 * time.Second}
var processStart = time.Now()

// ---------------------------------------------------------------------------
// 工具调用指标（供 /metrics 端点读取，用于前端监控）
// ---------------------------------------------------------------------------

// ToolStats 单个工具的调用统计
type ToolStats struct {
	Calls        int64     `json:"calls"`
	Errors       int64     `json:"errors"`
	LastCall     time.Time `json:"last_call"`
	LastLatency  int64     `json:"last_latency_ms"`
	TotalLatency int64     `json:"-"`
}

var (
	metricsMu    sync.Mutex
	toolMetrics  = map[string]*ToolStats{}
)

func recordToolCall(name string, latency time.Duration, isError bool) {
	metricsMu.Lock()
	defer metricsMu.Unlock()
	st, ok := toolMetrics[name]
	if !ok {
		st = &ToolStats{}
		toolMetrics[name] = st
	}
	st.Calls++
	if isError {
		st.Errors++
	}
	st.LastCall = time.Now()
	st.LastLatency = latency.Milliseconds()
	st.TotalLatency += latency.Milliseconds()
}

// tracked 为工具 handler 包装指标统计
func tracked(name string, h server.ToolHandlerFunc) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := time.Now()
		res, err := h(ctx, req)
		isErr := err != nil || (res != nil && res.IsError)
		recordToolCall(name, time.Since(start), isErr)
		return res, err
	}
}

// metricsHandler 返回 JSON 格式的运行指标
func metricsHandler(w http.ResponseWriter, r *http.Request) {
	metricsMu.Lock()
	tools := make(map[string]*ToolStats, len(toolMetrics))
	for k, v := range toolMetrics {
		cp := *v
		tools[k] = &cp
	}
	metricsMu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"server":         "zoekt-mcp",
		"version":        version,
		"transport":      "streamable-http",
		"zoekt_url":      zoektBase,
		"start_time":     processStart.Format(time.RFC3339),
		"uptime_seconds": int(time.Since(processStart).Seconds()),
		"tools":          tools,
	})
}

// ---------------------------------------------------------------------------
// Zoekt JSON API 数据结构（字段名与 zoekt v16 实际响应一致）
// ---------------------------------------------------------------------------

type zoektOpts struct {
	MaxDocDisplayCount int  `json:"MaxDocDisplayCount,omitempty"`
	Whole              bool `json:"Whole,omitempty"`
}

type searchRequest struct {
	Q    string     `json:"q"`
	Opts *zoektOpts `json:"opts,omitempty"`
}

type lineFragment struct {
	LineOffset  int `json:"LineOffset"`
	Offset      int `json:"Offset"`
	MatchLength int `json:"MatchLength"`
}

type symbolInfo struct {
	Symbol     string `json:"Symbol"`
	Kind       string `json:"SymbolKind"`
	Parent     string `json:"SymbolParent"`
	ParentKind string `json:"SymbolParentKind"`
}

type lineMatch struct {
	Line         []byte          `json:"Line"` // JSON 中为 base64，[]byte 自动解码
	LineNumber   int             `json:"LineNumber"`
	Before       []byte          `json:"Before"`
	After        []byte          `json:"After"`
	LineFragments []lineFragment `json:"LineFragments"`
	SymbolInfo   *symbolInfo     `json:"SymbolInfo"`
}

type fileMatch struct {
	FileName    string      `json:"FileName"`
	Repository  string      `json:"Repository"`
	Language    string      `json:"Language"`
	Branches    []string    `json:"Branches"`
	LineMatches []lineMatch `json:"LineMatches"`
	Content     []byte      `json:"Content"` // Whole 模式下为完整文件内容
}

type searchStats struct {
	MatchCount int `json:"MatchCount"`
	FileCount  int `json:"FileCount"`
}

type searchResponse struct {
	Error  string `json:"Error,omitempty"`
	Result struct {
		Stats searchStats `json:"Stats"`
		Files []fileMatch `json:"Files"`
	} `json:"Result"`
}

type listResponse struct {
	Error string `json:"Error,omitempty"`
	List  struct {
		Repos []struct {
			Repository struct {
				Name             string `json:"Name"`
				LatestCommitDate string `json:"LatestCommitDate"`
			} `json:"Repository"`
			IndexMetadata struct {
				IndexTime string `json:"IndexTime"`
			} `json:"IndexMetadata"`
			Stats struct {
				Documents     int   `json:"Documents"`
				ContentBytes  int64 `json:"ContentBytes"`
				NewLinesCount int64 `json:"NewLinesCount"`
			} `json:"Stats"`
		} `json:"Repos"`
	} `json:"List"`
}

// ---------------------------------------------------------------------------
// Zoekt API 客户端
// ---------------------------------------------------------------------------

func zoektSearch(q string, opts *zoektOpts) (*searchResponse, error) {
	body, err := json.Marshal(searchRequest{Q: q, Opts: opts})
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Post(zoektBase+"/api/search", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("cannot connect to zoekt webserver (%s): %v", zoektBase, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out searchResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("invalid response from zoekt: %s", truncate(string(data), 300))
	}
	if out.Error != "" {
		return nil, fmt.Errorf("zoekt error: %s", out.Error)
	}
	return &out, nil
}

func zoektList(q string) (*listResponse, error) {
	body, _ := json.Marshal(map[string]string{"q": q})
	resp, err := httpClient.Post(zoektBase+"/api/list", "application/json", strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("cannot connect to zoekt webserver (%s): %v", zoektBase, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var out listResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("invalid response from zoekt: %s", truncate(string(data), 300))
	}
	if out.Error != "" {
		return nil, fmt.Errorf("zoekt error: %s", out.Error)
	}
	return &out, nil
}

// quoteMeta 对正则元字符转义，用于精确匹配 repo 名和文件路径
func quoteMeta(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '\\', '.', '+', '*', '?', '(', ')', '|', '[', ']', '{', '}', '^', '$':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "...(truncated)"
}

// ---------------------------------------------------------------------------
// 工具参数辅助函数
// ---------------------------------------------------------------------------

func getArgInt(args map[string]any, key string, def int) int {
	if v, ok := args[key]; ok {
		switch n := v.(type) {
		case float64:
			return int(n)
		case string:
			if i, err := strconv.Atoi(n); err == nil {
				return i
			}
		}
	}
	return def
}

// ---------------------------------------------------------------------------
// MCP 工具实现
// ---------------------------------------------------------------------------

const maxOutputBytes = 512 * 1024 // 单次工具输出上限，保护 LLM 上下文

// ---------------------------------------------------------------------------
// search_code 多信号 RRF 融合排序：
// score(file) = Σ 1/(60 + rank_s(file))，s ∈ {zoekt 原序, 符号定义命中(图谱), 仓库热度(stars)}
// 只重排不增删；任一信号不可用即跳过；同分保持 zoekt 原序。
// ---------------------------------------------------------------------------

type graphSymbolResp struct {
	Symbols []struct {
		Repo string `json:"repo"`
		File string `json:"file"`
		Line int    `json:"line"`
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"symbols"`
	Count int `json:"count"`
}

// queryIdentifiers 从查询中提取 ≤3 个候选标识符（剥离 zoekt 操作符/短语/标点）
func queryIdentifiers(query string) []string {
	q := regexp.MustCompile(`(?i)(sym|repo|lang|file|arch|case):("[^"]*"|\S+)`).ReplaceAllString(query, " ")
	ident := regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{2,}`)
	seen := map[string]bool{}
	var out []string
	for _, w := range ident.FindAllString(q, -1) {
		if seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func fileKey(f fileMatch) string { return f.Repository + "\x00" + f.FileName }

// rrfReorder 按融合分重排文件列表，返回新列表与参与融合的附加信号描述
func rrfReorder(files []fileMatch, query string) ([]fileMatch, string) {
	const k = 60.0
	score := make(map[string]float64, len(files))
	var extra []string

	// 基线信号：zoekt 原序（每个文件首次出现位置）
	zrank := make(map[string]int, len(files))
	for i, f := range files {
		key := fileKey(f)
		if _, ok := zrank[key]; !ok {
			zrank[key] = i
		}
	}
	for key, r := range zrank {
		score[key] += 1.0 / (k + float64(r+1))
	}

	// 信号：符号定义命中（图谱 /search 按名查定义位置）
	if toks := queryIdentifiers(query); len(toks) > 0 && graphBase != "" {
		defRank := map[string]int{}
		for _, tok := range toks {
			var out graphSymbolResp
			if err := graphGet("/graph/api/search?name="+urlQueryEscape(tok)+"&limit=60", &out); err != nil || out.Count == 0 {
				continue
			}
			for _, s := range out.Symbols {
				key := s.Repo + "\x00" + s.File
				if _, ok := defRank[key]; !ok {
					defRank[key] = len(defRank)
				}
			}
		}
		if len(defRank) > 0 {
			extra = append(extra, "symbol-definition")
			for key, r := range defRank {
				score[key] += 1.0 / (k + float64(r+1))
			}
		}
	}

	// 信号：仓库热度（stars 降序名次；全部相同则跳过）
	if projects := loadProjects(); len(projects) > 0 {
		starOf := map[string]int64{}
		for _, p := range projects {
			starOf[p.DirName] = p.Stars
		}
		uniq := map[string]int64{}
		for _, f := range files {
			if _, ok := uniq[f.Repository]; !ok {
				uniq[f.Repository] = starOf[f.Repository] // 未收录 = 0
			}
		}
		same, first, prev := true, true, int64(0)
		for _, v := range uniq {
			if first {
				prev, first = v, false
			} else if v != prev {
				same = false
				break
			}
		}
		if !same {
			order := make([]string, 0, len(uniq))
			for r := range uniq {
				order = append(order, r)
			}
			sort.Slice(order, func(i, j int) bool {
				if uniq[order[i]] != uniq[order[j]] {
					return uniq[order[i]] > uniq[order[j]]
				}
				return order[i] < order[j]
			})
			starRank := map[string]int{}
			for _, f := range files {
				for i, r := range order {
					if r == f.Repository {
						key := fileKey(f)
						if _, ok := starRank[key]; !ok {
							starRank[key] = i
						}
					}
				}
			}
			extra = append(extra, "repo-stars")
			for key, r := range starRank {
				score[key] += 1.0 / (k + float64(r+1))
			}
		}
	}

	idx := make([]int, len(files))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		return score[fileKey(files[idx[a]])] > score[fileKey(files[idx[b]])]
	})
	out := make([]fileMatch, len(files))
	for i, j := range idx {
		out[i] = files[j]
	}
	return out, " + " + strings.Join(extra, " + ")
}

func searchCodeHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	query, err := request.RequireString("query")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'query'"), nil
	}
	if strings.TrimSpace(query) == "" {
		return mcp.NewToolResultError("'query' must not be empty"), nil
	}
	maxResults := getArgInt(request.GetArguments(), "max_results", 20)
	if maxResults <= 0 {
		maxResults = 20
	}

	resp, err := zoektSearch(query, &zoektOpts{MaxDocDisplayCount: maxResults})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	// 多信号融合重排（RRF）：只重排不增删，任一附加信号不可用即退化回 zoekt 原序
	fusion := ""
	if len(resp.Result.Files) > 1 {
		resp.Result.Files, fusion = rrfReorder(resp.Result.Files, query)
	}

	totalLines := 0
	for _, f := range resp.Result.Files {
		totalLines += len(f.LineMatches)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "query: %s | showing %d files, %d matched lines | ranked by: zoekt%s (RRF)\n\n",
		query, len(resp.Result.Files), totalLines, fusion)

	if len(resp.Result.Files) == 0 {
		b.WriteString("No matches found. Tips: try zoekt syntax like 'sym:funcName', 'repo:name pattern', 'lang:go pattern', 'file:xxx pattern'.")
		return mcp.NewToolResultText(b.String()), nil
	}

	for _, f := range resp.Result.Files {
		if b.Len() > maxOutputBytes {
			b.WriteString("\n...[output truncated]")
			break
		}
		fmt.Fprintf(&b, "### %s / %s (%s)\n", f.Repository, f.FileName, f.Language)
		for _, m := range f.LineMatches {
			sym := ""
			if m.SymbolInfo != nil && m.SymbolInfo.Symbol != "" {
				sym = fmt.Sprintf("  [symbol: %s %s]", m.SymbolInfo.Kind, m.SymbolInfo.Symbol)
			}
			fmt.Fprintf(&b, "  L%d: %s%s\n", m.LineNumber, truncate(strings.TrimRight(string(m.Line), "\r\n"), 400), sym)
		}
		b.WriteString("\n")
	}
	return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
}

// searchDocsHandler 在文档文件（README/ARCHITECTURE/DESIGN/docs 目录等）中搜索设计思路。
func searchDocsHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	query, _ := args["query"].(string)
	repo, _ := args["repo"].(string)
	path, _ := args["path"].(string)
	maxResults := getArgInt(args, "max_results", 20)
	if maxResults <= 0 {
		maxResults = 20
	}

	// 拼接 zoekt 查询：[repo:x] [file:...] [query]
	var parts []string
	if strings.TrimSpace(repo) != "" {
		if strings.Contains(repo, ":") {
			parts = append(parts, repo)
		} else {
			parts = append(parts, "repo:"+repo)
		}
	}
	if strings.TrimSpace(path) != "" {
		parts = append(parts, "file:"+path)
	} else {
		parts = append(parts, `file:\.(md|markdown|rst|adoc)$`)
	}
	if strings.TrimSpace(query) != "" {
		parts = append(parts, query)
	}
	q := strings.Join(parts, " ")

	resp, err := zoektSearch(q, &zoektOpts{MaxDocDisplayCount: maxResults})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "doc query: %s | showing %d documents\n\n", q, len(resp.Result.Files))
	if len(resp.Result.Files) == 0 {
		b.WriteString("No documents matched. Tips: try broader keywords, or pass repo= to browse a project's docs.")
		return mcp.NewToolResultText(b.String()), nil
	}

	for _, f := range resp.Result.Files {
		if b.Len() > maxOutputBytes {
			b.WriteString("\n...[output truncated]")
			break
		}
		kind := ""
		base := strings.ToLower(f.FileName)
		switch {
		case strings.HasPrefix(base, "architecture") || strings.Contains(base, "design"):
			kind = " [architecture/design]"
		case strings.HasPrefix(base, "readme"):
			kind = " [readme]"
		case strings.HasPrefix(base, "contributing"):
			kind = " [contributing]"
		case strings.Contains(f.FileName, "/docs/") || strings.HasPrefix(f.FileName, "docs/"):
			kind = " [docs/]"
		}
		fmt.Fprintf(&b, "### %s / %s%s\n", f.Repository, f.FileName, kind)
		for _, m := range f.LineMatches {
			fmt.Fprintf(&b, "  L%d: %s\n", m.LineNumber, truncate(strings.TrimRight(string(m.Line), "\r\n"), 400))
		}
		b.WriteString("\n")
	}
	return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
}

// ---------------------------------------------------------------------------
// read_topic: 主题读穿（借鉴 Opyt sitting 的数据层——返回有序阅读清单，AI 客户端读穿）
// ---------------------------------------------------------------------------

// docTypeWeight 返回文档类型权重与标签（越高越优先读）
func docTypeWeight(fileName string) (float64, string) {
	base := strings.ToLower(fileName)
	switch {
	case strings.HasPrefix(base, "architecture") || strings.Contains(base, "design"):
		return 3, "architecture/design"
	case strings.Contains(fileName, "/docs/") || strings.HasPrefix(base, "docs/"):
		return 2, "docs/"
	case strings.HasPrefix(base, "contributing"):
		return 1.5, "contributing"
	case strings.HasPrefix(base, "readme"):
		return 1, "readme"
	}
	return 0.5, "other"
}

type topicDoc struct {
	repo    string
	stars   int64
	weight  float64
	kind    string
	path    string
	matches []string
}

func readTopicHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	topic, err := request.RequireString("topic")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'topic'"), nil
	}
	tokens := tokenize(topic)
	if len(tokens) == 0 {
		return mcp.NewToolResultError("'topic' must contain at least one keyword"), nil
	}
	repo, _ := args["repo"].(string)
	maxDocs := getArgInt(args, "max_docs", 20)
	if maxDocs <= 0 {
		maxDocs = 20
	}

	// repo star 映射（来自 projects.json）
	starOf := map[string]int64{}
	for _, p := range loadProjects() {
		starOf[p.DirName] = p.Stars
		if p.FullName != "" {
			starOf[strings.ReplaceAll(p.FullName, "/", "__")] = p.Stars
		}
	}

	// zoekt 查询: [repo:x] file:docs (kw1|kw2|...)
	quoted := make([]string, len(tokens))
	for i, t := range tokens {
		quoted[i] = quoteMeta(t)
	}
	alt := "(" + strings.Join(quoted, "|") + ")"
	var parts []string
	if strings.TrimSpace(repo) != "" {
		if strings.Contains(repo, ":") {
			parts = append(parts, repo)
		} else {
			parts = append(parts, "repo:"+repo)
		}
	}
	parts = append(parts, `file:\.(md|markdown|rst|adoc)$`, alt)

	resp, err := zoektSearch(strings.Join(parts, " "), &zoektOpts{MaxDocDisplayCount: 200})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	// 收集去重文档
	docs := []topicDoc{}
	seen := map[string]bool{}
	for _, f := range resp.Result.Files {
		key := f.Repository + "/" + f.FileName
		if seen[key] {
			continue
		}
		seen[key] = true
		d := topicDoc{repo: f.Repository, stars: starOf[f.Repository], path: f.FileName}
		d.weight, d.kind = docTypeWeight(f.FileName)
		for _, m := range f.LineMatches {
			if len(d.matches) < 5 { // 每文档最多 5 条命中行
				d.matches = append(d.matches, fmt.Sprintf("L%d: %s",
					m.LineNumber, truncate(strings.TrimRight(string(m.Line), "\r\n"), 200)))
			}
		}
		docs = append(docs, d)
	}

	var b strings.Builder

	if len(docs) == 0 {
		// 零命中分支：检查代码命中（gaps — 有代码无文档）
		var codeParts []string
		if strings.TrimSpace(repo) != "" {
			codeParts = append(codeParts, "repo:"+repo)
		}
		codeParts = append(codeParts, alt)
		codeResp, cerr := zoektSearch(strings.Join(codeParts, " "), &zoektOpts{MaxDocDisplayCount: 50})
		if cerr == nil && len(codeResp.Result.Files) > 0 {
			repoSet := map[string]bool{}
			for _, f := range codeResp.Result.Files {
				repoSet[f.Repository] = true
			}
			fmt.Fprintf(&b, "topic '%s': 0 documents matched, but code matches exist in %d repos (%d files).\n",
				topic, len(repoSet), len(codeResp.Result.Files))
			b.WriteString("This topic has implementations but no dedicated docs in the collection. Use search_code to explore the implementations directly.\n")
			for r := range repoSet {
				fmt.Fprintf(&b, "  - %s\n", r)
			}
			return mcp.NewToolResultText(b.String()), nil
		}
		// 代码也无命中 —— Zero hits is an answer
		total := 0
		if lr, lerr := zoektList("repo:.*"); lerr == nil {
			total = len(lr.List.Repos)
		}
		fmt.Fprintf(&b, "topic '%s': 0 documents and 0 code matches in %d indexed repositories.\n", topic, total)
		b.WriteString("Zero hits is an answer: no project in this collection covers the topic. Consider find_projects for related domains, or add suitable repos to the collection.")
		return mcp.NewToolResultText(b.String()), nil
	}

	// 排序: 仓库 star ↓ → 文档类型权重 ↓ → 路径 ↑
	sort.Slice(docs, func(i, j int) bool {
		if docs[i].stars != docs[j].stars {
			return docs[i].stars > docs[j].stars
		}
		if docs[i].weight != docs[j].weight {
			return docs[i].weight > docs[j].weight
		}
		return docs[i].path < docs[j].path
	})
	if len(docs) > maxDocs {
		docs = docs[:maxDocs]
	}

	repoSet := map[string]bool{}
	for _, d := range docs {
		repoSet[d.repo] = true
	}
	fmt.Fprintf(&b, "topic: %s | %d documents in %d repos | ordered reading list (repo stars desc, doc type: architecture/design > docs/ > readme)\n\n",
		topic, len(docs), len(repoSet))

	for i, d := range docs {
		fmt.Fprintf(&b, "[%d] %s (%s) - %s\n", i+1, d.repo, humanStars(d.stars), d.kind)
		fmt.Fprintf(&b, "    path: %s\n", d.path)
		for _, m := range d.matches {
			fmt.Fprintf(&b, "    %s\n", m)
		}
		fmt.Fprintf(&b, "    read: get_file(repo=\"%s\", path=\"%s\")\n\n", d.repo, d.path)
	}

	b.WriteString("reading order note: walk the list in order; compare architecture/design docs across repos to see how each project approaches the topic; READMEs give overviews.")
	return mcp.NewToolResultText(strings.TrimRight(b.String(), "\n")), nil
}

func listReposHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.GetArguments()
	filter := ""
	if v, ok := args["query"].(string); ok {
		filter = strings.TrimSpace(v)
	}

	q := "repo:.*"
	if filter != "" {
		// 支持 "gin" 或 "repo:gin" 两种写法
		if strings.Contains(filter, ":") {
			q = filter
		} else {
			q = "repo:" + filter
		}
	}

	resp, err := zoektList(q)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	repos := resp.List.Repos
	if len(repos) == 0 {
		return mcp.NewToolResultError(fmt.Sprintf("no repositories found for filter '%s'. Call this tool without parameters to list all repositories.", filter)), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "total %d indexed repositories (filter: %s)\n\n", len(repos), q)
	for _, r := range repos {
		commitDate := r.Repository.LatestCommitDate
		if len(commitDate) >= 10 {
			commitDate = commitDate[:10]
		}
		fmt.Fprintf(&b, "- %s | %d files | %.1f MB | latest commit: %s\n",
			r.Repository.Name, r.Stats.Documents,
			float64(r.Stats.ContentBytes)/(1024*1024), commitDate)
	}
	return mcp.NewToolResultText(b.String()), nil
}

func getFileHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	repo, err := request.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'repo'"), nil
	}
	path, err := request.RequireString("path")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'path'"), nil
	}
	start := getArgInt(request.GetArguments(), "start", 0)
	end := getArgInt(request.GetArguments(), "end", 0)

	q := fmt.Sprintf("repo:^%s$ file:^%s$", quoteMeta(strings.TrimSpace(repo)), quoteMeta(strings.TrimSpace(path)))
	resp, err := zoektSearch(q, &zoektOpts{Whole: true, MaxDocDisplayCount: 1})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(resp.Result.Files) == 0 {
		return mcp.NewToolResultError(fmt.Sprintf(
			"file '%s' not found in repo '%s'. Use list_repos to get valid repo names, or search_code with 'file:%s' to find the exact path.",
			path, repo, path)), nil
	}

	f := resp.Result.Files[0]
	content := string(f.Content)

	// 行范围模式（1-based、含端点；仅给 start 则读到文件尾）：按需读取，节省上下文
	if start > 0 {
		lines := strings.Split(content, "\n")
		total := len(lines)
		s := start - 1
		if s > total {
			s = total
		}
		e := total
		if end > 0 {
			e = end
			if e > total {
				e = total
			}
		}
		if e < s {
			e = s
		}
		header := fmt.Sprintf("repo: %s | path: %s | language: %s | lines %d-%d of %d\n\n",
			f.Repository, f.FileName, f.Language, s+1, s+len(lines[s:e]), total)
		return mcp.NewToolResultText(header + strings.Join(lines[s:e], "\n")), nil
	}

	if len(content) > maxOutputBytes {
		content = content[:maxOutputBytes] + "\n...[file truncated, total size: " +
			strconv.Itoa(len(f.Content)) + " bytes]"
	}
	header := fmt.Sprintf("repo: %s | path: %s | language: %s | %d bytes\n\n", f.Repository, f.FileName, f.Language, len(f.Content))
	return mcp.NewToolResultText(header + content), nil
}

// ---------------------------------------------------------------------------
// file_outline: 文件符号大纲（省 token 的读文件前哨）
// 主路径 = 图谱 tree-sitter 符号；图谱未收录该文件时回退语言感知正则
// ---------------------------------------------------------------------------

type graphFileSymbolsResp struct {
	Symbols []struct {
		Repo string `json:"repo"`
		File string `json:"file"`
		Line int    `json:"line"`
		Kind string `json:"kind"`
		Lang string `json:"lang"`
		Name string `json:"name"`
	} `json:"symbols"`
	Count int `json:"count"`
}

func fileOutlineHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	repo, err := request.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'repo'"), nil
	}
	path, err := request.RequireString("path")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'path'"), nil
	}
	repo = strings.TrimSpace(repo)
	path = strings.TrimSpace(path)

	// 主路径：图谱 tree-sitter 符号（精确行号与类型）
	var gsyms graphFileSymbolsResp
	if err := graphGet("/graph/api/file_symbols?repo="+urlQueryEscape(repo)+"&file="+urlQueryEscape(path), &gsyms); err == nil && gsyms.Count > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "outline of %s/%s (tree-sitter, %d symbols):\n\n", repo, path, gsyms.Count)
		for _, s := range gsyms.Symbols {
			fmt.Fprintf(&b, "L%-6d %-9s %s\n", s.Line, s.Kind, s.Name)
		}
		b.WriteString("\nUse get_file with start/end to read the section around a symbol.")
		return mcp.NewToolResultText(b.String()), nil
	}

	// 回退：全文拉取 + 语言感知正则大纲
	q := fmt.Sprintf("repo:^%s$ file:^%s$", quoteMeta(repo), quoteMeta(path))
	resp, err := zoektSearch(q, &zoektOpts{Whole: true, MaxDocDisplayCount: 1})
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(resp.Result.Files) == 0 {
		return mcp.NewToolResultError(fmt.Sprintf("file '%s' not found in repo '%s'", path, repo)), nil
	}
	f := resp.Result.Files[0]
	content := string(f.Content)
	if len(content) > maxOutputBytes {
		return mcp.NewToolResultError("file too large for regex outline, and the code graph has no symbols for it; use get_file with start/end instead"), nil
	}
	ol := regexOutline(f.FileName, content)
	if len(ol) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf(
			"outline of %s/%s: no recognizable symbols (code graph has no tree-sitter symbols for this file either).", repo, path)), nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "outline of %s/%s (regex fallback, %d symbols):\n\n", repo, path, len(ol))
	for _, e := range ol {
		fmt.Fprintf(&b, "L%-6d %-9s %s\n", e.line, e.kind, e.name)
	}
	b.WriteString("\nUse get_file with start/end to read the section around a symbol.")
	return mcp.NewToolResultText(b.String()), nil
}

type outlineEntry struct {
	line int
	kind string
	name string
}

type outlinePat struct {
	re   *regexp.Regexp
	kind string
}

var outlinePatCache = map[string][]outlinePat{}

// outlinePatterns 按文件扩展名给出一组"定义行"识别模式（命中组最后一项为符号名）
func outlinePatterns(filename string) []outlinePat {
	if c, ok := outlinePatCache[filename]; ok {
		return c
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(filename), "."))
	mk := func(kind, pattern string) outlinePat { return outlinePat{regexp.MustCompile(pattern), kind} }
	var ps []outlinePat
	switch ext {
	case "py":
		ps = []outlinePat{
			mk("def", `^\s*(?:async\s+)?def\s+([A-Za-z_]\w*)`),
			mk("class", `^\s*class\s+([A-Za-z_]\w*)`),
		}
	case "js", "ts", "tsx", "jsx", "mjs", "cjs", "mts", "cts":
		ps = []outlinePat{
			mk("func", `^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)`),
			mk("class", `^\s*(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`),
			mk("fn", `^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?(?:function|\([^)]*\)\s*=>|[A-Za-z_$][\w$]*\s*=>)`),
		}
	case "go":
		ps = []outlinePat{
			mk("func", `^func\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)\s*\(`),
			mk("type", `^type\s+([A-Za-z_]\w*)\s+`),
		}
	case "rs":
		ps = []outlinePat{
			mk("fn", `^\s*(?:pub(?:\([^)]*\))?\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?fn\s+([A-Za-z_]\w*)`),
			mk("struct", `^\s*(?:pub(?:\([^)]*\))?\s+)?struct\s+([A-Za-z_]\w*)`),
			mk("enum", `^\s*(?:pub(?:\([^)]*\))?\s+)?enum\s+([A-Za-z_]\w*)`),
			mk("trait", `^\s*(?:pub(?:\([^)]*\))?\s+)?trait\s+([A-Za-z_]\w*)`),
			mk("impl", `^\s*impl(?:<[^>]*>)?\s+(?:\w+\s+for\s+)?([A-Za-z_]\w*)`),
		}
	case "java", "kt", "scala", "cs":
		ps = []outlinePat{
			mk("class", `^\s*(?:public\s+|private\s+|protected\s+)?(?:static\s+)?(?:final\s+)?(?:abstract\s+)?class\s+([A-Za-z_]\w*)`),
			mk("interface", `^\s*(?:public\s+)?interface\s+([A-Za-z_]\w*)`),
		}
	case "md", "mdx":
		ps = []outlinePat{mk("h", `^#{1,3}\s+(.+)`)}
	}
	outlinePatCache[filename] = ps
	return ps
}

func regexOutline(filename, content string) []outlineEntry {
	pats := outlinePatterns(filename)
	if len(pats) == 0 {
		return nil
	}
	var out []outlineEntry
	for i, ln := range strings.Split(content, "\n") {
		if len(out) >= 200 {
			break
		}
		for _, p := range pats {
			m := p.re.FindStringSubmatch(ln)
			if m != nil {
				if name := m[len(m)-1]; name != "" {
					out = append(out, outlineEntry{i + 1, p.kind, name})
				}
				break
			}
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// 代码图谱工具（依赖 zoekt-graph 服务，GRAPH_URL 环境变量配置）
// ---------------------------------------------------------------------------

// graphGet 调用 zoekt-graph HTTP API 并返回解析后的 JSON
func graphGet(path string, out any) error {
	if graphBase == "" {
		return fmt.Errorf("code graph service not configured (set GRAPH_URL env)")
	}
	resp, err := httpClient.Get(graphBase + path)
	if err != nil {
		return fmt.Errorf("graph service unreachable: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("graph service returned HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

type graphSymbol struct {
	Repo string `json:"repo"`
	File string `json:"file"`
	Line int    `json:"line"`
	Kind string `json:"kind"`
	Lang string `json:"lang"`
	Name string `json:"name"`
}

type graphCallersResp struct {
	Callers []struct {
		Repo   string `json:"repo"`
		File   string `json:"file"`
		Line   int    `json:"line"`
		Caller string `json:"caller"`
		Callee string `json:"callee"`
	} `json:"callers"`
	Count int `json:"count"`
}

type graphCalleesResp struct {
	Callees []struct {
		Callee string `json:"callee"`
		Count  int    `json:"count"`
		Repo   string `json:"repo"`
		File   string `json:"file"`
	} `json:"callees"`
	Count int `json:"count"`
}

func findCallersHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	name, err := request.RequireString("name")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'name'"), nil
	}
	repo, err := request.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'repo': 函数查询锁定在单个项目内。先用 find_projects 找到相关项目，再进入该项目查询调用关系"), nil
	}

	var out graphCallersResp
	url := graphBase + "/graph/api/callers?name=" + urlQueryEscape(name) + "&repo=" + urlQueryEscape(repo) + "&limit=50"
	if err := graphGet(url[len(graphBase):], &out); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "symbol '%s' is called %d times in %s (showing up to 50)\n\n", name, out.Count, repo)
	if len(out.Callers) == 0 {
		b.WriteString("No callers found in this repo (the symbol may live in another repo, or the name is misspelled).")
		return mcp.NewToolResultText(b.String()), nil
	}
	for _, c := range out.Callers {
		fmt.Fprintf(&b, "%s() -> %s()  @ %s %s:%d\n",
			c.Caller, c.Callee, c.Repo, c.File, c.Line)
	}
	return mcp.NewToolResultText(b.String()), nil
}

func findCalleesHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	name, err := request.RequireString("name")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'name'"), nil
	}
	repo, err := request.RequireString("repo")
	if err != nil {
		return mcp.NewToolResultError("missing required parameter 'repo': 函数查询锁定在单个项目内。先用 find_projects 找到相关项目，再进入该项目查询调用关系"), nil
	}

	var out graphCalleesResp
	url := graphBase + "/graph/api/callees?name=" + urlQueryEscape(name) + "&repo=" + urlQueryEscape(repo) + "&limit=50"
	if err := graphGet(url[len(graphBase):], &out); err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}

	var b strings.Builder
	fmt.Fprintf(&b, "symbol '%s' calls %d distinct targets in %s\n\n", name, out.Count, repo)
	if len(out.Callees) == 0 {
		b.WriteString("No callees found in this repo (may be a leaf function or the symbol lives in another repo).")
		return mcp.NewToolResultText(b.String()), nil
	}
	for _, c := range out.Callees {
		fmt.Fprintf(&b, "%s() -> %s()  x%d  (e.g. %s %s)\n",
			name, c.Callee, c.Count, c.Repo, c.File)
	}
	return mcp.NewToolResultText(b.String()), nil
}

func urlQueryEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '-', r == '_', r == '.', r == '~':
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "%%%02X", r)
		}
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// find_projects: 项目发现（基于 data/projects.json 摘要索引）
// ---------------------------------------------------------------------------

type projectEntry struct {
	FullName      string   `json:"full_name"`
	DirName       string   `json:"dir_name"`
	Language      string   `json:"language"`
	Stars         int64    `json:"stars"`
	Topics        []string `json:"topics"`
	License       string   `json:"license"`
	Description   string   `json:"description"`
	ReadmeExcerpt string   `json:"readme_excerpt"`
	Sections      []string `json:"sections"`
}

var (
	projectsMu    sync.Mutex
	projectsList  []projectEntry
	projectsMtime time.Time
)

// loadProjects 加载 projects.json（按 mtime 热加载，无需重启服务）。
// 路径来自环境变量 PROJECTS_INDEX，默认使用当前目录下的 data/projects.json。
func loadProjects() []projectEntry {
	projectsMu.Lock()
	defer projectsMu.Unlock()

	path := os.Getenv("PROJECTS_INDEX")
	if path == "" {
		if _, err := os.Stat("data/projects.json"); err == nil {
			path = "data/projects.json"
		}
	}
	if path == "" {
		return nil
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if projectsList != nil && !st.ModTime().After(projectsMtime) {
		return projectsList
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var list []projectEntry
	if json.Unmarshal(data, &list) == nil && len(list) > 0 {
		projectsList, projectsMtime = list, st.ModTime()
	}
	return projectsList
}

// tokenize 把查询拆成小写词元（按空格/连字符/下划线）
func tokenize(s string) []string {
	lo := strings.ToLower(s)
	out := []string{}
	for _, w := range strings.FieldsFunc(lo, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '-' || r == '_' || r == '/'
	}) {
		if len(w) >= 2 {
			out = append(out, w)
		}
	}
	return out
}

func containsFold(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), needle)
}

// scoreProject 对单个项目按词元评分，返回 (分数, 命中原因列表)
func scoreProject(p *projectEntry, tokens []string) (float64, []string) {
	var score float64
	reasons := map[string]bool{}
	for _, t := range tokens {
		hit := false
		if containsFold(p.FullName, t) {
			score += 6
			reasons["name"] = true
			hit = true
		}
		for _, tp := range p.Topics {
			if strings.ToLower(tp) == t {
				score += 4
				reasons["topics"] = true
				hit = true
			}
		}
		if containsFold(p.Description, t) {
			score += 3
			reasons["description"] = true
			hit = true
		}
		for _, sec := range p.Sections {
			if containsFold(sec, t) {
				score += 2
				reasons["readme sections"] = true
				hit = true
				break
			}
		}
		if containsFold(p.ReadmeExcerpt, t) {
			score += 1
			reasons["readme content"] = true
			hit = true
		}
		_ = hit
	}
	if score == 0 {
		return 0, nil
	}
	// 热度加成：同匹配分下 star 高的优先
	score = score*10 + math.Log10(float64(p.Stars)+1)
	keys := make([]string, 0, len(reasons))
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return score, keys
}

func findProjectsHandler(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	projects := loadProjects()
	if len(projects) == 0 {
		return mcp.NewToolResultError(
			"project index not loaded. Generate it with 'python3 scripts/build_project_index.py' "+
				"and/or set PROJECTS_INDEX env var."), nil
	}

	args := request.GetArguments()
	query, _ := args["query"].(string)
	language, _ := args["language"].(string)
	topic, _ := args["topic"].(string)
	limit := 10
	if v, ok := args["limit"].(float64); ok && v > 0 && v <= 50 {
		limit = int(v)
	}

	type scored struct {
		p       *projectEntry
		score   float64
		reasons []string
	}
	var results []scored
	langLo := strings.ToLower(language)
	for i := range projects {
		p := &projects[i]
		if langLo != "" && !containsFold(p.Language, langLo) {
			continue
		}
		if topic != "" {
			found := false
			for _, tp := range p.Topics {
				if containsFold(tp, topic) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		if query == "" {
			// 无关键词：按热度推荐（可配合 language/topic 过滤）
			results = append(results, scored{p, float64(p.Stars), nil})
			continue
		}
		if s, r := scoreProject(p, tokenize(query)); s > 0 {
			results = append(results, scored{p, s, r})
		}
	}

	sort.Slice(results, func(i, j int) bool { return results[i].score > results[j].score })
	if len(results) > limit {
		results = results[:limit]
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Found %d matching projects (out of %d indexed)", len(results), len(projects))
	if langLo != "" || topic != "" || query != "" {
		fmt.Fprintf(&b, " for filter")
		if query != "" {
			fmt.Fprintf(&b, " query='%s'", query)
		}
		if langLo != "" {
			fmt.Fprintf(&b, " language=%s", language)
		}
		if topic != "" {
			fmt.Fprintf(&b, " topic=%s", topic)
		}
	}
	b.WriteString("\n\n")
	if len(results) == 0 {
		b.WriteString("No projects matched. Try fewer/different keywords, or omit query to browse by stars.")
		return mcp.NewToolResultText(b.String()), nil
	}
	for i, r := range results {
		p := r.p
		fmt.Fprintf(&b, "%d. %s  (%s, ★%s, %s)\n", i+1, p.FullName, p.Language, humanStars(p.Stars), orNA(p.License))
		if p.Description != "" {
			fmt.Fprintf(&b, "   %s\n", truncate(p.Description, 140))
		}
		if len(p.Topics) > 0 {
			fmt.Fprintf(&b, "   Topics: %s\n", strings.Join(firstN(p.Topics, 6), ", "))
		}
		if r.reasons != nil {
			fmt.Fprintf(&b, "   Matched: %s\n", strings.Join(r.reasons, ", "))
		}
		fmt.Fprintf(&b, "   Repo dir: %s (use search_code/get_file with 'repo:%s')\n", p.DirName, p.DirName)
	}
	b.WriteString("\nNext steps: use search_code with 'repo:<dir_name>' to explore the code, get_file to read files.")
	return mcp.NewToolResultText(b.String()), nil
}

func humanStars(s int64) string {
	switch {
	case s >= 1000:
		return fmt.Sprintf("%.1fk", float64(s)/1000)
	default:
		return fmt.Sprintf("%d", s)
	}
}

func orNA(s string) string {
	if s == "" {
		return "license N/A"
	}
	return s
}

func firstN(ss []string, n int) []string {
	if len(ss) <= n {
		return ss
	}
	return ss[:n]
}


// ---------------------------------------------------------------------------
// main: 组装服务器与传输
// ---------------------------------------------------------------------------

func newServer() *server.MCPServer {
	s := server.NewMCPServer("reporeef", version,
		server.WithToolCapabilities(false),
		server.WithInstructions(
			"RepoReef reference search for a curated collection of high-quality open-source projects "+
				"(GitHub top projects across languages/domains). "+
				"Recommended workflow: 1) find_projects to discover which repos fit your task "+
				"(matches README/description/topics, e.g. query='async rpc framework'); "+
				"2) search_docs to find design approaches and architecture notes (docs only) "+
					"or search_code to find reference implementations (supports zoekt syntax: sym:Symbol, "+
					"repo:name, lang:go, file:pattern, regex); "+
					"read_topic to walk a topic end-to-end with an ordered reading list; "+
				"3) find_callers/find_callees to explore how a function is used/implemented INSIDE one chosen repo "+
					"(repo param is required: the call graph is repo-locked, same-name symbols in other repos are different functions); "+
				"4) get_file to read a specific file (use file_outline first for long files, then get_file with start/end), "+
					"search results are RRF-ranked by zoekt + symbol-definition + repo-stars."),
	)

	// search_code
	s.AddTool(mcp.NewTool("search_code",
		mcp.WithDescription(
			"Search code across all indexed open-source repositories using the zoekt engine. "+
				"Supports literal text, regular expressions, and zoekt query syntax: "+
				"'sym:FunctionName' (find symbol definitions), 'repo:name pattern' (scope to repo), "+
				"'lang:go pattern' (scope to language), 'file:xxx' (file name filter). "+
				"Returns matched lines with repository, file path and line numbers."),
		mcp.WithString("query", mcp.Required(),
			mcp.Description("Search query. Examples: 'sym:ParseConfig', 'repo:gin-gonic__gin context.WithTimeout', 'lang:rust \"async fn\", 'file:main.go argv'")),
		mcp.WithNumber("max_results",
			mcp.Description("Maximum number of files to return (default 20)")),
	), tracked("search_code", searchCodeHandler))

	// search_docs (文档/方案搜索)
	s.AddTool(mcp.NewTool("search_docs",
		mcp.WithDescription(
			"Search design docs and architecture notes across all indexed projects - READMEs, "+
				"ARCHITECTURE.md, DESIGN.md, docs/ directories (markdown/rst/adoc files only). "+
				"Use this to find design approaches, architecture rationale and how-to guides "+
				"(as opposed to search_code which finds implementations). "+
				"Omit query to browse all docs of a repo (pass repo=), e.g. to study how a project is structured."),
		mcp.WithString("query",
			mcp.Description("Free-form keywords, e.g. 'rate limiting strategy', 'CQRS event sourcing'")),
		mcp.WithString("repo",
			mcp.Description("Optional repo filter, e.g. 'etcd-io__etcd' or 'repo:grpc'")),
		mcp.WithString("path",
			mcp.Description("Optional file path pattern instead of default doc extensions, e.g. 'docs/architecture', 'ARCHITECTURE'")),
		mcp.WithNumber("max_results",
			mcp.Description("Maximum files to return (default 20)")),
	), tracked("search_docs", searchDocsHandler))

	// read_topic (主题读穿)
	s.AddTool(mcp.NewTool("read_topic",
		mcp.WithDescription(
			"Read a topic end-to-end: collects ALL documents (README/ARCHITECTURE/DESIGN/docs/) matching the topic "+
				"across repos and returns an ORDERED reading list (repo popularity desc, then doc type: "+
				"architecture/design > docs/ > readme). Unlike search_docs which returns the best few matches, "+
				"this organizes the full material so you can walk through it with get_file and compare how "+
				"different projects approach the same topic. Zero hits is an answer too: reports whether the topic "+
				"exists in code but lacks docs (use search_code then), or is absent from the collection entirely."),
		mcp.WithString("topic", mcp.Required(),
			mcp.Description("Topic keywords, e.g. 'rate limiting', 'CRDT', 'event sourcing'")),
		mcp.WithString("repo",
			mcp.Description("Optional repo filter, e.g. 'etcd-io__etcd'")),
		mcp.WithNumber("max_docs",
			mcp.Description("Maximum documents in the reading list (default 20)")),
	), tracked("read_topic", readTopicHandler))

	// list_repos
	s.AddTool(mcp.NewTool("list_repos",
		mcp.WithDescription(
			"List indexed repositories with file count and size. Optionally filter by name substring "+
				"(e.g. 'gin', 'rust', 'kubernetes'). Repository names are in 'owner__repo' format."),
		mcp.WithString("query",
			mcp.Description("Optional repo name filter (substring or zoekt 'repo:' expression)")),
	), tracked("list_repos", listReposHandler))

	// get_file
	s.AddTool(mcp.NewTool("get_file",
		mcp.WithDescription(
			"Get the content of a file from an indexed repository. "+
				"Reads the whole file by default; pass 'start'/'end' (1-based, inclusive) to read a line range "+
				"and save context — use file_outline first to pick the range around a symbol. "+
				"Use list_repos for valid repo names ('owner__repo' format) and search_code to find file paths."),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Repository name in 'owner__repo' format, e.g. 'gin-gonic__gin'")),
		mcp.WithString("path", mcp.Required(),
			mcp.Description("File path relative to repo root, e.g. 'gin.go' or 'internal/trace/trace.go'")),
		mcp.WithNumber("start",
			mcp.Description("Optional first line to read (1-based); omitted = read from line 1")),
		mcp.WithNumber("end",
			mcp.Description("Optional last line to read (inclusive); omitted = read to end of file")),
	), tracked("get_file", getFileHandler))

	// file_outline
	s.AddTool(mcp.NewTool("file_outline",
		mcp.WithDescription(
			"Get a compact symbol outline of a file (definitions with line numbers and kinds) — "+
				"much cheaper than reading the whole file. Sources: tree-sitter symbols from the code graph "+
				"when available, language-aware regex otherwise. Follow up with get_file start/end around a symbol. "+
				"Recommended before get_file for any file longer than ~200 lines."),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Repository name in 'owner__repo' format")),
		mcp.WithString("path", mcp.Required(),
			mcp.Description("File path relative to repo root")),
	), tracked("file_outline", fileOutlineHandler))

	// find_callers (代码图谱，项目内)
	s.AddTool(mcp.NewTool("find_callers",
		mcp.WithDescription(
			"Within ONE repository, find who calls a given function/method (tree-sitter based call graph). "+
				"Answers 'which code in this project uses function X'. "+
				"Workflow: use find_projects FIRST to locate relevant repositories, then query the call graph "+
				"inside one chosen repo. Cross-repo symbol lookup by name is NOT supported "+
				"(the same name in different repos means different functions)."),
		mcp.WithString("name", mcp.Required(),
			mcp.Description("Symbol name (function/method), e.g. 'NewEngine'")),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Repository scope in 'owner__repo' format, e.g. 'gin-gonic__gin' (REQUIRED: queries are repo-locked)")),
	), tracked("find_callers", findCallersHandler))

	// find_callees (代码图谱，项目内)
	s.AddTool(mcp.NewTool("find_callees",
		mcp.WithDescription(
			"Within ONE repository, find what a given function/method calls (tree-sitter based call graph). "+
				"Answers 'how does function X work inside this project'. "+
				"Workflow: use find_projects FIRST to locate relevant repositories, then query the call graph "+
				"inside one chosen repo."),
		mcp.WithString("name", mcp.Required(),
			mcp.Description("Symbol name (function/method), e.g. 'NewEngine'")),
		mcp.WithString("repo", mcp.Required(),
			mcp.Description("Repository scope in 'owner__repo' format (REQUIRED: queries are repo-locked)")),
	), tracked("find_callees", findCalleesHandler))

	// find_projects (项目发现)
	s.AddTool(mcp.NewTool("find_projects",
		mcp.WithDescription(
			"Discover suitable reference projects from the indexed collection by matching keywords "+
				"against project metadata and README content. Use this FIRST when you need reference "+
				"implementations for a task (e.g. 'async rpc framework', 'csv parser', 'web auth middleware'), "+
				"then use search_code/get_file to dive into the matched repos. "+
				"Omit query to browse top-starred projects, optionally filtered by language/topic."),
		mcp.WithString("query",
			mcp.Description("Free-form keywords, e.g. 'distributed key value store', 'restful api framework'")),
		mcp.WithString("language",
			mcp.Description("Optional language filter, e.g. 'go', 'python', 'rust'")),
		mcp.WithString("topic",
			mcp.Description("Optional GitHub topic filter, e.g. 'web-framework', 'database'")),
		mcp.WithNumber("limit",
			mcp.Description("Maximum projects to return (default 10, max 50)")),
	), tracked("find_projects", findProjectsHandler))

	return s
}

func main() {
	zoektBase = os.Getenv("ZOEKT_URL")
	if zoektBase == "" {
		zoektBase = "http://localhost:6070"
	}
	zoektBase = strings.TrimRight(zoektBase, "/")

	graphBase = os.Getenv("GRAPH_URL")
	if graphBase == "" {
		graphBase = "http://localhost:6110"
	}
	graphBase = strings.TrimRight(graphBase, "/")

	s := newServer()

	if addr := os.Getenv("ZOEKT_MCP_HTTP_ADDR"); addr != "" {
		// Streamable HTTP 模式（团队共享）。无状态模式：请求互相独立，
		// 无需粘性会话，便于负载均衡和简单客户端接入。
		// 自定义 mux: /mcp 走 MCP 协议，/metrics 提供运行指标（前端监控用）。
		httpSrv := server.NewStreamableHTTPServer(s,
			server.WithEndpointPath("/mcp"),
			server.WithStateLess(true))
		mux := http.NewServeMux()
		mux.Handle("/mcp", httpSrv)
		mux.HandleFunc("/metrics", metricsHandler)
		fmt.Fprintf(os.Stderr, "zoekt-mcp %s listening on http://%s/mcp (+/metrics) (zoekt: %s)\n", version, addr, zoektBase)
		if err := http.ListenAndServe(addr, mux); err != nil {
			fmt.Fprintf(os.Stderr, "http server error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	// stdio 模式（客户端子进程拉起）
	if err := server.ServeStdio(s); err != nil {
		fmt.Fprintf(os.Stderr, "stdio server error: %v\n", err)
		os.Exit(1)
	}
}
