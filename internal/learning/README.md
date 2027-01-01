# 角色 1 · internal/learning 首个可独立验收切片

对应 [角色 1 任务文档](../../docs/plan/learning.md) 的 **L1 · 资料入口**、**L2 · 可替换 RAG** 与 [公共接口 v1](../../docs/plan/contracts.md)。本目录只依赖 Go 标准库与 `internal/contracts`，不修改 `internal/rhyax`、`internal/pool`、`internal/workspace`、`internal/sandbox`、`internal/bridge`、`internal/mesh`、`cmd/rhyax`、本机 HTTP 入口或共享依赖清单。

## 已实现的真实能力

| 能力 | 实现 | 性质 |
|---|---|---|
| 本地资料导入 | `Store.Index` 只读取调用方显式给出的文件；UTF-8 校验；完整字节 SHA-256；记录文档/修订 ID、版本状态、可见范围、来源文件名、采样频率 | 真实实现 |
| 修订预览隔离 | `Index` 返回深拷贝（章节、仅本地标记、表格列/行/值/索引）；修改返回的预览不会改变已存修订与后续导出 | 真实实现 |
| Markdown 切块 | 按 `##` 标题切节，定位取章节号（`2.1`）；重复编号分配稳定后缀（`2.1`、`2.1#2`…）；仅标题无正文的空节跳过；片段标识 = 修订 ID + 定位 | 真实实现 |
| CSV 解析 | 表头、行号、样本 ID 保留；值按原文保留（`30.0` 不会被重排格式）；缺测保留为空；私有列可标记为仅本地 | 真实实现 |
| 版本状态 | 由用户显式选定生效版本（`MakeCurrent`/`SetCurrent`）；不读取修改时间；导入顺序不改变生效版本；旧版保留并标 `archived` | 真实实现 |
| L2 检索 | `Search` 先按主体/集合/版本过滤再排序；中文词项 = 字符二元组（单字退化为单字）+ 数字/单位/课程编号；默认最多 3 条；同分按定位排序；比较查询对每个版本取最佳小节 | 真实实现（词频基线，向量检索可替换） |
| 比较查询 | `SearchQuery.Compare` 非空时加入获准历史版本；缺失或已撤销的版本跳过，不虚构引用 | 真实实现 |
| 引用解析 | `ResolveCitation` 每次重查权限、修订存在性、完整内容摘要与摘录包含关系（正文或标题）；长句摘录围绕命中词取连续窗口（≤240 字）并仍是原文子串；仅标题命中时以标题为证据；旧版本可解析并标 `Current=false` | 真实实现 |
| 移除/撤回 | `Remove` 清理切片、索引与清单；移除当前版后检索返回 `ErrNotFound`，不偷偷回退到旧版或缓存 | 真实实现 |
| `learning.search` Provider | `Provider.List` 仅对 owner 视图返回能力；`Invoke` 严格校验协议/能力/版本/来源/任务，解码 `SearchQuery`，越权返回空结果 + `ErrDenied`；零命中返回空结果（成功） | 真实实现 |
| `Draft.Export` | 只导出指定修订的指定行/列（按请求顺序）；单列空值写为 `""` 以保证 CSV 回读保留缺测行；拒绝仅本地列与未知行列；UTF-8 无 BOM、LF、末行 LF；确定性字节与不透明 `exp-<摘要前 16 位>` 引用 | 真实实现，与 `approved.csv` 逐字节一致 |
| 离线测试 | 92 个测试入口（含 P4 复测、自审边界、第三轮边界、属性测试、#9 记忆排序 13 项、实验 07 11 项、证据回归/相邻摘录/JSON/真实查询/lab07/Passage/状态续接/教学证据/手机样例/跨端语义/同任务检索等 16 项、P4 词表收窄回归 1 项）；`contracttest.Load` + `ReadCatalog`；含越权零调用、撤销、缺测、篡改、导出拒绝、修订保留、记忆排序边界、词频对照、Tags 项目别名、两版证据与证据修复回归 | 真实实现（离线，无网络、无模型、无真机） |

## 明确仍是模拟、后续或未实现

- **模拟/受控环境**：全部测试使用 `docs/plan/lab` 的合成样本（G1/G2 讲义、`readings.csv`）；固定主体 `A/workstation`；未接真实 Rhyax 运行时、真实模型或跨设备传输。
- **存储**：当前 `Store` 为进程内存储；`Manifest()` 是确定性的索引清单，宿主（角色 4）可按清单与本地源文件重建，或后续在 #6 约定持久化接口。本包不自行写账本或 SQLite。
- **未实现**：
  - 向量/语义检索与外部 embedding（按 #9 明确先不引入；`Search` 的排序步骤可替换为其他检索器，前台与 Provider 不变）；
  - 实验 07 的探头离线状态/最后有效采样时间、人工录入 UI、待发冻结/授权作废/乙端零文件与 P3/P4 联调（由 P3/P4/P2 负责；P1 的整表校验与修订见下节）；
  - 双当前版本自动缺口检测（当前双当前不可能出现；单位冲突/不可用质量由校验阶段返回 `Blocking`）；
  - Android 独立应用/手机配对尚未验收；P4 已在工作台接入五口径页面（见 `docs/plan/learning-mobile.md`），P1 提供字段、样例与 Skill；教学 Skill 已由 P4 加入 `lab07/SKILL.md` 与 `lab07.go`，P1 负责内容与验收；
  - 跨端报告续接/按设备授权/版本确认/拒绝过期/乙端零文件由 P4 宿主/配对/工作台落地（Windows/Linux 实机记录见 `docs/plan/learning-crossend.md`）；P1 只做离线语义、同任务检索与样例，不宣称物理跨主机、Android 真机或异用户实测。
- **`contracts` 未改动**：`MemoryRetriever` 已按 #9 的 P4 决定在 `memory.go` 实现本地排序器；实验 07 直接使用 `contracts.Reading`，未改 `internal/contracts/memory.go` 或任何公共契约。

## 文件结构

| 文件 | 职责 |
|---|---|
| `doc.go` | 包边界与安全约定 |
| `types.go` | 修订/章节/表格/清单/解析结果类型与 `IndexSpec` |
| `store.go` | `Index`/`SetCurrent`/`Remove`/`Manifest`、权限与版本状态 |
| `chunk.go` | Markdown 切节、句子切分、CSV 解析 |
| `token.go` | 归一化（小同义词表）、分词（二元组 + ASCII 数字/单位）、词频打分 |
| `search.go` | `Search`（普通/比较）、`ResolveCitation`、摘录选择 |
| `export.go` | `Export`（`contracts.Draft`）与 CSV 字节格式 |
| `provider.go` | `learning.search` 的 `contracts.Provider` |
| `memory.go` | `MemoryRanker`：`contracts.MemoryRetriever` 的本地排序实现（#9 P1） |
| `memory_aliases.go` | 可版本化基础词表（`MemoryAliasVersion = 3`）与确定性别名展开 |
| `testdata/memory_samples.json` | #9 对照样例：9 个候选、S1–S11（版本与词表版本随文件记录；`aliasVersion=3`） |
| `testdata/memory_relevance.json` | P4 12 问词频对照（同 8 条元数据；词频侧预期，保留 gap/report/fix/rail 已知漏检） |
| `experiment.go` | 实验 07：`Rule`、`Evaluate`、`Experiment`/`Report`、`Correct`/`Reject`/`Basis`（#6 P1） |
| `lab07.go` | 实验 07 教学入口：`NewLab07`/`Sample07`/`ReviewSkill07`（P4 集成；仅嵌入已评审 Skill） |
| `lab07/SKILL.md` | 经评审的教学 Skill 内容；已按 P4 #6 五口径更新（G1 10s 推断、触发+异常、S5/S6 原因、报告字段/不自动换算）；不解释模型/对端提供的文件 |
| `testdata/mobile_lab07_samples.json` | L3 手机端/Android 字段样例（7 个状态；由真实引擎输出生成；字段说明见 `docs/plan/learning-mobile.md`） |
| `adjacent_test.go`、`experiment_json_test.go` | P4 的相邻事实摘录与非有限值/时间戳 JSON 回归 |
| `evidence_regression_test.go` | P4 证据补丁回归（长句同义摘录、移除 CSV 身份、阈值精度） |
| `realquery_test.go` | 真实查询样例：同义词、长句、旧版引用、重新导入 |
| `memory_relevance_test.go` | 本地词频 12 问对照（不接 GPU/网络），断言词表 v3 的效果与已知漏检 |
| `passage_test.go` | `SearchQuery.Passage` 的现行/比较查询与 `learning.search` `passage` 参数 |
| `state_test.go` | 实验 07 整份 `Experiment` JSON 往返、恢复后继续修订（宿主账本/重启续接） |
| `lab07_test.go` | 教学入口/样例/Skill 内容与教学证据回归（含 S5/S6 原因、触发+异常、异常不拼证据） |
| `mobile_samples_test.go` | L3 手机端字段样例校验（与真实 `Evaluate`/`Correct`/`Reject` 输出、摘要、preview 一致） |
| `crossend_test.go`、`testdata/crossend_lab07.json` | P1 跨端验收（用例 A/B 离线语义：A 端 G2/G1、乙端只 G1 切片、更正/拒绝/过期/缺 G2/JSON 副本；期望证据供 P4 宿主 E2E 对照） |
| `sametask_test.go`、`testdata/same_task_retrieval.json` | P1 同任务检索（T07 当前 G2 + 归档 G1；授权过滤/语义匹配/任务范围分开记录；其他任务 X1 不进入；不替代 P4 跨主机实测） |
| `*_test.go` | 92 个离线测试（P4 复测、自审边界、第三轮边界、属性测试、记忆排序 13 项、实验 07 11 项、证据/真实查询/lab07/Passage/状态续接/教学证据/手机样例/跨端语义/同任务检索等 16 项、P4 词表收窄回归 1 项） |

## 接线点（交给角色 4）

```go
store := learning.NewStore(learning.Config{ID: "lab-07", Owner: "A"})
provider := learning.NewProvider(store) // 满足 contracts.Provider
// store 满足 contracts.Draft（Export）

// 导入（示例，路径由宿主按用户主动加入的文件提供）
_, _ = store.Index(ctx, owner, learning.IndexSpec{
    DocID: "guide", Revision: "G1", Path: guideV1, // Kind 缺省按扩展名推断
})
_, _ = store.Index(ctx, owner, learning.IndexSpec{
    DocID: "guide", Revision: "G2", Path: guideV2, MakeCurrent: true,
})
_, _ = store.Index(ctx, owner, learning.IndexSpec{
    DocID: "readings", Revision: "r1", Path: readingsCSV, MakeCurrent: true,
    LocalOnlyColumns: []string{"private_note"}, SamplingIntervalSeconds: 10,
})
```

- **主体**：`Principal{Subject, Node, TaskID, Audience}` 由宿主从已认证连接或本机登录态构造；本包只接受 `Subject == Collection.Owner` 且 `Audience == "owner"`。`Export` 还要求 `TaskID` 非空。
- **能力注册**：`Provider.List` 返回唯一能力 `learning.search`（`provider=learning`、`version=1`、`kind=read`、`scope=project`）。`contracttest.ReadCatalog` 可直接包装 `NewProvider`。
- **导出交接**：`Draft.Export` 返回 `Exported{Artifact{Ref, Bytes, SHA256}, Content}`；`Content` 只在本地，批准前不得交给传输层；`Ref` 为不透明引用（`exp-` + 摘要前 16 位），不含路径或 URL。
- **持久化/审批/账本**：均由角色 4 负责；本包不签发许可、不写账本、不触发外发。
- **目录字段差异**：`SearchQuery`/`Citation`/`Selection`/`Exported` 完全使用 v1 契约字段，无新增 JSON 字段。

## 关键语义约定

1. **修订不可变与重新导入**：修订 ID（`G1`、`G2`、`r1`、`r2`…）集合内唯一且不含 `/`；复用 ID 返回 `ErrConflict`。原件变更时以新修订导入并设为当前，旧修订保留为 `archived`，旧引用仍可解析但 `Current=false`。**移除后的重新导入**：同一 Store 内被移除的 CSV（`KindData`）修订仅允许用**原文档 + 原字节**恢复（不同内容/文档返回 `ErrConflict`），恢复前旧 `Selection` 的导出返回 `ErrNotFound`，不会读到新数据；讲义引用自带摘要，同字节重导旧引用可解析，换内容后旧引用 `ErrConflict`（不静默指向新文本）。
2. **生效版本由用户选定**：`MakeCurrent`/`SetCurrent` 是唯一开关；不读取文件修改时间；`G1→G2` 与 `G2→G1` 两种导入顺序得到相同清单、相同检索结果与相同当前版本。
3. **引用字段**：`Source = 修订ID/定位`（如 `G2/2.1`，重复编号为 `2.1#2`）；`SHA256` 是整份修订字节的摘要（不是片段摘要）；`Excerpt` 是原文子串（正文句子或仅标题命中时的标题），上限 240 字符，长句围绕命中词取连续窗口，匹配时使用 `normalizeText`（大小写与 `报警/警报→告警` 同义词归一化）但摘录仍取原文；`ResolveCitation` 打开前重查权限、摘要，并分别校验摘录是否在正文或标题中（不接受跨标题/正文边界的串）。
4. **越权与空命中**：不可见主体在目录中无条目；越权调用返回空结果 + `ErrDenied`，且不进入 Provider 实现（`contracttest.ReadCatalog` 先拒绝）；有权但无证据返回成功空结果。
5. **比较查询**：`Compare` 非空时逐版本取最佳小节，旧版在 `Source` 中明确标出；某个版本没有词项证据时跳过，不补造引用；全部无证据时返回空。
6. **导出字节**：与 `docs/plan/lab/approved.csv` 一致（49 字节，SHA-256 `5b4913c7033bac4b0e5e1034bc406ab1230496160c7c7458f45ac6049d4abe60`）；UTF-8 无 BOM、LF、末行 LF；值原样输出；单列空值写为 `""`，保证 CSV 回读保留缺测行；含 `LOCAL_ONLY_` 的列标记为仅本地并再次防泄漏拒绝。
7. **错误语义**：`ErrInvalid`（形状/参数非法）、`ErrUnsupported`（能力/版本未知或非数据修订）、`ErrDenied`（越权/仅本地列/无任务范围）、`ErrNotFound`（文件、修订、小节或当前依据缺失）、`ErrConflict`（重复修订/摘要不一致）、`ErrDisabled`（未配置）。
8. **定位唯一与空节**：重复数字标题按出现顺序得到稳定后缀 `#2`、`#3`…；已唯一编号不变；只有标题没有正文的小节不进入可引用集合，避免返回打不开的引用。

## 检索基线说明

- 分词前做小写化与口语归一化（`报警`/`警报` → `告警`），查询与正文使用同一规则，不偏袒任一侧。
- 词项：连续 ASCII 字母数字（保留 `30.0`、`10` 等数字）与独立单位（`°c`、`%`）；CJK 连续串取字符二元组，单字取该字。
- 打分：查询词项与文档词项的词频乘积之和，单文档词频封顶 3；整数打分，排序完全确定。
- 普通查询：只搜 `Current` 指定修订，按分数降序、定位升序取前 3；无命中返回空。
- 比较查询：`Current` + `Compare` 各取最佳小节（分数降序、定位升序），最多 3 条；旧版通过 `Source` 标明。
- **命中段落（`Passage`）**：`SearchQuery.Passage` 在普通与比较查询中都把摘录扩为**唯一且不超过 240 字**的命中整行（`matchedPassage`；不跨行、不放大歧义/超长行），仍为原文子串且可回查；未设置时保持句子/相邻句摘录。`learning.search` 的 Provider InputSchema 接受可选 `passage` 布尔参数。
- 摘录取节内最匹配句子（分数优先，同分取更长句）；需要两个事实时最多带入一个相邻句（仅当它补足查询词且原文连续引文不超过 240 字）；长句在命中词附近取连续窗口（上限 240 字，按 `normalizeText` 大小写+同义词归一化匹配并保留原文）；无句级命中时取最长句，若仅标题命中则取标题；均确保是原文子串且可回查。
- 同义表、分词与打分都集中在 `token.go` / `search.go`；替换为向量或其他检索器时，Provider、引用结构与前台不变。

## 记忆排序（#9，P1 · `contracts.MemoryRetriever`）

- **入口**：`learning.NewMemoryRanker()` 返回 `*MemoryRanker`，实现 `contracts.MemoryRetriever`：`Rank(ctx, contracts.MemoryQuery) ([]string, error)`。无状态、无外部依赖、无向量库/embedding；不读取、不保存、不上传查询，不解引用或加载正文；`Revision` 对排序器是不透明 ID。
- **输入**：宿主预过滤后的 `Allowed []MemoryCandidate{Revision, Title, Tags, UpdatedUnixNano}`、`Scope`（对排序器不透明）、已脱敏 `Text`、`Limit`。排序器只消费这些字段，不修改 `Allowed`/`Tags`；`Revision` 为空则忽略；同一 `Revision` 出现多次时取相关度最高的元数据（同分取更新时间较新，再同取先出现），输出去重。
- **排序**：相关度分数降序 → `UpdatedUnixNano` 降序 → `Revision` 升序；只返回 `Allowed` 内、去重、正相关的 ID，最多 `Limit` 条；不为凑数补无关项。
- **空与错误**：`Limit<=0`、无候选、无匹配均为成功空结果（`[]string{}`、`nil`）；取消/超时返回 `ctx.Err()` 且不返回部分结果（起始、候选循环中、循环后、排序后均检查）。`Scope` 不参与授权；排序器不访问 `Allowed` 之外的任何存储。
- **相关度基线**：复用 `learning.Search` 的本地词频（ASCII 数字/单位 + 中文二元组，词频封顶 3）；`Title` + `Tags` 是唯一排序文本，脱敏由宿主在调用前完成。
- **基础词表 v3**：`MemoryAliasVersion = 3`；`MemoryAliases()` 返回副本。版本 3 只保留**通用**措辞归一化：`报警/警报→告警`、`掉线/掉网/断网→断线`；**不含**需要业务上下文的 `火车→高铁`、`漏报/漏测→缺测`、`更正/修改→修正`（按 P4 评审 `6509136875` 从全局表移除，确有需要时由 P4 通过项目 `Tags` 表达），也不含 `交作业→报告` 之类单题短语。展开时最长键优先、再按字典序，结果不依赖 map 顺序。升级基础词表须同时升版本并更新 `testdata/memory_samples.json` 与 `testdata/memory_relevance.json`。**项目特有别名**仍由 P4 经用户确认后按项目/资料版本写入候选 `Tags`（如 S2/S11 的 rail-1 带 `应急/线路/保留/容量` 标签），不写入基础表；别名只影响相关性，不改变授权。
- **项目 `Tags` 承载业务别名**：`TestMemoryProjectTagsCarryBusinessAliases` 覆盖 P4 评审中的三对业务上下文词（`火车/高铁`、`漏报/缺测`、`修改/修正`）：全局词表 v3 下不命中；候选带项目 `Tags`（如 `火车/硬卧/普速`）后命中。说明 P4 的项目别名通道可用、全局表保持收窄；不把业务映射写回基础表。
- **对照样例**：`testdata/memory_samples.json`（9 候选、S1–S11），`TestMemoryRankSamplesS1ToS11` 校验版本/词表版本一致、输出 ⊆ `Allowed`、去重、上限、`first`、`mustNot` 与空结果。`testdata/memory_relevance.json` 与 P4 的 GPU 对照使用**同一 8 条元数据、12 个问题**，仅跑本地词频路径（无 GPU/网络）：字面 4/4、同义改写 **2/6**（v1 基线 1/6；v3 收窄后保留下来的为「警报→告警」「掉网→断线」；gap/report/fix/rail 四条同义改写均漏检，期望空）、无关 2/2 返回空；`TestMemoryLexicalRelevance` 断言结果并保留这些已知漏检。P4 评审的 4 条跨项目误召回回归在 `TestMemoryAliasGeneralWordingOnly`：`普速火车硬卧/高铁座位`、`漏报火警/缺测记录`、`修改壁纸/修正读数` 不命中，`掉线了/断线重连` 命中。样本小，只说明本组词频路径的效果，不宣称与向量持平或泛化准确率。
- **其他测试**：取消/超时/循环中/循环后/返回前取消（无部分结果）、排序与同分、`Limit`/重复 ID/空 ID/不凑数、重复 `Revision` 取最佳元数据且 `Limit` 按去重后计数、基础词表副本与通用归一化、P4 词表收窄/误召回回归、项目 `Tags` 承载业务别名、`Allowed` 与 `Tags` 不被修改、并发调用安全、`Allowed` 顺序无关与重复调用一致；`property_test.go` 另含固定种子的随机性质测试（300 轮：排序、重复合并、`Limit`、`Allowed` 成员不变量）；`memory_relevance_test.go` 为 12 问词频对照。
- **接线**：宿主构造 `ranker := learning.NewMemoryRanker()` 并传给 `synapse.View.Rank(ctx, use, text, limit, ranker)`；身份/受众/作用域/项目/用途/期限/替代/撤销过滤与加载前复核均由宿主负责（见 `docs/plan/handoff.md` 的 #9 部分）。本包不做宿主回退、不签发许可、不持久化。

## 实验 07 读数校验与更正（#6，P1）

按 #6 的八项决定实现：接收 `contracts.Reading` 与宿主组装的结构化 `Rule`，不新增 Provider/公共契约/版本；不解析自然语言、不分配持久 ID/摘要校验值、不写账本、不冻结待发/作废授权/发送（由 P4/P2/P3 负责，见 `docs/plan/handoff.md` 的“实验 07 更正接口”）。

- **入口**：`Evaluate(rule, readings)` 全表校验；`NewExperiment(taskID, rule, originalRef, readings, now)` 创建 rev 1；`Correct(Correction, now)` 追加修订并标记旧版被替代；`Reject(Correction, now, reason)` 记录拒绝；`Current()` 取最新；`Basis(currentGuide)` 检查依据；`LabRule("G1"/"G2")` 仅测试/教学样例。直接调用 `Evaluate` 同样拒绝空表、空/重复 `sample_id`、负 `elapsed_s` 与 `revision=0`（非有限值按 `unusable`/`Blocking` 行处理）；`NewExperiment` 另校验任务/原始引用/来源与有限值。`Report`/`Evaluation`/`Change`/`Correction` 等均带 JSON tag，可序列化；P4 据此分配 ID、记录摘要校验值、账本/回执与版本链。
- **Rule**：`GuideRevision/Section/Operator/Threshold/Unit/Consecutive/MaxIntervalSeconds`；比较符支持 `>=`、`>`、`<=`、`<`；样例 G1 用 `>`、G2 用 `>=`，阈值 30.0、单位 °C、连续 2 次、间隔 ≤10s、章节 `2.1`。触发取“末尾连续 `Consecutive` 个合格样本”，证据为这 N 个样本 ID；G2 三点连续会在第 2、3 点各触发一次（按逐对字面规则；`Consecutive=3` 时第 3、4 点各触发一次）。
- **整表语义**：按 `elapsed_s` 排序逐行评估（不是检索 top-3）；`Value==nil` 或 `quality=="missing"` 为缺测（不插值）；`0` 是有效值；间隔 `> MaxIntervalSeconds` 或时间不前进 → `Gap` 且中断连续；`quality` 非 `valid`/空 → `unusable`、`Blocking` 并中断；单位不符/缺失 → `unit-conflict`、`Blocking`、不换算。`Conclusion`：有触发 `triggered`；无触发但有 `Blocking` `needs-review`；否则 `no-trigger`。
- **Correct**：`Confirmation{TaskID, GuideRevision, SampleID, ConfirmedUntil}` 必须与实验任务、当前规则的指南、目标样本一致；`ConfirmedUntil` 必须严格晚于注入的 `now`（零值/等于截止/过期均 `ErrExpiredConfirmation`）。更正读数要求 `source`/`device` 明确、`quality=="valid"`、`value` 非空且有限、人工必须 `device=manual` 与 `source=manual-entry` 成对、不得以 `readings.csv` 作更正来源、单位与规则一致、`elapsed_s` 与当前样本一致、`revision` 严格大于当前样本。任何错误都不产生新修订、不改变当前报告；成功后旧报告保留（`SupersededBy`）、新报告 `Supersedes`、`Changes` 记录 before/after、`Corrections` 保留确认与备注。确认内容绑定与变更后作废旧确认由 P4 负责。
- **拒绝/过期**：`Reject` 只记入 `Rejected`，不产生新修订；过期/零/等于截止的确认拒绝且当前报告不变；接受或拒绝更正都不自动恢复外发（P4/P2）。
- **依据**：`Basis(currentGuide)` 返回 `current`/`mismatch`/`missing-current-guide`；缺当前指南提示不退回 G1/缓存（当前版本由 P4 从 `Manifest` 确定）。
- **原始行约定**：`revision=1`、`source=readings.csv`、`temp_c→°C`、`private_note` 不进入 `Reading`；`OriginalRef` 保留文件版本/引用（样例 `readings.csv@r1`）；`SampledAt` 仅在设备提供真实绝对时间时记录（CSV 相对秒数不填导入时间）；`Original` 不可变，旧报告保留原读数与触发证据。
- **样例结果**：G2 原始唯一触发 S3（证据 S2+S3）、S4 缺测、S5/S6 不触发；G1 无触发；接受 S3=29.9（probe-07/simulated，rev2）后无触发，旧报告标被替代且保留 30.2 与旧触发证据，`Changes` 记录 30.2→29.9；拒绝/过期保持 rev1；人工 rev2=29.9 后 rev3=30.3 恢复触发且两版证据保留；间隔 >10s/时间不前进/缺测中断连续；单位冲突与可疑读数进入 `Blocking`；`0` 有效。
- **阈值显示精度**：`Reason` 使用规则阈值的原始精度（`30.0` 保持 `30.0`，`30.04` 保持 `30.04`），不再用 `%.1f` 四舍五入；P4 的 `TestEvidenceKeepsRulePrecision` 覆盖。
- **非有限值与 JSON**：`Evaluate` 在返回的行副本中清空 `NaN/±Inf` 的 `Value`（保留原分类/原因/样本引用，不修改调用方输入；`valid`/`suspect` 记入 `Blocking`，`missing` 仍为缺测）；成功返回的 `Evaluation` 均可序列化，不可序列化的 `sampledAt` 直接报错；P4 的 `TestBlockingEvaluationJSON` 覆盖。
- **持久化/续接**：`Experiment` 可整体 JSON 往返（`Original`、`Reports`、`Rejected`、`Changes`、`Corrections`），恢复后可继续 `Correct` 并保留版本链；`state_test.go` 覆盖（P4 的 `lab07` 账本以同一结构保存并做摘要校验；跨端接续仍由宿主/P2 负责）。
- **测试**：`experiment_test.go` 11 项（Lab G2/G1、接受修订两版证据、拒绝/过期、确认与更正校验 17 子用例、人工与二次修订、间隔/缺测/连续次数、单位冲突/Blocking、规则与输入校验、不可变与 JSON 序列化、0 值更正）。

## 真实查询样例（P4 交接，2026-12-23）

| 场景 | 查询/操作 | 期望 | 测试 |
|---|---|---|---|
| 同义词 | `报警` / `警报` / `告警` 查 G2 现行版 | 返回 `G2/2.1`，摘录为原文「告警」，引用可解析 | `TestRealQuerySamples/synonym`、`TestLongSynonymExcerpt` |
| 长句 | 400 字 + 末尾「报警阈值为30度。」，查 `告警` | 命中且摘录保留原文「报警」，≤240 字，可解析 | `TestRealQuerySamples/long-sentence`、`TestLongSynonymExcerpt` |
| 旧版引用 | `为什么两组报警结论不同？`，`Current=G2, Compare=[G1]` | 返回 `G2/2.1`（达到或超过 30.0）与 `G1/2.1`（严格大于 30.0）；旧版 `Current=false` 仍可解析；普通查询只回 G2 | `TestRealQuerySamples/old-version`、`TestSearchEvidenceViaCatalog` |
| 重新导入 | 移除 `r1` 后换内容/换文档重导；同字节恢复；再导入 `r2`；讲义同字节/换内容重导 | 换内容/换文档 `ErrConflict`；恢复前旧导出 `ErrNotFound`；同字节恢复后导出与 `approved.csv` 一致；`r2` 可选、`r1` 不变；讲义同字节旧引用可解析，换内容旧引用 `ErrConflict` | `TestRealQuerySamples/reimport`、`TestRemovedCSVSelectionCannotChangeSource` |
| 阈值精度 | Rule 阈值 `30.04`、连续 1 次 | `30.02` 不触发、`30.04` 触发；原因文本保留 `30.04` | `TestEvidenceKeepsRulePrecision` |
| 命中段落 | `触发条件`，`passage=true`（普通与比较） | 摘录扩为完整命中行，保留 10s/缺测条款；未设置保持窄句；Provider 接受 `passage` 布尔、拒绝非布尔/未知字段 | `TestSearchPassageCurrentAndCompare`、`TestSearchPassageThroughProvider` |

> 说明：以上为合成样本与离线验证；跨重启绑定修订身份仍归宿主，P4 证据补丁只覆盖单个 Store 生命周期。

## 工作台与教学材料验收（P4 交接，2026-12-25；2026-12-26 补五口径与 L3；2027-01-01 对齐 character4@02ea679a）

按 `docs/plan/peripherals.md`「P1 下一步可验证不同讲义、单位冲突和教学解释」执行；P1 只改 `internal/learning`（及本文件/L3 字段文档），未改宿主/前端。2027-01-01 P1 已同步到 `character4@02ea679a`（P4 的 0.8.1 集成基线，含跨端报告续接与五口径工作台），本轮基线离线测试通过。

**已复跑**
- `go test -count=3 -p 1 -tags=mesh -run 'TestDeviceMesh|TestDeviceReview|TestReadCatalog|TestCapabilityPortLocalLanes|TestCapabilityToolRoundTrip|TestP4JointHandoff' ./cmd/rhyax ./internal/bridge ./internal/rhyax ./internal/extensions/devices`：4 包全部通过（3 轮，12-25 基线；12-26 仅改 Skill/字段/测试，另行复跑 `TestDeviceReview`）。2027-01-01 另复跑 `go test -count=1 -tags mesh -run '^(TestDeskLabReview|TestDeskLabConcurrentConfirm|TestDeviceReview)$' ./cmd/rhyax` 通过（2.032 秒，未加 `-race`）。
- `internal/learning` 92 项、`-count=3`、`-shuffle=on`、`go vet`、`gofmt`；语句覆盖 98.6%。

**不同讲义**
- 模块层：`LabRule("G1")` 严格 `>` 与 `LabRule("G2")` `>=` 在同一原表上分别得到「G1 无触发 / G2 在 S3 触发（证据 S2+S3，S4 缺测，S5 单独不触发）」；`Basis` 对 G1 当前/缺失返回 `mismatch`/`missing-current-guide`；测试 `TestExperiment07LabG1StrictThreshold`、`TestExperiment07LabG2AndBasis`、`TestRealQuerySamples/old-version`。
- 宿主/工作台（只读核对，不改）：`mountGuides` 仅当集合 `lab-07`、当前 `G2`、G1/G2 与 `readings.csv` 字节摘要均匹配已评审版本时加载实验 07；G1 为当前、讲义/原表改动或缺失时工作台不加载（`ready=false`、`lab07_report` 报错、重启不显示历史结论），与「缺现行 G2 不采用旧版或缓存」一致；`TestDeviceReview` 覆盖卸载后无缓存结论。**P4 口径（2026-12-26）**：G1 的 10 秒上限注明来自采样周期的推断，G2 才明确超过 10 秒中断；计算规则保持现状。Skill/教学证据已更新，`TestLab07TeachingEvidence` 覆盖。

**单位冲突**
- 模块层：原表某行单位不符/缺失 → 该行 `unit-conflict` + `Blocking`（问题行与原因保留、不换算、中断连续），无触发时 `conclusion=needs-review`；周围有效对仍可触发；更正 `°F` → `ErrUnitConflict`，旧报告不变。测试 `TestExperiment07UnitConflictAndBlocking`、`TestExperiment07ConfirmationAndCorrectionValidation`。
- 宿主/工作台（只读核对，不改）：固定教学包只接受 `unit="°C"`（`lab07.sample` 校验 `S3/°C/elapsed=20/rev>1`；`lab07.manual` 固定写 `°C`；`Peripherals` 当前仅 `sensor.temperature`/`simulated`/`°C`），因此当前工作台固定包无法产生单位冲突路径；扩展单位/来源需 P4 先审核规则并开放字段（P4/P3 边界）。

**教学解释与五口径（P4 #6，2026-12-26）**
- `lab07/SKILL.md` 已更新：G1 10s 推断/G2 显式 >10s；初版 G2 在 S3 触发（证据 S2、S3）、S4 缺测、S5 单独 31.0 只有一次、S6 29.7 不满足；摘要须说明 S5/S6 未触发原因；有效读数已触发告警时保留告警并展示异常读数/原因，异常点不拼证据、不参与连续计数；界面从报告读取讲义/测点/单位（当前仅 G2/S3/°C，不自动换算）；跨端/过期操作/旧授权说明；拒绝/待确认/过期不当作已更正、禁止自动发送。
- `TestLab07Helpers` 断言 Skill 关键约束；`TestLab07TeachingEvidence` 锁定：报告 `rule.guideRevision/section/unit` 字段、S5/S6 原因、S5=°F + S6=31.0 时 S3 触发保留、S5 blocking、S6 不跨异常点拼接、G1 对照无触发；`TestExperiment07UnitConflictAndBlocking` 保留 triggers+blocking 时 `conclusion=triggered`。
- **页面/摘要已由 P4 接入**：`character4@02ea679a` 的 `web/src/station.ts` `renderReview` 已改用 `showReport`/`labSources`/`renderProbe`，从报告读取讲义、测点、单位、触发证据、异常与未触发原因；`docs/plan/learning-mobile.md` 记录桌面/390/340 窄屏验证。P1 未改前端；Android 独立应用/手机配对仍待 P4。
- 跨端续接已由 P4 落地：`desk.labAllow`/`desk.labRevoke`/`desk.lab`；`docs/plan/learning-crossend.md` 记录 Windows/Linux 实机续接（授权、版本确认、撤销/断线/过期、重启、乙端零文件）。P1 的 `Experiment` JSON 恢复后继续更正用例保留（`state_test.go`）；P1 未独立重跑物理跨机，不代为宣称。单位冲突目前只在模块层可达（固定工作台只接受 °C），扩展单位/来源前由 P4 单独核对。

**L3 手机端 / Android 字段与样例**
- 字段/状态文档：`docs/plan/learning-mobile.md`；样例：`testdata/mobile_lab07_samples.json`（7 个状态：未加载、基线、接受 29.9、待确认、拒绝、触发+异常、预览）；`TestMobileLab07Samples` 校验 `current`/`previous`/`comparison` 与引擎一致、摘要等于当前报告 SHA-256、S5/S6/异常证据/预览与规则一致。
- 字段来源：`labView`（`ready/sources/task/digest/current/previous/comparison/pending/rejections`）、`Report`/`Evaluation`/`Reading`/`Correction` 与 `labDraft`；P4 已接工作台/跨端传输，Android 独立应用与手机配对仍待 P4。

**P1 跨端验收（用例 A/B）与同任务检索（2027-01-01）**
- 文档/对照：`docs/plan/learning-crossend.md`（P4 的 Windows/Linux 实机续接 + P1 离线语义/同任务检索）；期望证据：`testdata/crossend_lab07.json`、`testdata/same_task_retrieval.json`；测试：`TestCrossEndLab07Acceptance`、`TestSameTaskGuideRetrieval`。
- P1 离线语义：A 端 G2/G1 资料卡、G2 在 S3 触发（S2/S3）、S4 缺测、S5/S6 未触发、S2/S3 导出=approved.csv 且无泄漏；**B 端只 G1**（无原表）：G1 切片复核 `no-trigger`、G2/原表不可读、A 的 G2 引用不可解析、不可导出；A 接受 S3=29.9→rev2 无触发/旧版保留；拒绝/过期/错任务/错讲义/错样本/旧修订均不改报告；整份 `Experiment` JSON 副本可续接且不污染原副本；移除 G2 后 `missing-current-guide`/`mismatch`，B 的 G1 不作为 A 的回退。
- **P4 已落地的跨端实测**：`desk.labAllow`/`desk.labRevoke`/`desk.lab`；`docs/plan/learning-crossend.md` 记录 Windows/Linux 实机续接（按设备授权、版本确认、撤销/断线/过期、重启、乙端零文件）。P1 未独立重跑物理跨机；P1 在 `character4@02ea679a` 上复跑 `TestDeskLabReview`/`TestDeskLabConcurrentConfirm`/`TestDeviceReview` 通过（无 `-race`）。**仍不宣称**：跨主机 `requires.material` 物理链路、Android 真机、异用户证据回传与 `#33` 四台物理端验收。
- **P1 同任务检索**：`TestSameTaskGuideRetrieval` 覆盖 T07 的 A（G2 现行 + G1 归档）、B（只 G1）与其他任务 X1。**授权过滤**单独记录：非所有者 `ErrDenied`；B 检索只在 G2 出现的词 0 命中、`Current=G2`/解析 A 的 G2 引用均 `ErrNotFound`；B 的 G1 仍可检索/解析。**语义匹配**单独记录：当前版 `触发条件` 仅 `G2/2.1`；`Compare=[G1]` 得 `G2/2.1`+`G1/2.1`；`告警/报警/警报` 均命中 `G2/2.1`（摘录含“告警”）；比较问题分别含“达到或超过 30.0”与“严格大于 30.0”；`今天天气怎么样` 0 命中；`Passage` 返回含“告警”的单行。**同任务范围**：X1 虽含“告警”但不进入当前版或比较检索。**读数修订衔接**（`correction-keeps-retrieval`）：接受 S3=29.9→rev2、旧 rev1 保留且 `Basis("G2")` 仍当前；修订后 A 仍得 `G2/2.1`+`G1/2.1`、B 仍只有 `G1/2.1` 且不能解析 A 的 G2 引用，检索不新增导出/文件。P1 未改 host/transport；待 P4 在 #18 复核。

## 验证

```sh
go test -count=1 -v ./internal/learning/...
go test -count=1 -run '^(TestMemory|TestExperiment07|TestRealQuery|TestLab07|TestSearchPassage|TestLongSynonym|TestRemovedCSV|TestEvidenceKeeps|TestBlockingEvaluation|TestReviewPR15|TestSelfReview|TestRound3|TestProperty)' -v ./internal/learning   # 含 TestMemoryLexicalRelevance
go vet ./internal/learning/...
gofmt -l internal/learning
go test -count=1 ./internal/learning/... ./internal/contracts/... ./internal/bridge/... ./internal/mesh/...
go test -count=3 ./internal/learning/...
go test -count=2 -shuffle=on ./internal/learning/...
go test -count=1 -coverprofile=cover.out ./internal/learning/...   # 语句覆盖 98.6%
go test -count=1 -run '^(TestSameTaskGuideRetrieval|TestCrossEndLab07Acceptance)$' -v ./internal/learning
go test -count=1 -tags mesh -run '^(TestDeskLabReview|TestDeskLabConcurrentConfirm|TestDeviceReview)$' ./cmd/rhyax
# P4 外设/工作台交接复测（P1 只读复跑）
go test -count=3 -p 1 -tags=mesh -run 'TestDeviceMesh|TestDeviceReview|TestReadCatalog|TestCapabilityPortLocalLanes|TestCapabilityToolRoundTrip|TestP4JointHandoff' ./cmd/rhyax ./internal/bridge ./internal/rhyax ./internal/extensions/devices
```

本次运行记录（2026-12-26 基线，Windows x64，Go 1.25.0，离线、无密钥；含 #9 记忆排序与词表 v3、实验 07 五口径教学证据、L3 手机样例、P1 跨端语义、证据补丁、真实查询与 Passage/状态续接）：

- `go test -count=1 -v ./internal/learning/...`：**92 个测试全部通过**（含 `p1_review_test.go` 4 项、`selfreview_test.go` 13 项、`round3_test.go` 16 项、`property_test.go` 6 项、`memory_test.go` 12 项、`memory_relevance_test.go` 1 项、`experiment_test.go` 11 项、`evidence_regression_test.go` 3 项、`adjacent_test.go` 2 项、`experiment_json_test.go` 1 项、`realquery_test.go` 1 项、`lab07_test.go` 2 项、`passage_test.go` 2 项、`state_test.go` 1 项、`mobile_samples_test.go` 1 项、`crossend_test.go` 1 项、`sametask_test.go` 1 项）。
- `TestSameTaskGuideRetrieval`（`authorization-filter`、`semantic-matching`、`task-scope`）通过；`go test -count=1 -run '^(TestSameTaskGuideRetrieval|TestCrossEndLab07Acceptance)$' -v ./internal/learning` 通过。
- `go test -count=1 -run '^(TestRealQuerySamples|TestLab07Helpers|TestLab07TeachingEvidence|TestMobileLab07Samples|TestCrossEndLab07Acceptance|TestMemoryProjectTagsCarryBusinessAliases|TestSearchPassageCurrentAndCompare|TestSearchPassageThroughProvider|TestExperiment07StateRoundTrip)$' -v ./internal/learning`：通过（真实查询、lab07 教学证据与五口径、L3 手机样例、P1 跨端用例 A/B、项目 Tags 业务别名、Passage 与状态往返）。
- `go test -count=1 -run '^TestExperiment07' ./internal/learning`：11 项通过（G2/G1 样例、接受 S3=29.9 两版证据、拒绝/过期、确认与更正校验 17 子用例、人工与二次修订、间隔/缺测/连续次数、单位冲突/Blocking、规则与输入校验、不可变与 JSON 序列化、0 值更正）。
- `go test -count=1 -run '^TestMemory' ./internal/learning`：13 项通过（S1–S11 子用例、取消/超时/三段取消、排序、上限/重复/空 ID/最佳重复元数据、基础词表 v3 与副本、P4 词表收窄 4 条回归、项目 Tags 业务别名、Allowed 顺序无关、不修改 Allowed、Tags 承载别名、并发安全、12 问词频对照）。
- `go vet ./internal/learning/...`：通过；`gofmt -l internal/learning`：无输出。
- `go test -count=1 ./internal/learning/... ./internal/contracts/... ./internal/bridge/... ./internal/mesh/...`：通过（`contracttest`、`bridge`、`bridge/synapse`、`mesh`、`memorysync` 基线无回归）。
- P4 外设/工作台交接命令（`-count=3`，12-25 基线）4 包通过（3 轮）；12-26 改动后复跑 `go test -count=1 -tags=mesh -run '^TestDeviceReview$' ./cmd/rhyax` 通过（新 Skill 文本仍满足工具/加载断言）。
- 语句覆盖率 **98.6%**（`go tool cover -func`；剩余为防御性分支与 P4 在 `provider.go` / `lab07.go` 入口中的部分分支）。
- **2027-01-01 增量验证（`character4@02ea679a`，Windows x64，Go 1.24.4，离线）**：`go test -list '^Test' ./internal/learning` 为 **92** 项；`-count=1`、`-count=3`、`-count=2 -shuffle=on` 全部通过；`go vet`/`gofmt` 干净；覆盖率 **98.6%**；`TestSameTaskGuideRetrieval` 通过；P4 的 `TestDeskLabReview`/`TestDeskLabConcurrentConfirm`/`TestDeviceReview` 复跑通过（2.032 秒，未加 `-race`，本机无 gcc）。
- 重点样本：
  - `TestSearchEvidenceViaCatalog`：`G2/2.1`、`G1/2.1` 两条来源的摘要/摘录与 `search-result.json` 完全一致；越权主体被拒且 provider 调用数不增加。
  - `TestExportMatchesApprovedArtifact`：导出字节与 `approved.csv` 逐字节一致、49 字节、摘要一致；不含 `LOCAL_ONLY_`、`private_note` 与其他读数。
  - `TestImportOrderDoesNotChangeActiveVersion`：两种导入顺序得到相同清单与相同检索结果，当前版本均为 `G2`。
  - `TestRevokeGuideLeavesOnlyCurrent`：移除 G1 后仅返回 `G2/2.1`，旧引用解析返回 `ErrNotFound`。
  - `TestMissingCurrentGuideReportsGap`：移除 G2 后检索报 `ErrNotFound`，不偷偷使用 G1 或缓存。
  - `TestCitationResolutionRechecks`：篡改摘录/摘要、非法定位、缺失小节、越权均被拒绝。
  - `TestExportAfterProbeRevisionKeepsOriginal`：追加 `r2`（S3=29.9）并设为当前后，`r2` 导出反映更正，`r1` 原件仍可导出用于审计。

### P4 复测修复（PR #15）

对应 P4 在 #15 的 5 项问题，均保留等价回归测试（`p1_review_test.go`，含 P4 原用例）：

1. 同一修订预览被修改后导出值变化 → `Index` 返回深拷贝（`cloneRevision`/`cloneTable`），存储与预览隔离；
2. 单列导出空值产生裸空行被 CSV 读取器跳过 → 单字段为空写 `""`，`S3/S4/S5` 回读保留 3 行与中间空值；
3. 重复 `2.1` 小节定位冲突 → 重复编号获得稳定后缀（`2.1`、`2.1#2`），已有唯一编号兼容；
4. 仅标题命中返回打不开的引用 → 空正文小节跳过；仅标题命中且正文有内容时以标题为可解析证据；
5. 长句截断丢失命中词 → 摘录围绕命中词取连续窗口（≤240 字），保留命中且可回查。

### 自审第二轮（P4 复测之后）

再跑一轮对抗测试（`selfreview_test.go` 13 项 + `property_test.go` 4 项），发现并修复 2 个真实缺陷：

1. **长句窗口匹配对 ASCII 大小写敏感**：查询 `gpu` 命中 `GPU` 时窗口按原样搜索找不到术语，退化为取前 240 字并丢失命中词。改为逐字符小写比较匹配，窗口仍返回原文子串（保留原大小写）。
2. **引用摘录跨标题/正文边界被接受**：`ResolveCitation` 原先用 `Heading+"\n"+Text` 整体判断，会接受 `备\n温` 这类伪摘录。改为分别校验摘录是否在正文或标题中，跨边界串返回 `ErrInvalid`；仅标题证据仍可解析。

自审覆盖并保留：长句仅命中大写 ASCII 词、长标题证据、三个重复小节的后缀（`2.1`、`2.1#2`、`2.1#3`）、`Manifest` 隔离、多字段 CSV 引号/逗号/空值回读、导出预览深层隔离、未标记私有列的 `LOCAL_ONLY_` 字节防线、数字与单位查询、空标题文档、比较模式上限与顺序、严格参数、禁用存储，以及窗口/切节/句切分/分词的不变量属性测试（固定种子）。

### 第三轮（边界与分支覆盖）

按覆盖率与随机顺序再补一轮 `round3_test.go`（16 项）与 `property_test.go`（1 项编码器边界）：

- **上下文取消**：`Index`/`Search`/`SetCurrent`/`Remove`/`Manifest`/`ResolveCitation`/`Export`/`Provider.List`/`Provider.Invoke` 均原样返回 `ctx.Err()`；`SetCurrent` 越权返回 `ErrDenied`。
- **Provider 边界**：nil provider 返回 `ErrDisabled`；`To`/`From`/`TaskID` 不匹配返回 `ErrDenied`。
- **检索边界**：空/空格文本与当前版本 `ErrInvalid`；纯标点查询成功空结果；`Current` 指向数据修订 `ErrNotFound`；比较查询去重、跳过缺失/非指南/无证据版本；当前版无证据但历史版有时仍引用历史版；普通检索按分数排序、同分按定位、最多 3 条。
- **导入/编码**：无来源 `ErrInvalid`、负采样间隔 `ErrInvalid`、空白 DocID/修订 `ErrInvalid`；按 `.md`/`.txt`/`.MD`/`.csv` 推断类型，`.json` 返回 `ErrUnsupported`；来源只保留文件名；BOM+CRLF CSV；首列为空回退 `row-N`；空/仅表头/空表头/错列/重复行 ID 均 `ErrInvalid`。
- **导出/引用**：多列空值与列顺序按选择输出；空白收件人 `ErrInvalid`；未标记私有列的 `LOCAL_ONLY_` 字节防线；`rev/`、`/1.1`、`rev/1.1/extra`、`rev/9.9`、数据修订引用、空白摘录分别被拒；移除后重复使用修订 ID 时旧摘要 `ErrConflict`、新引用可解析。
- **编码器**：`%`、独立 `°`、`30.0°C` 词项；空白输入无词项；ASCII 小写归一。
- 顺带清理两处不可达分支（无句子回退、窗口 clamp 后的负值判断），覆盖率由 92.7% 提升到 99.0%。

## 已知限制

- 词频基线不做 IDF/语义相似度；`为什么两组报警结论不同` 依赖同义归一化 + 比较查询逐版本取最佳小节；同义改写的更广覆盖留待 #9 P1 评估。
- 记忆排序同为基础词频基线：同义改写依赖基础词表 v3（仅通用告警/断线措辞）与宿主写入 `Tags` 的项目别名；业务上下文映射（火车/高铁、漏报/缺测、更正/修正）不进全局表，项目别名不在基础表中；不做向量/embedding，不加载正文；`Allowed` 的过滤、过期/替代/撤销与加载前复核全部由宿主负责（本包只验证只消费 `Allowed`）；P4 已在 `internal/bridge/synapse/learning_test.go` 用真实排序器联合回归（版本、跨项目隔离、空命中、过期、撤销）；本地还临时验证过真实 `MemoryRanker` 接入 `rhyax` 引擎后的命中/权威空结果（临时文件未提交）。
- 词频对照（`testdata/memory_relevance.json`）使用 P4 GPU 对照的同一 8 条元数据/12 问，仅 12 题的合成小样本：字面 4/4、同义改写 2/6（v1 1/6；v3 只保留警报→告警、掉网→断线）、无关 2/2；gap/report/fix/rail 四条同义改写仍漏检，未加单题短语或业务上下文映射；不能据此宣称与向量持平或泛化准确率。P4 评审 `6509136875` 的 4 条跨项目误召回回归已加入 `TestMemoryAliasGeneralWordingOnly`；通用别名如需扩展仍须按“不跨项目误召回”标准验证。
- `MemoryRanker` 对 `Allowed` 中重复 `Revision` 取相关度最高的元数据（同分取更新时间较新，再同取先出现）；`Limit<=0` 返回空；`ctx` 取消/超时返回 `ctx.Err()` 且不返回部分结果。
- 实验 07：`Experiment` 仅进程内、非并发安全（宿主按任务串行访问）；报告/修订/拒绝/依据由 P4 保存到账本、分配持久 ID 与摘要校验值；确认的内容绑定与失效、待发冻结、原授权作废、乙端零文件由 P4/P2/P3 负责；探头离线/最后有效采样时间/人工录入 UI 与真实设备由 P3 负责；真实查询样例已补（合成材料），跨重启修订身份仍归宿主（P4 证据补丁只覆盖单个 Store 生命周期）；P4 已完成实验 07 跨端报告续接与 Windows/Linux 实机记录（`docs/plan/learning-crossend.md`），P1 未独立重跑物理跨机；P3 真机/Android 仍待。
- 实验 07 的 `Rule` 由宿主按当前指南、章节引用与学生确认组装；`LabRule` 的 G1/G2 参数仅供样例与测试，不在业务代码中解析讲义自然语言。
- 工作台/教学验收边界（2027-01-01 更新，`character4@02ea679a`）：固定教学包仅当集合 `lab-07`、当前 `G2`、G1/G2/readings 字节摘要均匹配已评审版本时启用；G1 为当前、自定义讲义、单位/来源扩展均需 P4 先审核规则并开放宿主路径。单位冲突目前只在模块层可达（工作台固定包仅接受 `°C`）。P4 #6 五口径已落地到 P1 教学证据/Skill/测试；**工作台页面已由 P4 接入**（`renderReview`/`showReport`；桌面/390/340 窄屏验证，见 `docs/plan/learning-mobile.md`）；**跨端报告续接/按设备授权/版本确认/拒绝过期/乙端零文件已由 P4 落地并在 Windows/Linux 实机记录**（`docs/plan/learning-crossend.md`）；P1 补了同任务检索/授权过滤/语义匹配离线证据（`TestSameTaskGuideRetrieval`、`same_task_retrieval.json`）与 `Experiment` 状态往返测试。Android 独立应用/手机配对、异用户/公网/NAT、跨主机 `requires.material` 物理链路不在 P1 本轮已验范围。
- CSV 以首列作为行 ID；首列为空时回退为 `row-N`；要求首列 ID 唯一。导出按 `Selection.Rows`/`Columns` 的请求顺序输出。
- `Store` 进程内存储；跨重启持久化、多集合并发管理与许可证校验由角色 4 的宿主接。
- 已实现 L1/L2、Provider/Draft、#9 本地 Rank、实验 07 读数校验/更正、真实查询检索样例、Passage 命中段落、整份实验状态续接、P4 #6 教学证据（Skill/测试）、L3 手机端字段/样例、P1 跨端离线验收（用例 A/B）与同任务检索（授权过滤/语义匹配/任务范围）；教学 Skill 由 P4 加入、P1 按五口径更新；**跨端宿主/配对/传输/工作台与工作台页面已由 P4 落地**（P4 Windows/Linux 实机记录见 `docs/plan/learning-crossend.md`；Android 独立应用/手机配对、异用户/公网/NAT、跨主机 `requires.material` 物理链路与 #33 四机验收仍待后续）。
