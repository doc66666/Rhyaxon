# 客户端迁移指南 · 0.6.2 → 0.8.0

[实测与改动索引](client-0.8.0-index.md) · [上一版迁移](client-migration-0.6.1-to-0.6.2.md) · [工程协作说明](subnet-engineering.md)

适用范围为共享 Go 运行时、工作台前端及各平台的原生入口。当前只构建和验证 Windows x64。Android、Linux 客户端仍要按下面的行为逐端验收。本次差异没有要求更换灯塔、重新生成用户身份或重建子网。

## 1. 怎样拿到正确代码

基线提交 `47b14e2f381cfc9f55dc49b35482323356aff677`，功能截止 `707f92b4d908b99c6c72cf865428c5c76bad2815`。Windows 的版本文件、索引和本文在功能截止点之后。交接包提供 Git 增量、同一差异的补丁和可离线阅读的源码快照。不要把增量和补丁重复合入。

在已有基线的本地仓库根目录执行以下命令。示例假定将增量文件放在仓库的上一级。它建立独立的参考分支和工作树，保留当前平台分支。

```sh
git cat-file -t 47b14e2f381cfc9f55dc49b35482323356aff677
git bundle verify ../Rhyaxon-0.6.2-to-0.8.0.bundle
git fetch ../Rhyaxon-0.6.2-to-0.8.0.bundle HEAD:refs/heads/review/windows-080
git log --oneline --reverse 47b14e2..review/windows-080
git diff --stat 47b14e2 review/windows-080
git worktree add --detach ../Rhyaxon-080-review review/windows-080
```

- 已在 0.6.2 上开发的端，先对比各自分支，按下面的依赖顺序合并。若已合入部分提交，先用 `git cherry -v HEAD review/windows-080` 查等价改动。保留各端原有系统集成和存储路径。
- 没有 Git 历史可以先看随附源码。只用补丁时，在干净的基线工作树执行 `git apply --check ../Rhyaxon-0.6.2-to-0.8.0.patch`，通过后用 `git apply --index` 加相同文件名。补丁不带提交历史。
- 先保留原端身份、配对、工作区、工程对象、任务日志和回执的一致备份。让活跃的旧任务自然完成或在可恢复处暂停。先在隔离副本试升级。混合版本下的任意接管和降级读写没有完成全矩阵验证。
- 合入 [go.mod](../go.mod) 和 [go.sum](../go.sum)，重建共享节点与前端。仅替换安装器、改版本号或复制页面都会漏掉运行时行为。前端先 `npm ci`、`npm run build`，再按端编译。Windows 参考 [打包脚本](../scripts/build-windows-desktop.py) 和 [桌面项目](../desktop/windows/Rhyaxon.csproj)。

## 2. 共享运行时的迁移顺序

| 顺序 | 必读代码 | 要保持的行为 |
| --- | --- | --- |
| A · 身份和可达性 | [network_mesh](../cmd/rhyax/network_mesh.go) · [own_devices](../cmd/rhyax/own_devices.go) · [topology](../web/src/topology.ts) | 区分本机有效路径和邻居转述。保留观测来源和时效。其他设备报告的直连不能画成本机直连，过期记录不能继续宣称在线 |
| B · 选人和受理 | [desk_plan](../cmd/rhyax/desk_plan.go) · [plan_local](../cmd/rhyax/plan_local.go) · [plan_schedule](../cmd/rhyax/plan_schedule.go) · [swarm](../cmd/rhyax/swarm.go) | 司南也可执行。按真实能力、指定设备和可排队性选人。默认司南失联时，只有尚未发起启动请求且未固定路由的合格新任务能本地接手。已受理但丢回复时查原回执 |
| C · 稀疏同步 | [desk_copy](../cmd/rhyax/desk_copy.go) · [desk_sync](../cmd/rhyax/desk_sync.go) · [desk_delivery](../cmd/rhyax/desk_delivery.go) · [plan_seal](../internal/mesh/plan_seal.go) | 沿已有同身份邻居转发顶层任务副本，验证来源、路径、防环、回执与文件。保留稀疏连接。转发任务不意味着同步发起人的私聊或本机路径 |
| D · 接管和防重复 | [plan_recovery](../cmd/rhyax/plan_recovery.go) · [plan_takeover](../cmd/rhyax/plan_takeover.go) · [project_standby](../cmd/rhyax/project_standby.go) · [project_handoff](../internal/bridge/project_handoff.go) | 执行中接管依靠指定归属端、有效检查点、可核验回程和步骤回执。原司南回来后不能用旧任期改写新结果。连接超时不能证明执行从未发生 |
| E · 工程发布 | [project_journal](../cmd/rhyax/project_journal.go) · [project_publication](../cmd/rhyax/project_publication.go) · [plan_files](../internal/workspace/plan_files.go) | 记录发布决定，绑定任务、任期、修订、序号和内容摘要。暂停期间不推进审查和整合。部分写失败不展示半成品，恢复后不重复发最终消息 |
| F · 跨用户协作 | [coop](../cmd/rhyax/coop.go) · [coop_wire](../cmd/rhyax/coop_wire.go) · [coop_recovery](../cmd/rhyax/coop_recovery.go) · [coop_notes](../cmd/rhyax/coop_notes.go) | 恢复原接单决定和分支绑定，按任务处理补充、换人、暂停和续作。联系人、子网内设备和跨网协作者是不同范围 |
| G · 文件和验收 | [coop_relay](../cmd/rhyax/coop_relay.go) · [coop_outputs](../cmd/rhyax/coop_outputs.go) · [coop_project](../cmd/rhyax/coop_project.go) · [project_acceptance](../cmd/rhyax/project_acceptance.go) | 按受理人和依赖传已校验文件，合并后独立运行候选。只有本版验收成立，才将对应快照交付 |
| H · UI 与宿主 | [station](../web/src/station.ts) · [coop](../web/src/coop.ts) · [contact](../web/src/contact.ts) · [studio](../web/src/studio.ts) | 从当前任务快照恢复卡片、草稿、版本、附件和站点状态。列表、对话、任务图、文件详情共用同一身份和任务键 |

### 同子网任务的数据边界

`planProgress` 见 [plan.go](../cmd/rhyax/plan.go)，`planBinding` 见 [desk_plan.go](../cmd/rhyax/desk_plan.go)。用 `id` 关联任务，`creator`、`coordinator`、`home`、`former` 是不同职责。展示设备名时仍按稳定标识关联。不要根据当前排序重选接管端。

- `olderPlan` 依次比较 `term`、`revision`、`updated`，完全同序时保护 `completed` 和 `cancelled`。不能只按客户端时间覆盖。`round` 和 `revision` 分开保留，`required`、`applied` 用于区分待应用与已应用的修改。
- `planCopy` 的 `View/Key/Signature/Path/Epoch` 由运行时处理。复用 Go 的签名、序列化、身份和去环校验。移动外壳不要删字段后重新签名。中继节点先验证文件，再为下一跳提供领取凭据。能看见条目和能下载文件分别验收。
- 同子网顶层工程的指定接管、跨用户工程的发起人、协作者的分支换人是三件事。跨用户发起端重启恢复不等于任一协作者可接管发起人身份。未提交、尚在模型中生成的内容没有恢复保证。

## 3. 原生界面与工作台对齐

以下是本机工作台的 `POST /api/station` 消息示例，供实现绑定和编写契约测试。端间传输复用 Go 节点。真实用户验收只通过可见界面操作，不能靠这些调用替客户端补状态。

```json
{"op":"coop.list","payload":{"Text":""}}
```

首次读取返回 `Key/Self/Peers/Jobs/Profile/Auto`。下次将 `Key` 放到 `payload.Text`，返回 `false` 表示没有变化，保留原快照。切换身份、重连丢失缓存或恢复界面时重新完整读取。`Jobs` 按 ID 索引。可选字段缺失和空列表都要能显示。

| 用户操作 | 消息及字段 | 容易出错的地方 |
| --- | --- | --- |
| 直接委托／联合计划／联合工程 | `coop.start`，`payload.Mode` 为 `simple` 或 `joint`，另带 `Goal/Parties/Project` | 直接委托一个他人。联合计划含发起人，工程为 `joint` 且 `Project=true`。`Peer` 用节点标识，保留职责、偏好和依赖 |
| 接单卡 | `coop.accept`、`coop.decline`，顶层 `id` | 点击前重新比对 `Spec.ID/Origin/Round` 与 `Phase=invited`。沿用既有按联系人和能力的接单选择。重启或刷新不重发已完成的决定 |
| 补充需求 | `coop.add`，顶层 `id`，`payload.Text/ChangeID` | 一次编辑生成一个 UUID。丢回执重试用原 ID 和原文，修改文字后生成新 ID。按作者和 ID 去重，同 ID 异文冲突 |
| 暂停、恢复、退出 | `coop.pause`、`coop.resume`、`coop.exit`、`coop.stop` 各为独立操作，传顶层 `id` | 依据当前角色和快照提供入口。保留草稿，收到新快照再更新进度。退出一个分支和终止整项任务要分开 |
| 更换协作者 | `coop.replace`，`payload.Text` 是原协作者的 Peer，`payload.Parties[0].Peer` 是接手方 | 保持当前任务和已确认分工。新邀请有自己的有效期。换出者不能继续改需求，历史作者保留 |
| 下一轮 | `coop.start`，`Previous` 为前一任务 ID，`Inherit` 跟随用户选择 | 同发起方、原轮已结束、模式与工程标志相同。新 ID、轮次加一。明确列出可继承的内容，不能把旧验收自动沿用 |
| 成果和附件 | `Files/Versions/Attachments/HandoffNames`，`coop.fetch` 领取，`coop.open` 定位 | 当前交付、历史版本、另发附件和下轮继承分别展示。相同内容重复导出可合并，来源和领取记录仍要保留 |

```json
{"op":"coop.add","id":"<任务 ID>","payload":{"Text":"改用新挂载目录，并保留旧文章链接","ChangeID":"7db82b13-4fc6-4df6-9ecd-4e7eaa7b3baf"}}
```

- 联合协作中发起端按收到的顺序保存 `Notes`。`NoteBy` 的键是从零开始的补充下标，缺省作者是发起人。允许已绑定且分支为 `bound/running/done` 的协作者在整项任务结束前补充。远端界面还需有 `PeerStates`。直接委托由发起人改要求。
- `PeerStates` 只展示其他分支的进度。`Reports`、已验证的文件及最终状态用于判断交付。恢复已接单分支要核对原身份、工作目录、参与者、子任务编号、职责以及发起方联络。禁止把历史聊天气泡当成恢复或新建命令。
- `Paused` 独立于 `Phase`。`recovering` 显示待恢复，`disconnected` 显示连接中断。跨网 UI 将 `left/stopped/hung/done` 视为已结束，其中只有 `done` 表示完成。`failed` 显示受阻。同子网的 `completed` 不可直接套用。旧端缺少新字段时显示已知事实，不能推测成功。

## 4. 工程验收与网站打开

1. 先按职责合并候选。独立 Axon 会话只读原始需求、顺序补充、候选文件和实测输出，使用独立临时目录设计用例。测试 CLI 时逐项传递实际参数。保留用户未明确的关键假设、预期、实测和对应文件。
2. 独立验收的 `pass`、`repair`、`uncertain` 是运行时判定。明确偏差发回当前负责人或司南，环境不足单列。验收过程产生新补充、文件变化或交接时重核当前候选和证据。不得将旧报告、仅有的自测成功或浏览器启动异常当作本版通过。
3. [分支预览与部署](../cmd/rhyax/project_site.go)和 [Chromium 实测](../internal/webtrial/browser.go)使用真实浏览器。分支预览是临时地址。最终验收在独立浏览器配置中按需求选择入口、挂载前缀、宽度和交互。检查点击、筛选、深链接刷新、窄屏与脚本资源加载。不要把某次博客的宽度、文章名或测试答案写入运行时。
4. [静态服务器](../internal/webtrial/site.go)读取已验收的快照。只有当前设备为 `Spec.Origin`、`Phase=done` 且返回 `Build.Web` 才展示本机站点。`Build.Web.entry` 和 `mount` 指明入口与前缀。`Build.WebURL` 是运行中的实时地址。`WebHistory` 留在运行时，不向 UI 下发。

```json
{"op":"coop.site","id":"<已完成的联合工程 ID>","payload":{"Text":"start"}}
```

停止时将 `Text` 换成 `stop`。操作后刷新 `coop.list`。有实时地址才显示打开、复制、停止。无地址且有快照时显示启动。Windows 验证的是 `http://127.0.0.1:<动态端口>/…`，要交给本机外部浏览器。重启可能换端口。地址不可同步给其他设备当作可访问网址，不能从 README 或历史截图中提取旧端口。

**平台核对。** Windows 的 WebView2 用于工作台外壳，工程自动验收另需 Chrome、Chromium 或 Edge。Linux 桌面要验证 Chromium 可启动、临时配置目录可写、外部打开可用。无浏览器的服务器应如实报告无法完成浏览器验证。Android 要验证后台被回收后恢复、状态重拉、文件保存与系统浏览器跳转。没有本机宿主能力时不要展示虚假的操作成功。仅支持本机静态服务，公网入口、TLS、动态后端、数据库均需另行部署验证。

## 5. 回归命令与用户验收

以下命令在源码根目录执行。运行时构建使用 `mesh,client`。先检查目标端的工具链与浏览器，`-race` 需要支持竞态检测的主机、CGO 与 C 编译器。脚本路径以 Windows 开发环境为例。

```powershell
npm run test:ui
$env:RHYAXON_BROWSER_TEST = '1'
go test -count=1 -race -tags mesh,client ./internal/webtrial ./internal/rhyax ./cmd/rhyax -run '^Test(Browser.*|Deployment.*|ProjectBranchPreview|ProjectBrowser.*|ProjectWebsite.*|Acceptance.*)$' -v
go test -count=1 -race -tags mesh,client ./cmd/rhyax -run '^Test(DeskCopy.*|DeskHandoff|DeskIsolation|DeskFallbackBeforeStartOnly|PlanRestartAfterLostReceipt|ReceiptAutoRestart|ProjectTakeover.*|ProjectOwner.*|ProjectReachable.*|Takeover.*|ProjectStandby.*|CoopShared.*|CoopPeerStates.*|CoopAmendment.*|CoopRelay.*|CoopHandoff.*|CoopOutput.*|CoopFinal.*|CoopDependency.*|CoopProjectSeed.*|CoopReconnect.*|CoopResume.*|CoopRevision.*|StepRepair.*|StepBlocked.*)$' -v
python scripts/build-windows-desktop.py
$env:RHYAX_EVAL_BINARY = (Resolve-Path .local/desktop-build/app/rhyaxon-node.exe).Path
node scripts/station-eval.mjs --client
node scripts/station-eval.mjs --client --topology
node scripts/station-eval.mjs --client --task-map
python scripts/desktop-window-eval.py --installer .local/clients/windows-amd64/Rhyaxon-Setup-x64.exe --release
```

`TestCoopOutputVersionsReplayReceipts` 需要把 `RHYAXON_RECEIPT_FIXTURE` 指向第 04 轮 `review1` 的三个原始下载件所在目录。缺少样本会跳过，报告应单列。本机本次已用原件补跑。其余测试不要依赖真实用户配置。自动化中的固定模型响应和拓扑快照用于验证界面和故障处理。真实模型结果另附运行记录。

### 逐端复测清单

实测先记录客户端与运行时版本、构建摘要、设备角色、网络、模型、时区和基线截图。仅预配必要的网络、模型、身份与能力。从工作台发自然语言需求，让 Axon 决定分工与实现。故障通过暂停、断网、关闭进程、重启、换人或用户补充制造。观察者只读结果，不调后台接口改状态、塞答案或代替执行。

| 组 | 用户操作与故障点 | 每端必须给出的证据 |
| --- | --- | --- |
| 1 | 单设备并发普通对话、司南、蜂群和工程，中途只改一个任务 | 指定要求仅在目标任务出现，可继续对话和派单。合格本机不因兼任司南被排除 |
| 2 | 三端链式拓扑，扩大到七至九端。断开中间节点，再恢复连接 | 记录各端观测来源和有效边。恢复可达后同一任务 ID、任期、修订、终态和下载摘要一致，无需全互连。分区期间明确显示等待同步 |
| 3 | 分别在派发前、收到任务后丢回复、首个文件提交后让司南退出，再让旧司南回来 | 原请求无重复执行证据，指定端从已提交步骤接续，旧任回写无效。副作用不明时保留未核实状态，不能盲重放 |
| 4 | 双网直接委托和三方联合，邀请途中离线、拒单、接单后重启、回到聊天 | 邀请和结束通知一致，旧卡不误触。分支继续原任务或明确恢复条件，文件可从聊天下载 |
| 5 | 两名协作者同步追加要求，其中一端丢回复重发。再暂停、换人、开新一轮 | 保存作者、顺序、修订和继承清单。无重复补充或跨任务草稿。新协作者拿到已确认文件。关闭继承的对照组不收到原件 |
| 6 | 提交能通过自测但违反实际需求的程序，验收时改变需求，并在发布时模拟退出 | 记录输入、实际输出、旧候选摘要、返工意见、新候选、复验和最终下载。无半成品、无重复发布 |
| 7 | 跨网开发静态博客，途中迁移挂载目录。用真实读者打开、点选、刷新、停站、重启 | 读者可访问当前地址，关键资源与交付件匹配，深链接和窄屏交互正确。记录失败由分支、独立验收还是外部测试发现 |

每端交回一份结果表，按“通过、失败、跳过、未覆盖”记录。附任务 ID、各端构建、输入和补充、前后截图、操作时间线、下载清单、摘要、实际访问记录、错误和复测。敏感配置留在各端。对降级恢复，先退出新客户端，在独立目录恢复升级前的完整备份，核对身份与任务清单再联网。不要让两套程序同时写同一份状态，也不要直接用老程序覆盖读取新日志。
