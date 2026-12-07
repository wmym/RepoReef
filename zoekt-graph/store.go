package main

// store.go: SQLite 图存储（modernc.org/sqlite 纯 Go 驱动，无 cgo 依赖冲突）

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS symbols (
    id INTEGER PRIMARY KEY,
    repo TEXT NOT NULL,
    file TEXT NOT NULL,
    line INTEGER NOT NULL,
    kind TEXT NOT NULL,
    lang TEXT NOT NULL,
    name TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_symbols_name ON symbols(name);
CREATE INDEX IF NOT EXISTS idx_symbols_repo_name ON symbols(repo, name);
CREATE INDEX IF NOT EXISTS idx_symbols_file ON symbols(repo, file);

CREATE TABLE IF NOT EXISTS calls (
    id INTEGER PRIMARY KEY,
    repo TEXT NOT NULL,
    file TEXT NOT NULL,
    line INTEGER NOT NULL,
    caller TEXT NOT NULL,
    callee TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_calls_callee ON calls(repo, callee);
CREATE INDEX IF NOT EXISTS idx_calls_caller ON calls(repo, caller);

CREATE TABLE IF NOT EXISTS imports (
    id INTEGER PRIMARY KEY,
    repo TEXT NOT NULL,
    file TEXT NOT NULL,
    module TEXT NOT NULL,
    lang TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_imports_repo ON imports(repo);

CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT);
`

type Symbol struct {
	Repo string `json:"repo"`
	File string `json:"file"`
	Line int    `json:"line"`
	Kind string `json:"kind"`
	Lang string `json:"lang"`
	Name string `json:"name"`
}

type CallRow struct {
	Repo   string `json:"repo"`
	File   string `json:"file"`
	Line   int    `json:"line"`
	Caller string `json:"caller"`
	Callee string `json:"callee"`
}

type ImportRow struct {
	Repo   string `json:"repo"`
	File   string `json:"file"`
	Module string `json:"module"`
	Lang   string `json:"lang"`
}

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(10000)")
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return db, nil
}

// insertRepo 在一个事务内写入一个仓库的全部数据
func insertRepo(db *sql.DB, repo string, syms []Symbol, calls []CallRow, imports []ImportRow) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	del1, _ := tx.Prepare(`DELETE FROM symbols WHERE repo = ?`)
	if _, err := del1.Exec(repo); err != nil {
		return err
	}
	del2, _ := tx.Prepare(`DELETE FROM calls WHERE repo = ?`)
	if _, err := del2.Exec(repo); err != nil {
		return err
	}
	del3, _ := tx.Prepare(`DELETE FROM imports WHERE repo = ?`)
	if _, err := del3.Exec(repo); err != nil {
		return err
	}

	stSym, _ := tx.Prepare(`INSERT INTO symbols(repo,file,line,kind,lang,name) VALUES(?,?,?,?,?,?)`)
	for _, s := range syms {
		if _, err := stSym.Exec(s.Repo, s.File, s.Line, s.Kind, s.Lang, s.Name); err != nil {
			return err
		}
	}
	stCall, _ := tx.Prepare(`INSERT INTO calls(repo,file,line,caller,callee) VALUES(?,?,?,?,?)`)
	for _, c := range calls {
		if _, err := stCall.Exec(c.Repo, c.File, c.Line, c.Caller, c.Callee); err != nil {
			return err
		}
	}
	stImp, _ := tx.Prepare(`INSERT INTO imports(repo,file,module,lang) VALUES(?,?,?,?)`)
	for _, im := range imports {
		if _, err := stImp.Exec(im.Repo, im.File, im.Module, im.Lang); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func setMeta(db *sql.DB, k, v string) {
	_, _ = db.Exec(`INSERT INTO meta(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
}

// ---- 查询 ----

func querySymbols(db *sql.DB, name string, limit int) ([]Symbol, error) {
	rows, err := db.Query(`SELECT repo,file,line,kind,lang,name FROM symbols WHERE name = ? LIMIT ?`, name, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSymbols(rows)
}

func searchSymbols(db *sql.DB, pattern string, limit int) ([]Symbol, error) {
	rows, err := db.Query(`SELECT repo,file,line,kind,lang,name FROM symbols WHERE name LIKE ? LIMIT ?`, pattern, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSymbols(rows)
}

// queryFileSymbols 查询指定仓库/文件的全部符号定义（按行号排序，file_outline 主路径）
func queryFileSymbols(db *sql.DB, repo, file string, limit int) ([]Symbol, error) {
	rows, err := db.Query(`SELECT repo,file,line,kind,lang,name FROM symbols
	    WHERE repo = ? AND file = ? ORDER BY line LIMIT ?`, repo, file, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSymbols(rows)
}

// RepoMapSymbol 仓库结构地图条目：被调用次数 × 定义位置（repo-map 排序依据）
type RepoMapSymbol struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Callers int    `json:"callers"`
}

// queryRepoMap 仓库核心结构：按"被调用次数"排序的本仓库符号（JOIN symbols 过滤外部/内置函数噪音）
func queryRepoMap(db *sql.DB, repo string, limit int) ([]RepoMapSymbol, error) {
	// 同名多定义（方法名重载）取第一个定义；只统计在仓库内有定义的 callee
	rows, err := db.Query(`
	    WITH hot AS (
	        SELECT callee, COUNT(*) AS cnt FROM calls WHERE repo = ?
	        GROUP BY callee ORDER BY cnt DESC LIMIT ?
	    )
	    SELECT h.callee, s.kind, s.file, MIN(s.line), h.cnt
	    FROM hot h JOIN symbols s ON s.repo = ? AND s.name = h.callee
	    GROUP BY h.callee
	    ORDER BY h.cnt DESC`, repo, limit*2, repo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RepoMapSymbol
	for rows.Next() {
		var m RepoMapSymbol
		if err := rows.Scan(&m.Name, &m.Kind, &m.File, &m.Line, &m.Callers); err != nil {
			return nil, err
		}
		out = append(out, m)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func scanSymbols(rows *sql.Rows) ([]Symbol, error) {
	var out []Symbol
	for rows.Next() {
		var s Symbol
		if err := rows.Scan(&s.Repo, &s.File, &s.Line, &s.Kind, &s.Lang, &s.Name); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// queryCallers 查找调用 name 的位置。repo 为空时跨所有仓库。
func queryCallers(db *sql.DB, name, repo string, limit int) ([]CallRow, error) {
	q := `SELECT repo,file,line,caller,callee FROM calls WHERE callee = ?`
	args := []any{name}
	if repo != "" {
		q += ` AND repo = ?`
		args = append(args, repo)
	}
	q += ` LIMIT ?`
	args = append(args, limit)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CallRow
	for rows.Next() {
		var c CallRow
		if err := rows.Scan(&c.Repo, &c.File, &c.Line, &c.Caller, &c.Callee); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// queryCallees 查找 name 调用的目标（聚合计数）
func queryCallees(db *sql.DB, name, repo string, limit int) ([]map[string]any, error) {
	q := `SELECT callee, COUNT(*) AS cnt, MIN(repo) AS repo, MIN(file) AS file, MIN(line) AS line
	      FROM calls WHERE caller = ?`
	args := []any{name}
	if repo != "" {
		q += ` AND repo = ?`
		args = append(args, repo)
	}
	q += ` GROUP BY callee ORDER BY cnt DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var callee string
		var cnt int
		var repo, file string
		var line int
		if err := rows.Scan(&callee, &cnt, &repo, &file, &line); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{"callee": callee, "count": cnt, "repo": repo, "file": file, "line": line})
	}
	return out, nil
}

// queryStats 返回构建统计。
// COUNT(*) 全表扫描在千万行级别非常慢，因此:
//   1. 优先读 meta 表中持久化的统计（构建结束时写入）
//   2. 命中内存缓存（10 分钟 TTL）直接返回
//   3. 兜底才做全表扫描，扫描完写回 meta 供重启后使用
var (
	statsMu    sync.Mutex
	statsCache map[string]any
	statsAt    time.Time
)

func queryStats(db *sql.DB) (map[string]any, error) {
	statsMu.Lock()
	defer statsMu.Unlock()
	if statsCache != nil && time.Since(statsAt) < 10*time.Minute {
		return statsCache, nil
	}
	if st := loadMetaStats(db); st != nil {
		statsCache, statsAt = st, time.Now()
		return st, nil
	}
	st := computeStats(db)
	saveMetaStats(db, st)
	statsCache, statsAt = st, time.Now()
	return st, nil
}

// loadMetaStats 从 meta 表读取持久化统计，缺失任何一项返回 nil
func loadMetaStats(db *sql.DB) map[string]any {
	var symbols, calls, imports, repos int64
	var langsJSON string
	err := db.QueryRow(`SELECT v FROM meta WHERE k='stat_symbols'`).Scan(&symbols)
	if err == nil {
		err = db.QueryRow(`SELECT v FROM meta WHERE k='stat_calls'`).Scan(&calls)
	}
	if err == nil {
		err = db.QueryRow(`SELECT v FROM meta WHERE k='stat_imports'`).Scan(&imports)
	}
	if err == nil {
		err = db.QueryRow(`SELECT v FROM meta WHERE k='stat_repos'`).Scan(&repos)
	}
	if err == nil {
		err = db.QueryRow(`SELECT v FROM meta WHERE k='stat_langs'`).Scan(&langsJSON)
	}
	if err != nil {
		return nil
	}
	langs := map[string]int64{}
	if json.Unmarshal([]byte(langsJSON), &langs) != nil {
		return nil
	}
	return map[string]any{
		"symbols": symbols, "calls": calls, "imports": imports,
		"repos": repos, "symbols_by_lang": langs,
	}
}

func saveMetaStats(db *sql.DB, st map[string]any) {
	langs, _ := json.Marshal(st["symbols_by_lang"])
	setMeta(db, "stat_symbols", fmt.Sprintf("%v", st["symbols"]))
	setMeta(db, "stat_calls", fmt.Sprintf("%v", st["calls"]))
	setMeta(db, "stat_imports", fmt.Sprintf("%v", st["imports"]))
	setMeta(db, "stat_repos", fmt.Sprintf("%v", st["repos"]))
	setMeta(db, "stat_langs", string(langs))
}

func computeStats(db *sql.DB) map[string]any {
	out := map[string]any{}
	var n int64
	db.QueryRow(`SELECT COUNT(*) FROM symbols`).Scan(&n)
	out["symbols"] = n
	db.QueryRow(`SELECT COUNT(*) FROM calls`).Scan(&n)
	out["calls"] = n
	db.QueryRow(`SELECT COUNT(*) FROM imports`).Scan(&n)
	out["imports"] = n
	db.QueryRow(`SELECT COUNT(DISTINCT repo) FROM symbols`).Scan(&n)
	out["repos"] = n

	langs := map[string]int64{}
	rows, err := db.Query(`SELECT lang, COUNT(*) FROM symbols GROUP BY lang ORDER BY 2 DESC`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var l string
			var c int64
			rows.Scan(&l, &c)
			langs[l] = c
		}
	}
	out["symbols_by_lang"] = langs
	return out
}

func trimQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') ||
			(s[0] == '\'' && s[len(s)-1] == '\'') ||
			(s[0] == '`' && s[len(s)-1] == '`') ||
			(s[0] == '<' && s[len(s)-1] == '>') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
