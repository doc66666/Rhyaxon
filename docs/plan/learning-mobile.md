# L3 · 实验 07 手机端 / Android 字段与样例

[学习特调计划](learning.md) · [实验 07 规则与样本](lab/README.md) · [外设与司南分工](peripherals.md) · [多端客户端](../client-platforms.md) · [样例 JSON](../../internal/learning/testdata/mobile_lab07_samples.json)

**分工**：P1 负责字段定义、状态样例与教学口径（本文件 + 样例 JSON + `internal/learning` 的 `Report`/`Evaluation`/`Correction` 与 `lab07-review` Skill）；P4 负责工作台页面、手机/Android 接入与传输；跨端接续（宿主、配对联测）由 P4 做。本文件不改接口/契约，只约定手机端从现有响应读取哪些字段、如何显示。

桌面工作台支持窄屏布局。[独立的手机管理台](../mobile.md)已支持配对、任务摘要与文字收发。下列实验专用字段用于后续学习场景适配。手机网关只开放授权后的投影，不直接开放工作台的实验原始接口。

## 数据来源

| 来源 | 字段 |
|---|---|
| `POST /api/station` `lab07.status` / `lab07.start` / `lab07.report` 等返回的 `labView` | `ready`、`sources`、`task`、`digest`、`current`、`previous`、`comparison`、`pending`、`rejections`（[`cmd/rhyax/lab07.go`](../../cmd/rhyax/lab07.go)） |
| 报告 `current`/`previous`（`learning.Report`） | `taskId`、`originalRef`、`rule`、`revision`、`supersedes`、`supersededBy`、`readings`、`changes`、`corrections`、`evaluation`、`createdAt` |
| 读数行（`contracts.Reading`） | `device`、`source`、`sample_id`、`elapsed_s`、`value`、`unit`、`quality`、`revision`、`sampledAt`（仅真实采集时刻） |
| 判定（`learning.Evaluation`） | `rule`、`rows[]`（`reading`、`state`、`reason`）、`triggers[]`（`sampleId`、`elapsedSeconds`、`evidence`）、`missing[]`、`gaps[]`、`blocking[]`（`sampleId`、`reason`）、`conclusion` |
| 确认/更正（`learning.Correction`） | `reading`、`confirmation{taskId,guideRevision,sampleId,confirmedUntil}`、`note` |
| 预览草稿（`lab07.preview` 返回，类 `labDraft`） | `id`、`recipient`、`csv`、`sha256`、`until` |
| 来源引用（`contracts.Citation`） | `source`（如 `G2/2.1`）、`excerpt`、`sha256` |

`labView` 是宿主字段；`current`/`previous`/`comparison`/`pending.candidate` 的内容来自 P1 的 `Report`/`Evaluation`/`Correction`。手机端不得自行补造/换算读数、规则或单位。

## 字段与显示约定（按 P4 #6 五口径）

| 主题 | 字段 | 手机端显示要求 |
|---|---|---|
| 未加载/缺现行 G2 | `ready=false`（`lab07.status` 可返回空 `labView`） | 只显示“未加载实验 07 讲义和原始记录，暂不能复核”；**不显示历史报告/旧结论**。不得用旧报告或缓存代替。 |
| 依据 | `sources[]`（`G2/2.1`、`G1/2.1` 的 `source`+`excerpt`） | 显示两条出处与原文摘录；可展开原文；不把检索前三行当全部证据。 |
| 报告标识 | `task`、`digest`、`current.revision`、`current.supersedes`/`supersededBy`、`previous` | 显示任务、当前版本、旧版入口；`digest` 用于确认/预览绑定；旧版只读可查（`previous` 或版本链）。 |
| 讲义/测点/单位 | `current.rule.guideRevision`、`rule.section`、`rule.operator`、`rule.threshold`、`rule.unit`、`readings[].sample_id`、`readings[].unit` | **从报告读取**，不写死 G2/S3/°C。当前只允许核对过的 G2、S3、摄氏度更正；**不自动换算**；扩展来源/单位前需单独核对。 |
| 全表判定 | `evaluation.rows[]` 的 `state`/`reason`、`triggers[]`、`missing[]`、`gaps[]`、`blocking[]`、`conclusion` | 显示全部行；说明 S5、S6 等未触发原因，不能只写“未触发”。例如初版 G2：S3 触发（证据 S2、S3），S4 缺测，S5 单独 31.0 只有一次不满足连续两个点（`run of 1 passing samples, need 2`），S6 29.7 不满足阈值（`value does not satisfy >= 30.0`）。 |
| G1 对照 | `comparison`（同表按 G1 的 `Evaluation`） | 显示 G1 严格 `>` 的结论与触发/未触发；教学说明注明：G1 的 10 秒上限来自“每 10 秒采样一次”的**采样周期推断**，G2 才明确规定超过 10 秒中断；计算规则不变。 |
| 触发与异常并存 | `triggers[]` 与 `blocking[]` 同时存在 | **保留告警**（`conclusion=triggered`），同时展示异常读数及 `reason`（单位不符/质量不可用/缺测/非有限值）；异常点不进入 `evidence`，不参与连续计数，不跨异常点拼接（后一个有效点不能与异常点前的点拼成连续两次）。 |
| 待确认 | `pending{id,base,candidate{reading,confirmation,note}}`、`current.revision` | 显示候选 S3 值/来源（模拟补测或人工录入）、有效至 `confirmation.confirmedUntil`；`pending.base` 必须等于当前 `digest`；未确认前 `current` 不变、不计入 `changes`/`corrections`；5 分钟过期、被替换或重启后不采用。 |
| 确认/拒绝 | `lab07.confirm`/`lab07.reject` 返回的 `labView`、`rejections`、`previous` | 确认后 `current.revision` 递增、保留 `previous`、`changes`/`corrections` 增加；拒绝后 `rejections` 增加、`current` 不变、不生成新版本；拒绝、待确认、过期都不得显示为已更正。 |
| 预览/分享 | `lab07.preview` 的 `id`/`recipient`/`csv`/`sha256`/`until`；`lab07.share` 需确认 | 仅用户确认预览后创建限时共享；预览 5 分钟有效，绑定当前 `digest` 与接收方身份；开始补测、接受/拒绝后须重新预览；只导出 S2/S3，不自动带原始 CSV/私密列/整份报告。 |
| 跨端 | 同一 `task`/`digest`/报告版本；宿主授权 | 手机端只按宿主授权读取；原设备保留同一份报告，按设备授权访问、基于版本确认；过期操作/旧授权不自动恢复，拒绝过期操作由宿主执行；P4 已完成 Windows/Linux 实机续接（见[跨设备验收](learning-crossend.md)），Android 独立应用/手机配对仍待验收。 |

## 状态样例（`internal/learning/testdata/mobile_lab07_samples.json`）

样例使用 `docs/plan/lab` 合成材料与固定时间 `2026-12-26T00:00:00Z`，由 `internal/learning` 的真实 `NewLab07`/`Correct`/`Reject`/`Evaluate` 输出生成；`sources`/`digest`/`pending.id`/`pending.base`/`preview` 按 `cmd/rhyax/lab07.go`、`lab_export.go` 的宿主字段镜像。`TestMobileLab07Samples` 校验每份样例的 `current`/`previous`/`comparison` 与引擎一致、摘要等于当前报告 JSON 的 SHA-256、问题/原因/证据与规则一致。

| 样例 | 要点 |
|---|---|
| `no-current-guide` | `ready=false`、无历史结论；客户端只看 `ready`。 |
| `baseline-g2` | rev1；G2 在 S3 触发（证据 S2/S3）、S4 缺测、S5/S6 未触发原因、G1 对照未触发；`sources` 两条。 |
| `accepted-s3-29.9` | rev2；`previous`=rev1（旧版仍触发）、新版无触发；`changes`/`corrections` 各 1；S3 30.2→29.9。 |
| `pending-s3-29.9` | rev1 + `pending`；候选 29.9，`base`=当前 `digest`，5 分钟有效；未采用。 |
| `rejected` | rev1；`rejections=1`、无 `pending`、不产生新版本。 |
| `abnormal-unit-conflict-trigger-kept` | 模块层合成（固定工作台只接受 °C，暂不可达）：S5 单位 °F→`blocking`、S6 31.0 有效；S3 触发保留（证据只用 S2/S3），S6 不跨异常点拼接；`conclusion=triggered`。 |
| `preview-s2-s3` | 初版 S2/S3 预览：CSV 与 `approved.csv` 一致、`sha256` 匹配、5 分钟有效、绑定接收方；仅用户确认后共享。 |

运行：

```sh
go test -count=1 -run '^TestMobileLab07Samples$' -v ./internal/learning
```

## 工作台接入进度

2026-12-26 已用打包客户端验证桌面、390 像素窄屏和 340 像素界面样例。工作台从报告读取讲义、测点、单位、触发证据和异常点，同时列出有效告警与异常原因。已授权的同用户设备可以续接，未授权或断线时不显示缓存结论。详见[跨设备验收](learning-crossend.md)。独立 Android 应用仍待验收。

## 页面与接线状态（2027-01-01 更新）

- P4 已在 `character4@02ea679a` / 0.8.1 完成工作台五口径展示：`web/src/station.ts` 的 `renderReview` 已改用 `showReport` / `labSources` / `renderProbe`，从报告读取讲义、测点、单位、触发证据和异常点；`docs/plan/learning-crossend.md` 记录 Windows/Linux 实机续接（按设备授权、版本确认、撤销/断线、重启、乙端零文件）。P1 未改页面/传输。
- P1 负责本文件的字段/状态样例/Skill 口径与离线语义；`TestMobileLab07Samples` 等继续校验模块输出与样例一致。
- Android 独立应用、手机配对传输仍待 P4 接入；手机端字段与本文件相同，不新增 API/契约。
- 教学口径（`internal/learning/lab07/SKILL.md`）已按五口径更新：G1 10 秒推断、G2 显式 >10 秒、触发+异常并存、异常不拼证据、S5/S6 原因、报告字段读取/不自动换算、跨端/过期说明。
- 未改 `contracts`/宿主/前端/依赖；P1 样例为合成材料，不替代 P4 的实机记录或后续真实设备验收。
