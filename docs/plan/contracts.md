# 公共接口 v1 · 四个角色的并行开发基线

[总计划](README.md) · [可读取的 JSON 样例](lab/exchange.json) · [故障演示](lab/README.md) · [变更讨论 #6](https://github.com/doc66666/Rhyaxon/issues/6)

**在自己的 `character1`、`character2`、`character3` 或 `character4` 分支运行。前三人的 PR 目标均为 `character4`。** [切换分支与交接条件](../../CONTRIBUTING.md)

已提供 [Go 类型与接口](https://github.com/doc66666/Rhyaxon/tree/character4/internal/contracts)、[离线替身与测试](https://github.com/doc66666/Rhyaxon/tree/character4/internal/contracts/contracttest) 和[默认关闭的外部适配层](https://github.com/doc66666/Rhyaxon/blob/character4/internal/bridge/external.go)。业务代码只依赖 `github.com/doc66666/Rhyaxon/internal/contracts`，测试另引入其 `contracttest` 子包。Go 接口约束本机模块，JSON 约束可交换字段。2 负责网络编码，4 维护公共语义。当前没有新增 HTTP 入口，也未在 Rhyax 中挂载任何模块。

```sh
go test -count=1 -v ./internal/contracts/... ./internal/bridge/...
```

无需密钥、网络、真机或其他模块进程。Go 版本按仓库 `go.mod`。用 `contracttest.Load(t)` 取得独立的 `Lab`，包括固定时钟、身份、讲义路径、外设读数和批准文件的比对值。以下测试可直接按名字定位，复制到自己的模块后换掉**自己负责的实现**，保留另一端替身。

| 角色 | 测试入口 | 替换哪一端 |
|---|---|---|
| 1 · `character1` | [`TestLearningEvidenceAndExport`](https://github.com/doc66666/Rhyaxon/blob/character4/internal/contracts/contracttest/catalog_test.go) | 保留 `ReadCatalog`，注入自己的 `Provider`。从 `Lab.Dir` 读取两版讲义和原始 CSV。独立实现 `Draft.Export`，再与样例比对 |
| 2 · `character2` | [`TestHandoff`、`TestConcurrentOperationsAndReplays`](https://github.com/doc66666/Rhyaxon/blob/character4/internal/contracts/contracttest/executor_test.go) | 保留 `NewExecutor(lab.Clock)`。测试端通过 `Allow(lab.Owner, lab.Request)` 预置模拟许可。把直调改成两进程 `Send → Accept`、`Query → Lookup`，在链路上丢第一次回复 |
| 3 · `character3` | [`TestDeviceViewsAndRevocation`](https://github.com/doc66666/Rhyaxon/blob/character4/internal/contracts/contracttest/catalog_test.go) | 保留 `ReadCatalog`，把 `ReadProvider` 换成接模拟 MCP 服务的设备模块。记录实际驱动调用数。用 `sensor.json` 校验读取结果 |
| 4 · `character4` | [`TestExternalBoundary`](https://github.com/doc66666/Rhyaxon/blob/character4/internal/bridge/external_test.go) | 零值拒绝，显式注入测试执行器才可调用。后续负责真实授权、目录、账本、接线、应用入口和联验 |

**交接前允许保留的差异**　1 与 3 各自保留学习记录和驱动模型，约定 `Reading` 为交接格式。2 可保留自己的传输分帧、连接状态与暂存实现，仅交接 `Request`、`Operation`、`Receipt` 和受控文件引用。模块独测通过后，4 才在 `internal/bridge` 处理单位、字段、引用解析、撤销传播和生命周期。首轮无需提前实现对方服务或改核心来接线。

## 谁调用谁

| 契约及本地操作 | 提供者 → 使用者 | 输入与结果 |
|---|---|---|
| `Provider.List`、`Provider.Invoke` | 1、2、3 → 4 | 1 提供 `learning.search`，2 提供 `mesh.peers`、`mesh.route`、`mesh.propose` 与 `screen.request`，3 提供 `device.read` 和允许的 MCP 工具。调用上下文由宿主传入。列表返回能力名、提供方、版本、读写/外发分类、可见范围、参数与结果模式、在线状态和到期时间 |
| `Catalog.List`、`Catalog.Propose` | 4 → 前台 Axon、本机 UI、2 | 按身份、受众、可用性和本次任务过滤。读请求在已授权范围执行，需确认则只给草稿号和预览。审批决定由认证用户另交，模型没有批准接口 |
| `Draft.Export` | 1 → 4、2 | 固定项目版本、选择行列、用途和接收者，生成独立字节与摘要。用户明确批准，4 的适配层核验通过，2 才能传输。对方无权按来源定位反查原件 |
| `Transport.Offer/Send/Query` | 2 → 4 | 按用户关系找入口，给出经认证的来源、目标、授权引用、动作与稳定 ID，返回传输状态。收到提议时对方可缩小范围或拒绝 |
| `Executor.Accept/Lookup/Cancel` | 4 → 2 | 接受已验证的结构化请求，输出接单号、拒绝原因或已存回执。首轮 `artifact.import` 由 4 的受限接收器核验 2 已暂存的文件，仅向该任务专属目录发布 |
| `TaskStore.Commit/Snapshot/After` | 4 → 2 | 2 提交计划、交接或纠偏意图及预期版本，4 在权威节点串行提交。2 按最后连续序号同步受限状态。1、3 的页面只消费获准投影 |

**目录和权限**　提供方拥有业务校验，4 统一做身份与授权检查，2 在传输前和接收后校验对端。实际执行节点最后再校验一次。调用使用 `ctx + 已验证主体 + 任务范围 + 能力与版本 + 参数 + 限时许可`。`from` 只供比对，不能作为认证。返回限长摘要、结构化数据或产物引用、来源和错误码。外设凭据、私有上下文和原始提示不能作为结果。

**依赖方向**　各模块仅依赖公共契约。4 在宿主装配提供方，1 通过目录请求外设，3 发布能力变化，2 订阅脱敏增量。每个领域保留自己的状态，禁止跨包写表或改另一模块的内部对象。无网络仍可用本地学习功能，未安装扩展时目录可为空。

## 参数、授权与失败约定

- **已验证主体。** 宿主从已认证连接或本机登录态构造 `Principal{Subject, Node, TaskID, Audience}`，四个字段均不从 JSON 读取。`Node` 含所属网络。`Audience` 仅选择视图，不能授予权限。对端传入的 `from`、任务、目标逐项比对，审批和读取回执也重查权限。
- **本机读取。** `Provider.List` 按当前主体过滤，`(provider, name, version)` 唯一定位一种能力。`Request.arguments` 是该能力的 JSON 对象。本地请求 `from = to = Principal.Node`。`Catalog.Propose` 在成功时只返回 `result` 或 `pending` 之一。`Result` 仅带获准的摘要、结构化数据、引用或产物。不可见主体无目录条目，越权请求返回空结果和 `ErrDenied`。有权搜索但无可见命中，成功返回零条引用。
- **检索和选段。** `learning.search` 入参为 `SearchQuery`，见 [query](lab/exchange.json)。[响应样例](lab/search-result.json)的 `sources` 按版本和小节定位，`sha256` 为对应讲义的完整字节摘要。`Draft.Export` 接受 `Selection`，包含资料集、不可变修订、行、列、用途与收件人。样例选 `S2,S3` 和 `sample_id,elapsed_s,temp_c`。`Exported.Content` 只在本地交付，批准前不交给传输层。原文路径、索引和私有备注不得入帧。
- **设备和网络。** `device.read` 入参为 `{"device":"probe-07"}`，`Result.data` 为 [Reading](lab/sensor.json)。无读数时 `value` 为 `null`。只可见用户可看到授权摘要，不能读取。`mesh.peers` 输入 `{}`，`Result.data` 为 `VisiblePeer[]`，路由取 `direct`、`relay` 或 `offline`。`mesh.route`、`mesh.propose`、`screen.request` 是后续能力，具体载荷在 #6 协商后再启用。
- **提议与批准分离。** `Approval` 在宿主保存不可变快照。用户确认页须展示动作、双方、范围、有效期、材料及摘要。`Decision` 带审批编号、预期修订与摘要，角色 4 的宿主校验身份和快照后原子生效。拒绝不签发许可。重放或版本失效返回 `ErrConflict`。`grantRef` 只是查找许可的引用，模型不得直接访问 `Approver`，传输协商 `Terms.Willing` 也不能批准执行。
- **错误与状态。** 形状非法用 `ErrInvalid`，能力或版本未知用 `ErrUnsupported`，关闭和离线分别用 `ErrDisabled` 和 `ErrOffline`。接口错误用 `errors.Is` 判断，不上送原始错误文本。收到有效 `Receipt` 后按 `status` 判断。请求超时、断线或查询无记录均不能推断写入失败。先按原操作查询，未能核实的写入进入人工复核。所有接口接受 `context.Context`，停止等待不会撤销已发生的动作。

## 一次交接的标识与状态

| 标识 | 生成与变化 |
|---|---|
| `taskId`、`stepId` | 任务发起端生成不透明唯一编号。计划内的步骤保持稳定。跨用户只暴露协商范围的子任务编号，父子映射留在发起端 |
| `planVersion`、`attemptId` | 权威节点改计划时升版本。授权一次新执行时换尝试号和租期，重发不换。旧尝试不能推进新步骤 |
| `operationId` | 每项预期的外部动作一个编号。丢回执、换链路、恢复时不变。修改收件人或正文须冻结旧操作、确认旧结果，再创建新动作并重新获批 |
| `messageId`、帧号、`seq` | 同一消息重发不换消息号。帧号仅在连接内有意义。`seq` 是权威节点提交的任务事件序号，按任务递增。对外另建连续投影序列，不能泄漏私有事件 |
| `grantRef` | 指向经验证的授权，绑定双方身份、操作、参数与材料摘要、计划版本、权限版本及有效期。收到撤销立刻阻止后续调用，离线且无法核实敏感授权则暂停 |

1. 本地任务由发起节点记账。协作任务由指定 Boss 主机上的常驻服务记账。每份账本同一时刻只有一个提交方。对方子网独立拥有自己的子任务。跨端只传事实和回执，不做跨机数据库事务。
2. 身份核验后，在本机 SQLite 事务写入收件去重、许可范围和操作意图，再返回 `received`。本地策略和资源允许才 `accepted`。执行前锁定同一资源并复查授权，在锁外等待网络与推理。两个 GUI 同时确认同一审批时，只接受第一份匹配预期版本的决定。角色 4 提供收件与发件持久化接口，角色 2 负责传递、重试和回报送达，不再维护第二份任务状态。
3. 以“认证来源 + 本地目标 + operationId”查重。绑定动作、作用域与内容指纹。相同请求只查状态，复用编号却改内容则拒绝。检查查询者仍有读取权后才返回结果。写入完成后持久化产物摘要、回执和待发事件，回执随有限重投返回。仅 `committed` 表示该动作已核实，根任务还要通过验收。
4. 崩溃时可能只留下操作意图。能核实同一资源、操作和摘要才补回执，否则 `uncertain`，人工核对前禁止重写或改派。`denied`、`expired`、`cancelled` 均阻止新动作。取消在途时显示待确认，不能假装已撤回。
5. GUI 先取快照，再请求 `After(taskId, seq)`。重复忽略，缺口先补，历史过期重取。事件携带步骤、尝试、状态、原因和获准证据引用。状态回放不触发工具。只有主机确认各必要步骤及验收通过，GUI 才能显示任务完成。

`TaskStore.Commit` 对照 `Intent.ExpectedRevision`、计划和尝试。过时写入返回 `ErrConflict`。`Snapshot.Seq` 与 `After` 仅针对同一获准视图。历史缺口无法补齐时返回 `ErrGap`，重新拉取快照。领域事件正文由 2 和 4 在首个计划用例交接时确定。

## 不等依赖的第一轮联调

**当前验证边界**　`ReadProvider` 返回预设结果，`ReadCatalog` 只转发模拟本机读取。`NewExecutor` 在内存计数，用 `StopNextAt` 模拟停在送达、接单或写后证据丢失。`bridge.External` 只做目标与请求形状校验，拒绝测试许可，未接入运行时。`Allow` 是测试布置操作，禁止由传入的请求自动调用。上文的生产策略、持久化与下表的真模块验收仍由各角色完成。

使用 [exchange.json](lab/exchange.json)。每个用例用干净存储和给定假时钟开始。测试替身事先建立双方身份、接单意愿和一条只允许导入指定文件的模拟授权。`fixture-only` 在真实路径上必须拒绝。`receipts` 只计成功写入回执。CSV 使用 UTF-8 无 BOM、LF 换行、末行也有 LF，再计算字节数和 SHA-256。

| 角色 | 替身与断言 |
|---|---|
| 1 | 用固定读数和假目录检索，命中两条 `expectedSources`，分享草稿与 `artifact` 的字节数和摘要匹配。撤销 G1 后只查到 G2 |
| 2 | 假执行器加两个传输端，按 F1–F5 注入断线、崩溃、撤销、内容变化和过期。首轮核对写次数。再发同用户不同任务号和操作号，确保两单独立 |
| 3 | 假设备读 [sensor.json](lab/sensor.json)，主人能读、仅可见成员不能读，未获准者看不到。撤销后即使重放旧目录，驱动调用数不增加 |
| 4 | 假提供方与持久化测试账本重复 F1–F5，验证回执与事件不重复。插入过期尝试、乱序和双端审批，断言拒绝、补拉及唯一生效。替身通过再安装真实适配器 |

跨角色提出变更时贴出最小请求、预期返回与旧客户端行为。可选字段兼容追加，语义改变升版本，未知动作或版本明确拒绝。各方在 [#6](https://github.com/doc66666/Rhyaxon/issues/6) 附上接口版本、PR 和脱敏的真实模块验证记录，四方联验后再关闭。
