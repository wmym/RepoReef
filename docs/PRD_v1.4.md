# PRD v1.4.0 — 持续追踪与主题读穿

> 状态：已确认 ｜ 来源：Opyt 项目调研（2026-09-18）

## 背景

当前系统（v1.3.0）已实现：快照式采集（scripts/collect.py / services/zoekt-downloader）、全文/文档/符号搜索、代码图谱、项目发现（find_projects）、7 个 MCP 工具。借鉴 Opyt（AI 订阅源知识库）后确认三个结构性缺口：

1. **采集是快照式的**——每次按语言×方向 TOP N 全量拍一遍，无法"持续关注"某技术方向的新项目
2. **搜索是点查式的**——search_docs 返回最好的几条，无法"读穿一个主题"（多仓库方案演进对比）
3. **更新是手动三连**——scripts/incremental_index.sh / scripts/build_graph.sh / scripts/build_project_index.py 需人工按序执行，无失败隔离

## 用户价值

| 特性 | 用户故事 | 价值 |
|---|---|---|
| **F1 Watchlist 哨兵采集** | "我关注 rate-limiting 和 WAL 两个方向，每次去外网机器下载时，自动告诉我这两个方向有什么新项目值得收" | 从"拍快照"到"持续追踪"，增量采集有针对性 |
| **F2 read_topic 主题读穿** | "让 AI 帮我把库里有 CRDT 方案的所有仓库文档读一遍，理出各自方案和时间线" | 从"返回几条"到"读穿主题"，AI 输出有结构的方案综述 |
| **F3 update_worker 更新轨道** | "定时/一键完成 拉取→索引→图谱→摘要 全流程，哪步失败告诉我，不阻塞其他步" | 从"手动三连"到"自动化轨道" |

## 功能需求

### F1 Watchlist 哨兵采集（zoekt-downloader）

- 维护关注清单 `watchlist.json`：每条含名称、关键词组、语言（可选）、最少 star
- 页面新增"关注清单"管理：增删改、一键哨兵扫描
- 哨兵扫描：对每条关注，按关键词搜 GitHub，评分排序（见 Spec），**排除 manifest 已收项目**
- 输出"待审队列"：评分 + 命中原因（哪个关键词命中哪里）+ star + 语言；勾选下载走现有管线
- 不自动下载——staged 待审（Opyt Frontier 哲学：队列等人审）

### F2 read_topic MCP 工具（zoekt-mcp v1.4.0）

- 参数：topic（关键词）、repo（可选限定）、max_docs
- 行为：检索全部相关文档（README/ARCHITECTURE/DESIGN/docs/），**按 仓库star → 文档类型权重 → 路径** 组织成有序"阅读清单"
- 返回结构化时间线/清单（数据层，无 LLM），AI 客户端按清单逐个 get_file 读穿
- **Zero hits is an answer**：无命中时明确返回"679 个项目中无此主题文档"，附最接近的 miss
- 附 gaps 提示：同主题代码命中但文档未命中时，指出"有代码无文档"

### F3 update_worker 更新轨道（脚本）

- `scripts/update_worker.sh`：一键 拉取更新(optional) → 增量索引 → 图谱 → 项目摘要
- 每步独立日志（`logs/update_YYYYMMDD_HHMM/步骤.log`）、退出码、失败不中断后续独立步骤
- 结束输出汇总表（步骤/状态/耗时）
- 提供 crontab 示例；`scripts/update_repo.sh`（单仓库更新）一并交付

## 非目标（本版不做）

- LLM 解读层（sitting 的 claims/lens 总结）——等内网推理条件（ollama/LocalAI）
- 知识库共享（share/accept）
- 语义搜索 / embedding / BM25+向量 rank fusion
- MCP 写类工具的 two-phase 确认

## 验收标准

1. F1：添加关注 "rate limiting"，哨兵扫描返回排序队列且不含已收项目；勾选下载成功入库
2. F2：`read_topic("rate limiting")` 返回有序文档清单；无命中主题返回明确"无文档"应答
3. F3：故意让图谱步失败，索引和项目摘要步仍完成，汇总表正确标注失败步骤
4. 三特性文档更新（README/DEVELOPMENT），seed.tar.gz 重新打包
