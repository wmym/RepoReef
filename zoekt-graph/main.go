// zoekt-graph: 代码关系图谱构建与查询服务。
//
// 模式:
//   zoekt-graph build  -repos <dir> -db <path>   扫描仓库构建 SQLite 图谱
//   zoekt-graph serve  -db <path> [-addr :6110] 启动图查询 HTTP API
//
// 构建流程: tree-sitter 解析源码 → 提取符号定义/调用关系/导入依赖 → SQLite
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "用法: zoekt-graph <build|serve> [flags]")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "build":
		fs := flag.NewFlagSet("build", flag.ExitOnError)
		reposDir := fs.String("repos", "repos", "仓库根目录")
		dbPath := fs.String("db", "graph.db", "输出 SQLite 路径")
		repoFilter := fs.String("repo", "", "只处理该仓库（增量构建，按仓库 upsert，其余仓库不动）")
		fs.Parse(os.Args[2:])
		if err := build(*reposDir, *dbPath, *repoFilter); err != nil {
			fmt.Fprintln(os.Stderr, "构建失败:", err)
			os.Exit(1)
		}
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		dbPath := fs.String("db", "graph.db", "SQLite 路径")
		addr := fs.String("addr", ":6110", "监听地址")
		fs.Parse(os.Args[2:])
		if err := serve(*dbPath, *addr); err != nil {
			fmt.Fprintln(os.Stderr, "服务失败:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "未知模式:", os.Args[1])
		os.Exit(2)
	}
}

func build(reposDir, dbPath, repoFilter string) error {
	start := time.Now()
	compiled := compileLangs()
	if len(compiled) == 0 {
		return fmt.Errorf("没有可用的语言配置")
	}
	cl2ext := extToLang(compiled)
	supported := make([]string, 0, len(compiled))
	for _, cl := range compiled {
		supported = append(supported, cl.cfg.name)
	}
	fmt.Printf("语言支持: %s\n", strings.Join(supported, ", "))

	db, err := openDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	entries, err := os.ReadDir(reposDir)
	if err != nil {
		return err
	}

	if repoFilter != "" {
		filtered := entries[:0]
		for _, e := range entries {
			if e.IsDir() && e.Name() == repoFilter {
				filtered = append(filtered, e)
			}
		}
		if len(filtered) == 0 {
			return fmt.Errorf("仓库 %q 不存在于 %s", repoFilter, reposDir)
		}
		entries = filtered
		fmt.Printf("[incremental] 只处理 %s（其余仓库不动）\n", repoFilter)
	}

	total := len(entries)
	done, failed := 0, 0
	for i, e := range entries {
		if !e.IsDir() {
			continue
		}
		repoName := e.Name()
		repoPath := filepath.Join(reposDir, repoName)
		syms, calls, imports, err := extractRepo(cl2ext, repoName, repoPath)
		if err != nil {
			failed++
			fmt.Printf("[%d/%d] %s 提取失败: %v\n", i+1, total, repoName, err)
			continue
		}
		if err := insertRepo(db, repoName, syms, calls, imports); err != nil {
			failed++
			fmt.Printf("[%d/%d] %s 入库失败: %v\n", i+1, total, repoName, err)
			continue
		}
		done++
		if (i+1)%20 == 0 || i+1 == total {
			fmt.Printf("[%d/%d] %s: %d 符号 / %d 调用 / %d 导入 (累计耗时 %s)\n",
				i+1, total, repoName, len(syms), len(calls), len(imports), time.Since(start).Round(time.Second))
		}
	}

	setMeta(db, "built_at", start.Format(time.RFC3339))
	setMeta(db, "duration_sec", fmt.Sprintf("%d", int(time.Since(start).Seconds())))
	setMeta(db, "repos_ok", fmt.Sprintf("%d", done))
	setMeta(db, "repos_failed", fmt.Sprintf("%d", failed))

	// 失效持久化统计，强制 queryStats 全量重算（否则会读到上一轮的旧值）
	if _, err := db.Exec(`DELETE FROM meta WHERE k IN
	    ('stat_symbols','stat_calls','stat_imports','stat_repos','stat_langs')`); err != nil {
		fmt.Println("清理统计缓存失败:", err)
	}
	st, _ := queryStats(db)
	fmt.Printf("\n=== 构建完成 (%s) ===\n", time.Since(start).Round(time.Second))
	fmt.Printf("仓库: %v  符号: %v  调用: %v  导入: %v\n",
		st["repos"], st["symbols"], st["calls"], st["imports"])
	return nil
}
