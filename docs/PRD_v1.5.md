# PRD v1.5 — 检索能力升级（三阶段）

> 状态：已确认 ｜ 来源：GitHub 同类项目调研（2026-09-22）+ 系统实测短板
> 背景：v1.4.0 交付了 Watchlist / read_topic / update_worker；v1.5.0-pre 交付了管理页（上传/删除/登录）与图谱查询仓库锁定。
> 本版基于对 zoekt 官方生态、Tabby、Sourcegraph Cody、Aider、stack-graphs、SCIP、code-graph-rag、claude-context 等
> 同类项目的调研结论，规划三个阶段的检索能力升级。

## 阶段总览

| 阶段 | 主题 | 周期 | 特性 |
|---|---|---|---|
| P1 | 快赢：补短板 | ~1 周 | F1 sym: 符号搜索 ｜ F2 get_file 压缩与 outline ｜ F3 图谱按仓库增量构建 ｜ F4 search_code 多信号融合排序 |
| P2 | 结构化检索深化 | 2-4 周 | F5 符号身份升级（限定路径） ｜ F6 repo-map 工具 ｜ F7 调用图多跳/可达性 ｜ F8 related_context 图扩展 ｜ F9 主力语言 SCIP 试点 |
| P3 | 管道与运营 | 按需 | F10 blob SHA 去重 + delta 更新 ｜ F11 图存储分片（视规模） ｜ F12 文档/种子一致性 ｜ F13 安全加固 ｜ F14 UI 符号跳转 |

## P1 — 快赢（本阶段落地，见 PLAN_v1.5 / SPEC_v1.5）

| 特性 | 用户故事 | 价值 |
|---|---|---|
| **F1 sym: 符号搜索** | "AI 想直接跳到函数定义，而不是在 70 行命中里找" | 换官方做法给索引补 ctags 符号元数据，恢复 `sym:` 语法与符号加权排序；MCP search_code 直接受益 |
| **F2 get_file 压缩** | "读一个 20KB 的文件把我的上下文烧光了" | get_file 支持行范围；新增 file_outline 工具（tree-sitter 符号大纲，图未收录时正则回退），按需读取目标区段，预计省 ~80% token |
| **F3 图谱按仓库增量构建** | "页面上传的新项目想立刻查调用关系，而不是等 47 分钟全量重建" | zoekt-graph 增加 `-repo` 过滤（DB 层本就按仓库 upsert）+ scripts/build_graph_one.sh + 管理页「重建图谱」按钮，单仓库秒级~分钟级入库 |
| **F4 search_code 融合排序** | "搜 readContext，测试文件排在定义文件前面" | RRF 融合三路信号：zoekt 文本排序、符号定义命中（图谱）、仓库热度（stars），定义文件显著前移 |

### P1 验收标准

1. `sym:readContext` 命中定义（API 与 MCP 双验证）；search_code("readContext") 排序中定义文件进入前 3（对比改造前的测试文件靠前）
2. get_file(start/end) 只返回指定区段；file_outline 对图谱内仓库返回 tree-sitter 精确大纲、对未入图仓库回退正则大纲
3. `bash scripts/build_graph_one.sh bytedance__deer-flow` 后，`find_callers(name, repo=bytedance__deer-flow)` 立即可查；管理页按钮完成同样的事并显示结果
4. 已索引项目的分片/图谱不受增量重建影响；MCP 版本 1.6.0，工具 schema 向后兼容（新增参数均为可选）

## P2 — 结构化检索深化

- **F5 符号身份升级**：图谱符号从裸名升级为"限定路径 + 定义身份"（stack-graphs 哲学），跨文件解析与精确引用的地基；迁移期保留裸名兼容
- **F6 repo-map**（学 Aider）：每仓输出按图排序（personalized PageRank）+ token 预算裁剪的符号签名地图，新 MCP 工具 find_repo_map，解决 700 仓冷启动"从哪看"
- **F7 多跳/可达性查询**：调用图 2-3 跳传递调用、入口可达性（学 code-graph-rag），顺带支持死代码分析
- **F8 related_context**：沿 CALLS/IMPORTS 边扩展上下文（学 code-context-engine），输出压缩为签名+docstring
- **F9 SCIP 试点**：Go/Python/TS 三语言生成精确 def/ref 索引（追加式 protobuf，天然增量），补齐 trigram 的"精确引用"

### P2 验收标准
1. 同名符号不再依赖"锁定仓库"来区分（身份消歧）；2. repo-map 在 200 token 内给出陌生仓库的核心结构；
3. 多跳查询返回可达性结论；4. SCIP 语言试点支持"查引用"且与 trigram 结果一致。

## P3 — 管道与运营

- **F10 更新管道去重与 delta**：按 blob SHA 去重（700 参考库间 vendored 内容不少）+ 仅索引变更（学 GitHub Blackbird）
- **F11 图存储分片**：规模增长后按仓库分 SQLite 文件（SCIP 式独立替换单元），当前单库可暂缓
- **F12 文档/种子一致性**：README 宣称 679 仓/531 万符号 vs 种子 10 仓/3.2 万符号的预期错位，重新生成全量种子或在文档标注
- **F13 安全加固**：多人使用场景的用户级认证、HTTPS、登录限速
- **F14 UI 符号跳转**：搜索结果/大纲点击跳转定义（依赖 F1 的 ctags 数据）

## 非目标（本版不做）

- embedding/语义搜索（Cody 企业版已验证大仓不可扩展；维持 v1.4 判断）
- MCP resources/prompts（生态 tool-first，维持现状）
- 跨仓库符号聚合（v1.5.0-pre 已移除，不回退）
- 联邦查询/图数据库迁移（SQLite 单库在当前规模够用）

## 交付与文档

- P1 交付：deploy/Dockerfile.indexer / zoekt-graph(-repo) / zoekt-mcp(1.6.0) / zoekt-ui(管理页按钮) / scripts/build_graph_one.sh / README / DEVELOPMENT / 本 PRD+PLAN+SPEC
- gp_dist 重新打包（images + seed）
