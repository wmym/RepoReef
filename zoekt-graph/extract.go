package main

// extract.go: tree-sitter 解析与符号/调用/导入提取

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	sitter "github.com/smacker/go-tree-sitter"
)

const maxFileSize = 2 << 20 // 跳过 >2MB 的文件（多为生成代码/数据文件）

var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "testdata": true,
	"third_party": true, "thirdparty": true, ".github": true, "dist": true,
	"build": true, "target": true, "Godeps": true,
}

type compiledLang struct {
	cfg   *langConfig
	defs  []compiledQuery
	calls []compiledQuery
	imps  []compiledQuery
}

type compiledQuery struct {
	kind  string
	query *sitter.Query
}

func compileLangs() []*compiledLang {
	var out []*compiledLang
	for _, cfg := range langConfigs {
		cl := &compiledLang{cfg: cfg}
		for _, dq := range cfg.defQueries {
			if q, err := sitter.NewQuery([]byte(dq.query), cfg.lang); err == nil {
				cl.defs = append(cl.defs, compiledQuery{kind: dq.kind, query: q})
			} else {
				fmt.Printf("警告: %s 定义查询编译失败(跳过): %v\n", cfg.name, err)
			}
		}
		for _, cq := range cfg.callQueries {
			if q, err := sitter.NewQuery([]byte(cq), cfg.lang); err == nil {
				cl.calls = append(cl.calls, compiledQuery{query: q})
			} else {
				fmt.Printf("警告: %s 调用查询编译失败(跳过): %v\n", cfg.name, err)
			}
		}
		for _, iq := range cfg.importQueries {
			if q, err := sitter.NewQuery([]byte(iq), cfg.lang); err == nil {
				cl.imps = append(cl.imps, compiledQuery{query: q})
			}
		}
		if len(cl.defs) > 0 {
			out = append(out, cl)
		}
	}
	return out
}

func extToLang(compiled []*compiledLang) map[string]*compiledLang {
	m := map[string]*compiledLang{}
	for _, cl := range compiled {
		for ext := range cl.cfg.exts {
			m[ext] = cl
		}
	}
	return m
}

// runQuery 执行查询，返回每个匹配中 @name 捕获的 (文本, 行号)
func runQuery(q *sitter.Query, tree *sitter.Tree, source []byte) [][2]any {
	var out [][2]any
	qc := sitter.NewQueryCursor()
	defer qc.Close()
	qc.Exec(q, tree.RootNode())
	for {
		m, _ := qc.NextMatch()
		if m == nil {
			break
		}
		for _, cap := range m.Captures {
			txt := cap.Node.Content(source)
			if txt == "" || len(txt) > 256 {
				continue
			}
			row := int(cap.Node.StartPoint().Row) + 1
			out = append(out, [2]any{txt, row})
		}
	}
	return out
}

type fileResult struct {
	syms    []Symbol
	calls   []CallRow
	imports []ImportRow
}

// extractFile 解析单个文件
func extractFile(cl *compiledLang, repo, rel string, source []byte) fileResult {
	var res fileResult
	p := sitter.NewParser()
	p.SetLanguage(cl.cfg.lang)
	tree, _ := p.ParseCtx(context.Background(), nil, source)
	if tree == nil {
		return res
	}
	defer tree.Close()

	// 1. 符号定义
	for _, dq := range cl.defs {
		for _, hit := range runQuery(dq.query, tree, source) {
			name := hit[0].(string)
			line := hit[1].(int)
			res.syms = append(res.syms, Symbol{
				Repo: repo, File: rel, Line: line,
				Kind: dq.kind, Lang: cl.cfg.name, Name: name,
			})
		}
	}
	// 2. 调用（用最近的前置定义解析 caller）
	var defs []Symbol
	defs = append(defs, res.syms...)
	sort.SliceStable(defs, func(i, j int) bool { return defs[i].Line < defs[j].Line })
	for _, cq := range cl.calls {
		for _, hit := range runQuery(cq.query, tree, source) {
			callee := hit[0].(string)
			line := hit[1].(int)
			caller := ""
			for _, d := range defs { // defs 已按行排序；找到最后一个 line<= 的定义
				if d.Line <= line {
					caller = d.Name
				} else {
					break
				}
			}
			res.calls = append(res.calls, CallRow{
				Repo: repo, File: rel, Line: line,
				Caller: caller, Callee: callee,
			})
		}
	}
	// 3. 导入
	for _, iq := range cl.imps {
		for _, hit := range runQuery(iq.query, tree, source) {
			mod := trimQuotes(hit[0].(string))
			if mod != "" {
				res.imports = append(res.imports, ImportRow{
					Repo: repo, File: rel, Module: mod, Lang: cl.cfg.name,
				})
			}
		}
	}
	return res
}

// extractRepo 并发解析一个仓库的全部源文件
func extractRepo(cl2ext map[string]*compiledLang, repoName, repoDir string) ([]Symbol, []CallRow, []ImportRow, error) {
	var (
		mu      sync.Mutex
		allSyms []Symbol
		allCal  []CallRow
		allImp  []ImportRow
		wg      sync.WaitGroup
		sem     = make(chan struct{}, 8)
	)

	err := filepath.Walk(repoDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // 跳过不可读项
		}
		if info.IsDir() {
			if skipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.TrimPrefix(filepath.Ext(path), ".")
		cl, ok := cl2ext[ext]
		if !ok {
			return nil
		}
		if info.Size() > maxFileSize || info.Size() == 0 {
			return nil
		}
		rel, err := filepath.Rel(repoDir, path)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)

		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			source, err := os.ReadFile(path)
			if err != nil {
				return
			}
			// 粗略二进制检测
			if strings.ContainsRune(string(source[:min(len(source), 8000)]), 0) {
				return
			}
			fr := extractFile(cl, repoName, rel, source)
			mu.Lock()
			allSyms = append(allSyms, fr.syms...)
			allCal = append(allCal, fr.calls...)
			allImp = append(allImp, fr.imports...)
			mu.Unlock()
		}()
		return nil
	})
	wg.Wait()
	return allSyms, allCal, allImp, err
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
