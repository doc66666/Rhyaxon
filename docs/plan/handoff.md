# 本轮联调 · 本机只读目录和群体记忆

[公共接口 v1](contracts.md) · [#6 能力与传输](https://github.com/doc66666/Rhyaxon/issues/6) · [#9 群体记忆](https://github.com/doc66666/Rhyaxon/issues/9)

## 实验 07 与外设分工联测

本轮接口、工作台入口、复现命令与后续分工见[能力目录与授权采样](peripherals.md)。这里的本机授权与网络授权分别核验。已配对不自动拥有读取权限。

## 从同一基线开始

P1、P2、P3 在各自的长期分支合入 #6 标记的集成提交，保留各自的提交历史。后续 PR 的目标仍为 `character4`。不需要 API 密钥。下列命令在仓库根目录运行。

```sh
go test -count=1 ./internal/contracts/... ./internal/bridge/... ./internal/learning/... ./internal/mesh/...
go test -count=1 -tags mesh ./cmd/rhyax -run 'TestLocalCatalogHandoff|TestGuideManifestIsLocalAndAtomic|TestMeshStreamResumeAndTaskCursor'
```

## P1、P2、P3 共用的只读入口

宿主通过 [bridge.ReadCatalog.Mount](../../internal/bridge/catalog.go) 绑定一个已批准的 `contracts.Provider`。返回的函数由宿主保管并在撤权或关闭时调用。适配器只实现 `List` 与 `Invoke`，调用方只拿 `contracts.Catalog`。同一目录允许多个不同的提供方。写入、文件导出、安装程序和授权操作不经过读目录。

```go
unmount, err := directory.Mount(bridge.ReadGrant{
    Principal: owner, Provider: "probe-07", Capability: "device.read",
    Version: 1, ExpiresAt: until,
}, approvedProbe)
if err != nil {
    return err
}
defer unmount() // 演示作用域，长期挂载请保存到授权结束
```

- 身份由宿主认证。授权逐一匹配主体、节点、任务、受众、提供方、能力名和版本。`ViewOnly` 仅允许列出，仍需提供方认可。零期限仅用于本机主人随进程存在的固定挂载。成员需单独的截止时间。
- `contracts.ValidateLocalRead` 检查本机请求信封。调用必须有消息号、操作号、任务与步骤、尝试号、计划版本和有效期限。请求、宿主授权和提供方能力按最早的截止时间失效。目录重新核验提供方，撤销会取消在途调用并丢弃迟到结果。提供方在实际访问设备前仍须复核授权与在线状态。
- 测试替身 `contracttest.ReadCatalog.Now` 可注入合成时钟。`Lab.ReadRequest` 带样例时间，转入真实目录时请把请求截止时间设为当前时间之后，避免样例自然过期。返回空引用表示查询成功但没有命中。

### 本机验证

已配置开发环境时可在启动命令中加 `-guides docs/plan/lab/guides.json`。仅加载[清单](lab/guides.json)明确指定的相对路径，支持 Markdown 和纯文本讲义，实验 07 另有经校验的教学 CSV。缺文件、越界路径或无效当前版本会拒绝整个集合。未传清单时关闭资料挂载。每次启动从清单重建，不扫描目录。单机无需开启网络。使用 `mesh` 构建并指定节点时，`mesh.peers` 也通过该目录调用。

以下请求分别提交给本机同源的 `POST /api/station`，内容类型为 `application/json`。前端不能指定身份、远端、命令、程序路径或自签发任务授权。宿主创建短期本机 `directory` 请求。这里没有跨网转发或按名称自动授权。

```json
{"op":"capabilities"}
```

```json
{"op":"read","payload":{"provider":"learning","capability":"learning.search","version":1,"arguments":{"collection":"lab-07","current":"G2","compare":["G1"],"text":"为什么两组报警结论不同？"}}}
```

预期 `result.sources` 依次引用 `G2/2.1` 和 `G1/2.1`。另一台已配对但未导入讲义的设备查不到资料。双进程复验见 [station-eval.mjs](../../scripts/station-eval.mjs)，Windows 下先执行 `npm run build` 和 `go build -tags mesh -o .local/rhyax-mesh.exe ./cmd/rhyax`，再执行 `node scripts/station-eval.mjs`。浏览器使用本机替身模型与合成画面。

### P3 外设接入

P3 的 NVIDIA 显卡核心温度驱动已接入本机 `device.read` 目录。见[只读硬件驱动接口、配置与联测](../hardware-sensors.md)。[通用 MCP 工具](../mcp-client.md)和[按需加载的 Skill](../skill-mcp.md)仍可独立使用。

| 边界 | 对接方式 |
| --- | --- |
| P3 驱动 | 在 [devices](../../internal/extensions/devices) 内处理真实设备的稳定标识、驱动通信、状态与采样校验。保留原 S3 / S5 模拟器作为回归基线。 |
| P4 宿主 | [注册与采样](../../cmd/rhyax/devices.go)、[授权与资源撤回](../../internal/bridge/peripherals.go)和任务委托由 P4 接线。设备状态通过 [Peripheral](../../internal/contracts/resources.go) 展示，授权后模拟测点交付 v1 `Reading`，真实测点交付 v2 `Observation`。 |
| 可选传输 | 硬件使用 MCP 时，可以让 P4 在本机绑定受限的 `Handle` 供驱动调用。驱动仍校验身份、单位和来源。同一测点不再单独开放普通 `mcp.*` 委托。 |

宿主清单的 `probes` 只接受模拟 S3 / S5。真实测点在 `sensors` 下单独绑定，首个设备的[字段映射已在 #6 确认](https://github.com/doc66666/Rhyaxon/issues/6#issuecomment-8054007168)。P3 后续补外置设备断连、物理恢复样本，P4 维护目录、委托与撤权。

联调时先取一次有效读数，再断开、重连，最后在读取中撤权。核对离线不返回旧值、重连不重复注册、撤权后迟到读数不进入交付。仅可见的设备始终不能采样。

### P3 模拟探头进程联调

#17 已合入。设备包常规测试会运行[联合用例](../../internal/extensions/devices/joint_handoff_test.go)，也可单独执行。

```sh
go test -count=1 -v -run '^TestP4JointHandoff$' ./internal/extensions/devices
```

模拟服务在独立子进程运行。主人查询两版讲义，读取 S3 的第 2 版，再在下一次工具发现时撤销。第一次结果为 29.9 °C，撤销后模拟驱动调用总数仍为 1，检索继续可用。没有登记第三方程序或连接真机。

## 实验 07 更正接口

按 [#6 的八项约定](https://github.com/doc66666/Rhyaxon/issues/6#issuecomment-7934893923) 分工。下面的本机复核、受限采样和预览确认已接入，跨设备接续同一份教学报告及真机验证仍待完成。[用例与合成材料](lab/README.md)给出两条教学路径。

- P1 在 `internal/learning` 接收 `contracts.Reading` 和 P4 按已确认讲义组装的规则，依次检查依据、单位、时间连续性与阈值。单位冲突列明阻塞行。缺现行 G2 时不采用旧版或缓存。返回可序列化报告、修订号、旧版引用、引用来源、行级证据和缺口。
- P3 提供设备、来源、最后有效采样时间和在线状态。本套原件是 readings.csv 第 1 版，温度单位 °C。保留相对秒数，仅真实采样时间写入 sampledAt。探头补测为 probe-07 / simulated，人工为 manual / manual-entry。只有来源明确、有效、值非空且有限的读数可更正，0 有效。
- P4 冻结待发步骤、作废旧授权，将任务、规则版本、样本和更正内容绑定到确认。注入时钟，确认期限必须严格晚于当前时间。接受后保留原始报告和替代关系，拒绝或过期保持旧报告。P4 保存 ID、摘要校验值和账本。
- P2 和 P4 核实乙端没有新增文件。接受、拒绝更正均不自动恢复外发。实际交付另行确认。

## P1 与 P2 的群体记忆接口

[宿主视图](../../internal/bridge/synapse/view.go)单独联调。只有显式构造并注入的本地视图可用。没有网络订阅、广播、跨用户转发或后台持久化。[权限用例](../../internal/bridge/synapse/view_test.go)使用观察替身，[联合回归](../../internal/bridge/synapse/learning_test.go)另用 P1 的本地排序器检验版本、撤销、无命中、过期与跨项目隔离。

1. P4 从已认证关系取得来源身份与固定公钥，按接收主体、节点和任务创建 `synapse.View`。当前只接受同一主体的直接来源。`Apply` 先处理完整撤销快照再接收索引，本轮要求单个完整页。缺页或接收端不匹配时阻止使用。断开调用 `Disconnect`，重连后重新校验并授权。
2. P4 单独批准版本、项目、作用域、用途与期限。索引存在本身不授予权限。`Allow` 产生本地不透明引用。旧版被替代后，更新版过期也不会使旧版自动复活。
3. P1 实现 [MemoryRetriever.Rank](../../internal/contracts/memory.go)。仅接收过滤后的标题、标签、时间与不透明版本号。按相关性降序、更新时间降序、版本号升序。成功空结果即结束。取消、超时或非法 ID 不得返回部分结果。宿主只有在同一授权范围内才能回退，群体记忆试验入口当前将错误交回调用方。
4. P4 在排序返回、请求正文前、回源完成后重新检查。P2 只接收明确指定的 `FetchRequest`，来源端仍须验证实时许可。回复的版本、接收者、来源、内容类型、字节数、摘要及有效期均需匹配。原始设备读数和工作流复用需要独立授权。
5. P2 继续维护 `internal/mesh/memorysync`。当前保留 `user/project/task` 和 8 MiB 上限。更大对象走单独批准的 Artifact 流程。后续分页按同一来源与同一撤销代次完整收齐再启用，禁止回退已撤销范围。跨用户需先约定签名绑定的接收者，第三方转发保持关闭。联调前不把草案并入 v1 公共消息。

```sh
go test -v -count=1 ./internal/bridge/synapse
```

`TestMemoryS5S7` 检查替代版本与错主体、项目、接收节点、任务、视图和用途在排序前已被过滤。`TestMemoryRevocationAndStaleResults` 覆盖排序中和正文回源期间撤销、断线、过期、异常返回和缺页。`TestMemoryGrantRenewal` 检查续期、旧引用失效和正文与索引不一致。
