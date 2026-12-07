# PLAN v1.5 — P1 执行计划

> 4 特性 × 文件级改动 × 验收 × 顺序。依赖：F1 独立；F2 依赖 graph 新端点；F3 依赖 graph 改动；
> F4 依赖 graph API（已有）+ projects.json（已有）。

## 任务分解

### T1 F1 sym: 符号搜索
| # | 改动 | 文件 |
|---|---|---|
| 1.1 | 运行层加 `universal-ctags` | deploy/Dockerfile.indexer |
| 1.2 | 同步 WSL、重建 good_project-indexer 镜像 | WSL |
| 1.3 | `index_all.sh` 全量重建索引（10 仓） | scripts/index_all.sh |
| 1.4 | 验证 sym: 命中（API + MCP） | — |

### T2 F3 图谱按仓库增量
| # | 改动 | 文件 |
|---|---|---|
| 2.1 | build 增加 `-repo` 过滤旗标 | services/zoekt-graph/main.go |
| 2.2 | 新增 `file_symbols` 查询端点（F2 主路径用） | services/zoekt-graph/server.go + store.go |
| 2.3 | 重建 zoekt-graph 镜像 + deploy_graph.sh 部署 | scripts/deploy_graph.sh |
| 2.4 | `build_graph_one.sh` 脚本 | scripts/build_graph_one.sh |
| 2.5 | ui：POST /graph/rebuild + GET status（登录保护、单飞、log_tail） | services/zoekt-ui/main.go |
| 2.6 | ui 镜像内置 zoekt-graph 二进制 | services/zoekt-ui/Dockerfile |
| 2.7 | 管理页「重建图谱」按钮 + 轮询 + 结果展示 | services/zoekt-ui/static/index.html |
| 2.8 | 验证：deer-flow 入图、其他仓库符号数不变、MCP find_callers 可查 | — |

### T3 F2 get_file 压缩与 file_outline
| # | 改动 | 文件 |
|---|---|---|
| 3.1 | get_file 可选 start/end 行范围 | services/zoekt-mcp/main.go |
| 3.2 | 新工具 file_outline（graph file_symbols 主路径 + 正则回退） | services/zoekt-mcp/main.go |
| 3.3 | 工具描述/版本号 1.6.0 / 推荐工作流提示更新 | services/zoekt-mcp/main.go |
| 3.4 | 重建部署 mcp，验证两工具 + schema | WSL + MCP 实调 |

### T4 F4 search_code RRF 融合
| # | 改动 | 文件 |
|---|---|---|
| 4.1 | searchCodeHandler 增加 RRF 重排（zoekt_rank + def_rank + star_rank） | services/zoekt-mcp/main.go |
| 4.2 | 验证：search_code("readContext") 定义文件进前 3；graph 停用时退化正常 | — |

### T5 收尾
| # | 改动 | 文件 |
|---|---|---|
| 5.1 | README（file_outline 工具表、sym: 说明、build_graph_one）/ DEVELOPMENT 更新 | README.md / DEVELOPMENT.md |
| 5.2 | 同步全部文件到 WSL，重建部署四服务，回归（上传→索引→图谱→检索） | WSL |
| 5.3 | 重新打包 gp_dist（images + seed） | gp_dist |
| 5.4 | PRD/SPEC/PLAN 与 Windows 备份双向一致 | repo 根 |

## 验收对照（对应 PRD P1 验收标准）
1. sym:readContext 命中；readContext 定义文件 search_code 前 3（T1.4/T4.2）
2. get_file(start,end) 区段返回；file_outline 两路径可用（T3.4）
3. deer-flow 入图（脚本 + 页面按钮双路径），其他仓库不受影响（T2.8）
4. MCP 1.6.0；新增参数全部可选，旧客户端不受影响（T3.3/T4）

## 风险与对策
- ctags 对 JS/TS 的识别质量：universal-ctags 开箱支持主流语言；若个别语言符号偏少，
  接受现状（sym: 是补充能力，不承诺全语言精确）
- ui 镜像内置 graph 二进制：两镜像同基（debian bookworm），glibc 兼容已确认；
  容器模式 -db/-repos 走 /gp 卷映射
- RRF 重排劣化：只重排不增删，graph/projects 失效时自动退化为原序，可随时关闭
