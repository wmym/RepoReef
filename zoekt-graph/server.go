package main

// server.go: 图查询 HTTP API (:6110)
//
// 函数级查询锁定在项目（仓库）内：跨项目按名字聚合无意义（同名不同函数）。
// 标准交互: 先 /search 定位符号定义位置 → 选定 repo 后查 callers/callees。
//
//   GET /healthz
//   GET /graph/api/search?name=ParseConfig[&limit=20]   符号定义位置（精确，无则模糊）
//   GET /graph/api/callers?name=X&repo=R                谁调用了 X（repo 必填）
//   GET /graph/api/callees?name=X&repo=R                X 调用了谁（repo 必填）
//   GET /graph/api/stats                                构建统计

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

func serve(dbPath, addr string) error {
	db, err := openDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	go queryStats(db) // 后台预热统计缓存（首次全表扫描可能耗时 1 分钟）

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.Write([]byte("ok"))
	})

	mux.HandleFunc("/graph/api/search", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		limit := intParam(r, "limit", 50)
		if name == "" {
			httpError(w, "missing 'name'")
			return
		}
		var syms []Symbol
		var err error
		if len(name) > 1 && name != "%" && !containsAny(name, "%_") {
			syms, err = querySymbols(db, name, limit)
			if len(syms) == 0 { // 精确无结果时模糊匹配
				syms, err = searchSymbols(db, name+"%", limit)
			}
		} else {
			syms, err = searchSymbols(db, name, limit)
		}
		if err != nil {
			httpError(w, err.Error())
			return
		}
		writeJSON(w, map[string]any{"symbols": syms, "count": len(syms)})
	})

	// 按文件查符号（file_outline 主路径）：该文件全部符号定义，按行号排序
	mux.HandleFunc("/graph/api/file_symbols", func(w http.ResponseWriter, r *http.Request) {
		repo := r.URL.Query().Get("repo")
		file := r.URL.Query().Get("file")
		if repo == "" || file == "" {
			httpError(w, "missing 'repo' or 'file'")
			return
		}
		syms, err := queryFileSymbols(db, repo, file, intParam(r, "limit", 200))
		if err != nil {
			httpError(w, err.Error())
			return
		}
		writeJSON(w, map[string]any{"symbols": syms, "count": len(syms)})
	})

	// 仓库核心结构地图（repo-map）：按被调用度排序的本仓符号（过滤外部函数噪音）
	mux.HandleFunc("/graph/api/repo_map", func(w http.ResponseWriter, r *http.Request) {
		repo := r.URL.Query().Get("repo")
		if repo == "" {
			httpError(w, "missing 'repo'")
			return
		}
		m, err := queryRepoMap(db, repo, intParam(r, "limit", 40))
		if err != nil {
			httpError(w, err.Error())
			return
		}
		writeJSON(w, map[string]any{"repo": repo, "symbols": m, "count": len(m)})
	})

	mux.HandleFunc("/graph/api/callers", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		repo := r.URL.Query().Get("repo")
		if name == "" {
			httpError(w, "missing 'name'")
			return
		}
		if repo == "" {
			httpError(w, "missing 'repo': 函数查询已锁定项目内（跨项目同名聚合无意义）。先用 /graph/api/search?name= 定位定义所在仓库")
			return
		}
		rows, err := queryCallers(db, name, repo, intParam(r, "limit", 200))
		if err != nil {
			httpError(w, err.Error())
			return
		}
		writeJSON(w, map[string]any{"callers": rows, "count": len(rows)})
	})

	mux.HandleFunc("/graph/api/callees", func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		repo := r.URL.Query().Get("repo")
		if name == "" {
			httpError(w, "missing 'name'")
			return
		}
		if repo == "" {
			httpError(w, "missing 'repo': 函数查询已锁定项目内（跨项目同名聚合无意义）。先用 /graph/api/search?name= 定位定义所在仓库")
			return
		}
		rows, err := queryCallees(db, name, repo, intParam(r, "limit", 100))
		if err != nil {
			httpError(w, err.Error())
			return
		}
		writeJSON(w, map[string]any{"callees": rows, "count": len(rows)})
	})

	mux.HandleFunc("/graph/api/stats", func(w http.ResponseWriter, r *http.Request) {
		st, err := queryStats(db)
		if err != nil {
			httpError(w, err.Error())
			return
		}
		writeJSON(w, st)
	})

	fmt.Printf("zoekt-graph server listening on %s\n", addr)
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	return srv.ListenAndServe()
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(400)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func intParam(r *http.Request, key string, def int) int {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 1000 {
			return n
		}
	}
	return def
}

func containsAny(s string, chars string) bool {
	for _, c := range chars {
		for _, sc := range s {
			if sc == c {
				return true
			}
		}
	}
	return false
}
