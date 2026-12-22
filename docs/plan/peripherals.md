# 外设目录、实验 07 与司南分工

[交接说明](handoff.md) · [公共类型](../../internal/contracts/resources.go) · [只读目录](../../internal/bridge/catalog.go) · [联调讨论](https://github.com/doc66666/Rhyaxon/issues/6)

## 运行

开发环境中先运行 `npm run build`。按现有方式配置模型，启动工作台时加 `-guides docs/plan/lab/guides.json`。本机外设不要求联网。跨节点需要 `-tags mesh` 构建及各自独立的 `-state`、`-workspace` 和 `-node`。进入「本机外设与实验」，启用模拟温度探头并读取一次。未挂教学清单仍可读模拟探头。

- 探头默认关闭，重启后重新启用。宿主只启动自己的模拟子进程，由 [P3 的 Probe](../../internal/extensions/devices/probe.go) 通过 MCP stdio 握手、发现并调用 `read_sample`。同一时间仅允许一次读取或健康检查。每 15 秒复查，超过 45 秒的状态不参与分工。
- [本机工具](../../internal/rhyax/capabilities.go)提供 `list_capabilities`、`list_peers`、`inspect_device`、`invoke_capability`、`search_guides`、`load_skill` 和 `lab07_report`。前台及用户本机的工作任务按需读取。仅加载随程序审核的 [lab07-review](../../internal/learning/lab07/SKILL.md)。模型不能通过这些工具挂载驱动、授权、确认更正、发布文件或指定其他身份。远端任务不继承本机工具。
- 在「按 G2 复核实验 07」查看全表结果。固定规则只用于经过内容校验的 G1、G2 与演示原件。变更教学材料时需要同步审核规则。清单缺失时不返回历史结论。初版 G2 在 S3 触发，G1 无触发。S4 缺测中断连续性。
- 模拟补测或人工录入只生成候选，五分钟内由用户确认，0 有效。接受 29.9 °C 后 G2 无触发，保留旧版。拒绝、过期和重启均不自动采用。报告和拒绝记录保存在 `<state>.lab07.json`，确认句柄仅存于内存。
- 选定一个已配对节点，预览 S2、S3 的编号、相对秒数、温度，由用户确认后创建 15 分钟的文件共享。补测开始即取消待发预览，接受或拒绝后均须重新预览。目标身份、预览、报告摘要和期限在宿主复核。原始 CSV、私密列及报告不会随计划自动共享。撤销不能收回已交付的数据。

## 线上的数据

沿用 `contracts.Version=1`。本机同源 `POST /api/station` 的 `probe.register`、`probe.devices`、`probe.check`、`probe.sample`、`probe.remove` 只管理本机。后三个操作用 `id` 指定注册返回的 `ref`。`lab07.start/status/sample/manual/confirm/reject/preview/share` 处理报告及其交付。远端只用既有的受权 `share.list` 和计划请求。

| 场景 | 可见内容及校验 |
|---|---|
| 默认配对、普通档案、普通计划、工程计划 | 不附带外设。只写设备标签不能代替授权 |
| `profile` 显式附 `devices:[ref]` | `Resources.devices[]` 有 `viewOnly=true`，只看状态 |
| `allowPlan` 显式附 `devices:[ref]` | 授予指定设备一次文本计划，在原有有效期和任务绑定内可采样。首次接单绑定任务，不接受第二个任务 |
| 计划步骤 `requires.devices:[ref]` | 每步一个引用。司南按已认证节点、负载、标签、可用状态筛选。接单端按本机最新状态再匹配，拒绝未授权、只读、忙碌、过期、离线或已更换的探头 |
| 计划步骤 `requires.sample` | 按 `lab07.S3` 或 `lab07.S5` 选获准的同测点探头。只读步骤失联或被撤权时由司南决定是否改派。唯一引用仍用 `requires.devices` 固定 |
| 本机 `probe.withdraw` | 用 `id` 指定授权、`payload.ref` 指定注册引用。撤销此测点的后续读取和转授权，抹掉旧回执内容。其他测点和已授权资料不受影响 |
| `allowPlan` 的 `material` | 仅允许读取本机当前的 `集合.版本`，按小写标识精确匹配。`requires.material` 调用本机检索，只返回命中段落与出处 |
| `allowPlan` 的 `peerReads` | 收发双方显式开启且相互配对时，由消费端凭短期票据向来源拉取直接依赖。默认沿用内联交接 |
| 采样与交接 | 设备端调用本地驱动，沿原操作回执返回带 `source=simulated` 的 `Reading`。司南保留复核所需的结果。相同操作重投复用回执 |

`probe.register` 的 `id` 可选 `S3` 或 `S5`，默认 S3。实验 07 的原表补测仍限 S3。`Peripheral.sample` 是测点标识，`ref` 是某次注册的唯一引用。工作台可以单独撤回测点，已交付给其他节点的数据无法追回。见[异构节点实测](../sinan-dock.md)。

`Peripheral` 带 `ref/kind/source/unit/online/busy/viewOnly/checkedAt/lastValidAt`。两个时间均为 Unix 毫秒，后者可缺省，表示本机上次有效读取。`Reading.sampledAt` 仅在有真实采集时刻时填写。本轮仅支持 `sensor.temperature`、`simulated` 和 °C。引用随重新注册而变化。探头唯一时掉线不能改派给同标签的普通设备。

## 联调与分工

```sh
go test -count=3 -p 1 -tags=mesh -run 'TestDeviceMesh|TestDeviceReview|TestReadCatalog|TestCapabilityPortLocalLanes|TestCapabilityToolRoundTrip|TestP4JointHandoff' ./cmd/rhyax ./internal/bridge ./internal/rhyax ./internal/extensions/devices
npm run build
go build -tags mesh -o .local/rhyax-mesh.exe ./cmd/rhyax
node scripts/station-eval.mjs
```

Go 联测使用回环地址、真实配对及 MCP 子进程，决策由测试替身提供。`TestDeviceMeshLifecycle` 包含关闭端点、保留身份重新监听、撤销授权与配对、换设备。`TestDeviceMeshNavigator` 检查采样到下游复核的依赖交接。浏览器脚本在 Windows 上启动独立进程与本机模型替身，核对预览失效、明确确认、两行交付及重放拒绝。

- P2 维护配对、地址变更、重连、撤销与回执。下一步做双机换址、断流重连及 #13 长稳验证。无需新增公开外设广播。
- P3 维护 MCP 适配、真机接入、掉线状态与可信 Skill 装载。先用同一温度探头接口提供真机样本、缺测、断连与移除用例。扩展来源和单位前与 P4 一起确认字段及验证规则。
- P1 的规则计算、更正、对照检索及受限导出已接入。下一步可验证不同讲义、单位冲突和教学解释。跨端接续同一报告尚待联验。
- P4 维护目录、授权、运行时、分工、前端和回归。后续验证真实模型调度、多个同类设备之间的替代条件和在途故障。此轮不承诺物理设备、跨公网、长稳或真实模型实测。
