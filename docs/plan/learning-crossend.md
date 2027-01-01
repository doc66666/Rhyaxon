# P1 · 实验 07 跨端验收（用例 A/B 的 P1 部分）

[学习特调计划](learning.md) · [演示脚本](lab/README.md) · [外设与司南分工](peripherals.md) · [L3 手机字段](learning-mobile.md) · [P1 跨端期望样例](../../internal/learning/testdata/crossend_lab07.json) · [同任务检索样例](../../internal/learning/testdata/same_task_retrieval.json)

## 2026-12-26 · Windows 与 Linux 实机续接

原设备 Windows x64 持有审核过的实验 07 合成讲义和原表，Linux x64 运行独立客户端，没有导入资料。两个正式打包的客户端使用各自的数据目录、身份与本地工作台。SSH 端口转发提供双向 TCP 通道，邀请、配对、TLS、设备授权和报告请求都由现有 Mesh 与工作台处理。浏览器在 Windows 上打开两个界面，复核端使用 390 像素的窄屏布局。本次使用固定规则，无模型调用。公网直连、NAT 穿透、Android 真机和异用户证据回传仍需另验。

- 首次配对只开启工作台时不能读取报告。原设备单独允许接续后，双方看到相同的任务与内容摘要。当前 G2 依据 S2 和 S3 触发，G1 对照未触发，S4 缺测，S5 单独达标、S6 不满足条件。
- 单独断开这组客户端的传输通道，工作台不能继续显示上次读数。恢复通道并刷新后仍是原报告。拒绝 31.5 °C 保留第 1 版，提交 30.1 °C 后撤权使该提案失效。重新授权后旧确认仍被拒绝。
- 确认 29.9 °C 只生成第 2 版，旧版可核对，重放未增加版本。旧预览不可发送。接收方工作目录、接收目录和实验账本均无新增文件。重启原设备后任务和报告摘要保持一致，原授权未恢复。第二轮实机复测中，空闲后按需获取报告耗时 317 毫秒，反向读取工作台也成功，单次用时仅作记录。
- 该实验没有改动 #13 的进程、端口或数据目录。混合单位与有效告警共存场景来自单独的界面样例，固定资料包只允许摄氏度更正。

### 接口与复现

原设备通过 `desk.labAllow` 和 `desk.labRevoke` 管理授权。`desk.lab` 只接受已配对、双方工作台均已开启的同用户设备，沿用 `directory.desk`。调用方可提交 `status`、`manual`、`confirm` 或 `reject`。报告未变化时携带上次 `version` 查询只返回 `unchanged`。变更需要当前设备对应的版本，人工录入另校验 `base`。版本绑定本次授权、报告内容和提案状态。确认句柄始终留在原设备。远端不能创建新报告、操作硬件或触发导出。撤销、断线、过期或版本冲突时先读取现状，再由用户决定是否重试。

```sh
go test -race -tags mesh ./cmd/rhyax -run '^Test(DeskLab|DeviceReview)' -count=3
npm run build:clients
node scripts/station-eval.mjs --client --lab
```

上述命令在本机复测真实配对和七种 UI 样例。跨主机测试另用两台独立设备，按[客户端步骤](../client-platforms.md)操作。

## 2027-01-01 · 同任务检索（requires.material）与授权/语义分开记录（P1）

P1 在 `character4@02ea679a`（已包含 P4 的跨端报告续接与五口径工作台）上补这一轮离线证据；不替代上一节 P4 的 Windows/Linux 实机记录，也不宣称跨主机同任务检索或物理设备已经由 P1 实测。样例为 `internal/learning/testdata/same_task_retrieval.json`，测试为 `internal/learning/sametask_test.go` 的 `TestSameTaskGuideRetrieval`。

**入口与边界**　宿主同任务资料入口先用 `Requires.Material == localResources().Material` 核对当前资料，再由 `guideMatches(..., passage=true)` 以当前讲义检索（`cmd/rhyax/evidence.go`、`cmd/rhyax/agent_catalog.go`）；不开放 `Compare`、不读旧版或非任务资料，命中只返回 `{source, excerpt}`，原文留在本机。P1 在模块层用同一任务 `T07`：A 持有 `G2`（现行）和 `G1`（归档），B 只持有 `G1`，A 的 Store 另索引一份属于其他任务的 `X1`（含相同“告警”词），用来分别记录授权过滤、语义匹配和同任务范围。

**授权过滤（单独记录）**

| 检查 | 结果 |
|---|---|
| 非所有者主体检索 A 的 Store | `ErrDenied`，不返回任何引用 |
| A 检索 `达到或超过`（只在 G2 出现） | `G2/2.1`，`ResolveCitation` 成功 |
| B 只持 G1 检索 `达到或超过`、`时间间隔` | 均 0 命中，不回落到 G2 或旧版 |
| B 把 `Current` 设为 G2 / 解析 A 的 G2 引用 | `ErrNotFound` |
| B 检索自己的 G1 `触发条件` | `G1/2.1`；所有命中源为 `G1/`，可解析 |

**语义匹配（单独记录）**

| 检查 | 结果 |
|---|---|
| A 当前版普通检索 `触发条件` | 仅 `G2/2.1`；G1 归档与非任务 X1 均不进入 |
| A 显式 `Compare=[G1]` 检索 `触发条件` | `G2/2.1`、`G1/2.1` |
| A 检索 `告警` / `报警` / `警报` | 同一 `G2/2.1`；摘录含“告警”、≤240 字且可解析（通用词表归一化，不改变授权） |
| A 比较查询 `为什么两组报警结论不同？` | `G2/2.1`（含“达到或超过 30.0”）与 `G1/2.1`（含“严格大于 30.0”）；G1 标 `Current=false` |
| A 检索 `今天天气怎么样` | 0 命中（成功空结果） |
| A `Passage=true` 检索 `触发条件` | 仅 `G2/2.1` 的完整命中行，含“告警”且无换行 |

**同任务范围**　A 的 Store 中 `X1` 与 T07 的 `G2`/`G1` 使用同一“告警”词，但当前版检索和显式比较检索都只返回 `G2`/`G1`，不出现 `X1`；B 的检索只允许 `G1`。这与上一节 P4 的“按设备授权读取同一份报告、基于版本确认、撤销/断线/过期先读现状”互补：报告续接仍由 P4 负责，P1 的证据只说明任务内授权名单、同义措辞和同任务范围在检索层可以分开核对。

**读数修订与检索的衔接**　`correction-keeps-retrieval` 用同一任务接受 S3=29.9 °C（`Sample07` + 有效确认）生成 rev2：旧 rev1 保留、`Basis("G2")` 仍为当前；修订后 A 的 `告警` 比较检索仍是 `G2/2.1` + `G1/2.1`，B 仍仅 `G1/2.1` 且无法解析 A 的 G2 引用；检索不新增导出或文件。跨端修订/报告续接的 P4 实机记录见上一节；P1 不修改 host/transport。

**P1 本机复跑**　`go test -count=1 -tags mesh -run '^(TestDeskLabReview|TestDeskLabConcurrentConfirm|TestDeviceReview)$' ./cmd/rhyax` 通过（2.032 秒；未加 `-race`，本机无 gcc；P4 的 `-race` 记录见上一节命令）。

**仍不由 P1 宣称**　跨主机 `requires.material` 的物理链路/真实模型/Android 真机/异用户证据回传，以及 `#33` 四台物理端同版本对齐；这些仍由 P4/P2/P3 的后续实机验收覆盖。P1 侧的同任务检索、授权过滤与语义匹配离线证据已随本文件与 `TestSameTaskGuideRetrieval` 落库，待 P4 在 #18 复核。

## P1 提交时的离线验收记录

以下保留原始验收分工和当时的缺口，宿主续接以本页上方的实测结果为准。

## 1. 范围与现状

- 依据：`docs/plan/lab/README.md` 用例 A（换设备找分歧：G2/G1、S2/S3 复核）与用例 B（补测纠正、拒绝、过期、缺现行依据）；`docs/plan/peripherals.md` 分工（P1 规则/更正/对照检索/受限导出；跨端续接由 P4 做宿主、工作台和配对联测）；#6 P4 口径（原设备保管同一份报告、按设备授权访问、基于版本确认、拒绝过期操作；P1 的 JSON 恢复后继续更正用例保留）。
- **P1 已验证**：`internal/learning` 中 `TestCrossEndLab07Acceptance` + `testdata/crossend_lab07.json`；双端都在离线进程内构造，不经过网络/配对/文件传输。
- **仓库现状（`character4@22a93f0`）**：
  - `cmd/rhyax/network.go` 拒绝带 `Peer`/`Task` 的 `probe.*`、`lab07.*`，实验 07 操作只面向本机；
  - 报告保存在本地 `<state>.lab07.json`；`lab_export.go` 只做 S2/S3 预览与限时文件共享；
  - 没有跨节点报告读取/续接、按设备授权、版本确认、拒绝过期操作、乙端零文件的宿主接口；
  - PR #28（P1 词表 v3/教学证据/L3 字段）仍在等 P4 复核合并；本文件随 P1 后续 PR 合入。
- **因此**：P1 可以现在完成“语义/样例/验收对照”；真实“后端跨段联测”的 P1 验收需等 P4 落地宿主续接与配对后，用同一批 fixture 做 A↔B 联调并记录。

## 2. 用例 A（换设备找分歧）——P1 证据对照

| 演示脚本要求 | P1 已离线验证 | 仍需 P2/P4/P3 |
|---|---|---|
| 甲的工作站资料卡列出 G2 第 2.1 节与 G1 第 2.1 节，注明版本 | A 端 `Search(Current=G2, Compare=[G1], Text=触发条件)` 返回 `G2/2.1`、`G1/2.1` 两条带摘录/摘要的引用 | 手机→工作站发现/接单/资料卡 UI（P2/P4） |
| G2 在 S3 首次触发（依据 S2=30.0、S3=30.2），G1 下 S2 不通过；S4 缺测，S5 单独超限不触发 | `NewLab07`/`Evaluate`：G2 `triggered`、触发 S3、证据 S2/S3、`missing=[S4]`、S5/S6 `no-trigger`；G1 同表 `no-trigger` | 运行时追问“取了哪几行”不新建任务、前台解释（P4） |
| 只选 S2、S3 的编号/相对时刻/温度，预览后确认发给乙；无 `LOCAL_ONLY_`、其他读数或原件路径 | A 端 `Export` 选 S2/S3 与 `approved.csv` 逐字节一致，无 `LOCAL_ONLY_`/`private_note`/S1/S4/S5/S6 | 预览/确认/15 分钟共享/接收方身份/Pin、B 落盘与回执、重投只产生一份文件（P2/P4） |
| 乙只用 G1 核对获批片段，确认回传；甲看到两组证据并解释“恰好 30.0 是否计入” | B 端独立 Store 只导入 G1、无原表：可查 `G1/2.1`（`no-trigger`）；查 G2 为 `ErrNotFound`；解析 A 的 G2 引用为 `ErrNotFound`；无原表不可导出；对获批 S2/S3 切片按 G1 评估 `no-trigger`（S2=30.0 不满足 `>`，S3 单点不连续） | 乙端接单/回传、两份证据在手机并排展示、跨设备任务记录与事件序号（P2/P4） |
| 失败/断联/重投/无法核对摘要显示待核实，禁止重复写入 | P1 侧 `Experiment` JSON 可跨副本/重启往返（`state_test.go`、本用例）；幂等与断点由宿主 | 配对/回执/重投/断点校验（P2/P4）；`share.list`/计划请求授权（P4） |

## 3. 用例 B（补测纠正、拒绝、过期、缺依据）——P1 证据对照

| 演示脚本要求 | P1 已离线验证 | 仍需 P2/P4/P3 |
|---|---|---|
| 用 S3=29.9 确认更正；拒绝分支原报告有效 | A 端接受确认后 rev2：G2 无触发、S3 30.2→29.9、`changes`/`corrections` 各 1、旧 rev1 保留且 `supersededBy=2`、旧版仍触发；拒绝分支 `rejections=1`、rev1 不变、无新版本 | 确认句柄仅宿主内存、五分钟过期、重启丢弃、旧授权作废（P4） |
| 过期/错误绑定确认被拒，旧报告不变 | 过期（等于/早于截止）、错任务/错讲义/错样本 → `ErrExpiredConfirmation`/`ErrConfirmationMismatch`；旧修订号 → `ErrStaleReading`；均不新增版本/不改报告 | 宿主对旧确认的失效与拒绝过期/旧操作（P4） |
| 更新报告与草稿；旧报告保留；乙收到文件数为零 | P1：更正只产生新 `Report`，不自动生成导出/共享产物；A 侧无新导出即无新文件；B 端独立 Store 无原表/无 G2，默认拿不到新文件 | B 端零文件、待发冻结、旧授权作废、跨端同一报告续接（P4/P2） |
| 断开探头再试：离线/最后更新时间、暂停补测、人工来源；移除 G2 后提示缺依据，不采用 G1/缓存 | 移除 G2 后 A 查 G2 → `ErrNotFound`；`Basis("")` → `missing-current-guide`；`Basis("G1")` → `mismatch`；不读 G1/缓存；B 自己的 G1 仍可用，但不能给 A 当回退或让 B 获得 G2 | 探头离线/最后有效时间/人工录入 UI、真实设备（P3）；G1 当前/自定义讲义规则审核（P4） |
| 学生解释记录含来源、版本、样本、复核与学生解释 | 来源 `sources`（G2/2.1、G1/2.1）、规则版本/阈值/单位、样本 S2/S3、rev1→rev2、30.2→29.9、G2/G1 结论、确认/拒绝/过期结果均可从 `Report`/`Evaluation`/`Basis` 取得（见 `testdata/mobile_lab07_samples.json` 与 `crossend_lab07.json`） | 运行事件/操作次数/文件摘要/独立解释的采集与展示（P4/P2）；L4 录像与复测记录（P1 后续） |

## 4. P1 已加测试与样例

- `internal/learning/crossend_test.go` → `TestCrossEndLab07Acceptance`：
  - A 端 G2/G1 资料卡、触发/缺测/未触发、S2/S3 导出与防泄漏；
  - B 端只 G1：G1 可查/切片复核无触发，G2 与原表不可读，A 的 G2 引用不可解析，不可导出；
  - A 接受 S3=29.9：rev2、旧版保留、变更前后值；拒绝分支；6 类过期/错绑定/旧修订拒绝且报告不变；
  - 整份 `Experiment` JSON 跨副本/重启往返；副本可合法继续 rev3，**不污染原设备副本**；
  - 移除 G2 后无现行依据/不回落 G1；B 的 G1 不成为 A 的回退。
- `internal/learning/testdata/crossend_lab07.json`：用例 A/B 的期望证据（来源、结论、触发/缺失/未触发、切片值、更正前后、缺失/错配状态），供 P4 宿主 E2E 直接对照。
- 既有用例：`TestExperiment07StateRoundTrip`（整份状态续接）、`TestMobileLab07Samples`（L3 字段样例）、`TestRealQuerySamples`（G2/G1 检索与旧版引用）、`TestMissingCurrentGuideReportsGap`（缺 G2 不回退）。

运行：

```sh
go test -count=1 -run '^TestCrossEndLab07Acceptance$' -v ./internal/learning
go test -count=1 -run '^Test(MobileLab07Samples|Experiment07StateRoundTrip|RealQuerySamples|MissingCurrentGuideReportsGap)$' -v ./internal/learning
```

## 5. P1 交接时的接线清单

1. **报告跨端读取/续接宿主接口**：A 原设备保留同一任务/报告，B/手机按配对与设备授权读取或接续；需要明确请求/响应、授权范围、报告摘要/版本确认、旧操作/过期确认拒绝的错误语义。
2. **权威副本与并发**：原设备是同一报告的权威提交方；B 只能读/回传证据或本地副本，不得直接写 A 的版本链；重投/乱序/旧摘要要被拒。
3. **乙端零文件**：补测开始/接受/拒绝后不得产生或投递旧草稿文件；B 的文件数、旧授权作废、待发冻结需在宿主/传输侧断言（P1 只保证不自动导出）。
4. **配对与非本机操作**：当前 `lab07.*` 仅本机；跨端需要受权通道/回执；`share.list`/计划请求/`requires.material` 不能替代报告续接。
5. **客户端**：`web/src/station.ts` @`22a93f0` 仍为旧摘要；手机/Android 字段与交互按 `docs/plan/learning-mobile.md` 接（P4）；P1 不改页面/传输。
6. **验收记录**：P4 落地后，用 `crossend_lab07.json` + `mobile_lab07_samples.json` 作为期望，跑 A↔B 回环/真机；记录环境、真机/模拟、模型配置、预期/实际、失败点、耗时；成功前不宣称跨端通过。

## 6. P1 离线测试的结论边界

- 不能宣称“后端跨段/跨端联测通过”：P4 宿主续接/配对未落地、P2 传输/回执与 P3 真机未联；P1 仅证明本地语义、证据字段与拒绝过期/错绑定的行为。
- 不能宣称真实设备/跨物理机器/Android 真机或长时间运行；样例均为 `docs/plan/lab` 合成材料与固定时间。
- 不能把 `crossend_lab07.json` 当作端到端运行产物；它只是 P1 侧期望证据与验收对照。
