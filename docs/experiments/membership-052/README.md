# 0.5.2 子网成员变更实验

2026 年 12 月 29 日，基线为 v0.5.1 的 918e331。实验只对当前 Windows 客户端和共享 Go 运行时做变更。使用 Windows x64、Go 1.27.5、Node 24.12.0 和本地隔离数据。界面测试运行 Edge 无头浏览器、四个实际桌面后端和两座本地灯塔，模型目录由本地 HTTP 服务提供。任务测试使用确定性模型桩，允许在接单后精确注入故障。全程不调用付费模型，不使用个人网络、用户档案或真实设备凭据。

## 要验证的假设

- 将退网决定和网络通知分开持久化，可以在断网时完成本机退网，恢复后再同步撤销。
- 移除和断网必须走不同的任务路径。前者取消设备的执行资格，后者允许原有回执续接。两种情况都不能自动重做一次状态不明的写入。
- 退出者如果连接了多组设备，可用已认证邻居串接幸存者，避免补成全连接。远端名单、默认司南和共享授权应一起收敛。
- 换灯塔只变更连接入口，不应重建成员和计划。换子网则要换身份，不能继承原网授权。

## 验证过程与结果

| 注入点 | 实际检查 | 证据 |
| --- | --- | --- |
| 错误子网码、当前网码、有效新网码、旧标签页重放、错误及正确灯塔码 | 错误输入保留原身份，有效切网保留设备名但更换身份，退网后从原根目录重启不重新入网 | [四轮成员测试](checks/race-final.log) |
| 关闭灯塔和收件端，发送端退出 | 断网写入待送记录，恢复旧灯塔并重启收件端后验签、落盘、签收，篡改动作与重放被拒。此项显式驱动投递函数以逐步断言 | [离线退网](checks/race-final.log) |
| 被移除端关机后重新上线 | 真实后台任务投送撤销通知，被移除端自动退回选网。旧指纹、间接驱逐自己均被拒绝 | [离线移除](checks/race-final.log) |
| 三节点移除默认司南 | 撤销目标授权，保留其他设备授权与本机记录。执行中及排队快照分别标为待核对和阻塞，已保存的文件保留，撤销后迟到成功不覆盖进度 | [授权及快照](checks/race-final.log) |
| 五节点星形中心主动退出 | 四台幸存设备只新增三条配对边，遍历确认同一连通分量。统计为配对关系，不代表持续占用三条业务连接 | [稀疏修复](checks/race-final.log) |
| 强制移除唯一中间节点，两端同名 | 三轮均按指纹互认，重启幸存者后原桥接设备和默认司南均未恢复 | [同名及重启](checks/bridge-race.log) |
| 尚未派发步骤，原司南离开 | 任务退回发起端一次，篡改目标被拒，重复请求复用同一后续计划。交接使用原有计划账本 | [计划交接](checks/race-final.log) |
| 已接单未交付时换灯塔或移除执行端 | 各四轮。换灯塔均 completed，移除均 blocked，保留恢复信息。8 次均只调用一次执行端 | [执行中故障](checks/busy-race.log) |
| 加入中途放弃后另选子网 | 无需重新登记灯塔或配置模型，未沿用半成品身份 | [放弃入网](checks/race-final.log) |
| 客户端取消、无效码后改正、切换、窄屏退出、刷新、远端移除 | 先在管理页验证，再改为停留在工作台验证。打包所用可执行文件完成全部断言，无页面异常 | [首轮](checks/ui1.log) · [工作台](checks/ui2.log) · [安装包内核](checks/ui-bundle.log) |
| 既有双灯塔严格 NAT 环境，主中继断开或静默 | 两轮均只发起一次任务和一次执行，6,291,473 字节文件均从非零偏移接续并校验。第一轮分别 171 ms、3.706 s，第二轮 93 ms、3.432 s | [第一轮](checks/regress.log) · [第二轮](checks/regress-final.log) |
| 本机或远端托管项目备份，撤走原执行权 | 两轮、每轮两种备份路径，均为旧端派发 2 步，新端派发 1 步，重复 0 次，3 份文件，最终交付 1 次 | [项目及回执](checks/regress-final.log) |
| 48 节点稀疏组网与 12 节点热点迁移 | 两轮共 36 次断链全部恢复，持续热点重置均为 0，连接峰值均为 13，偶发重拨依次为 269、270。原始计数见日志，跨轮时延受本机并发构建负载影响 | [复算数据](metrics.json) |

最终以七组四轮、两种执行中故障各四轮、同名桥接移除三轮合计 39 个场景验收，均启用 Go 竞态检测。既有网络及业务回归为两轮各 26 个顶层测试，子测试不重复计数。早期通过记录只作过程证据。48 节点验证复用原稀疏网络压力模型，成员变更专项最大为五节点，不能把两项合并声称做了 48 台真实设备退网。故障转移对照与手动换灯塔也分别记录。

两轮 48 节点初始化分别耗时 26.65 秒和 107.71 秒。已建立的热点连接读请求 p95 分别为 2.023 ms、5.584 ms。第二轮更慢，不能据此声称时延改善。这里使用同一套既有用例对两个开发阶段回归，两轮均有新代码，没有独立复跑原版作为性能基准。

## 实验中发现和修正的问题

1. [首次内部回归](checks/internal.log) 在排队用例出现一次角色顺序断言失败。[原样复跑](checks/queue.log) 十次通过。检查发现该用例默认只启动两个角色，与默认不限制并行数不一致。只在该测试指定并行数为 2，明确制造排队，产品默认不变。[修正后十次](checks/queue-final.log) 和 [内部包全量回归](checks/internal-final.log) 通过。
2. 早期退出弹窗把自动接单的权限计为共享。按 Automatic 排除后，在窄屏上断言不存在虚假共享计数。给工作台的 flows 读取补充与控制接口一致的选网状态通知。
3. 补充放弃入网时的目录轮换后，首次构建出现 [dir 作用域错误](checks/intermediate-vet-final.log)。已修正并保留失败构建和复跑记录。[静态检查](checks/vet-final.log)、[最终构建](checks/package.log)、[安装器自检](checks/installer.log) 通过。
4. 已撤销的文件传输仍有可能收到迟到完成回调。增加终态保护，测试同时保留已完成的拷贝。中间设备离开前引荐邻居，排除已撤销身份再次被介绍的情况。

## 复现与复算

在仓库根执行下列命令。需要 Go 竞态检测工具链、Node 依赖及 Edge。临时目录仅存合成测试资料。完整实验包中的脚本路径与仓库一致。

```powershell
go test -tags mesh -count=1 ./internal/...
go vet -tags mesh ./cmd/rhyax ./internal/mesh ./internal/bridge
go test -tags mesh -race -count=4 -timeout 16m -v -run '^TestMembership(Switch|Offline|Remove|OfflineRemoval|Bridge|Handoff|Abandon|Executing)$' ./cmd/rhyax
go test -tags mesh -race -count=3 -v -run '^TestMembershipRemoveBridgeAndRestart$' ./cmd/rhyax
$tests = (Get-Content docs/experiments/membership-052/checks/regress.log | Where-Object {$_ -match '^--- PASS: Test'} | ForEach-Object {($_ -split ' ')[2]}) -join '|'
go test -tags mesh -count=1 -timeout 18m -v -run "^($tests)$" ./cmd/rhyax
npm.cmd run build
go build -tags mesh,client -o ../node.exe ./cmd/rhyax
go build -o ../hub.exe ./cmd/lighthouse
node scripts/membership-eval.mjs
python scripts/build-windows-desktop.py
python docs/experiments/membership-052/verify.py
```

[管理界面](screens/01-members.png) · [更换灯塔](screens/02-replace.png) · [窄屏退出](screens/03-leave.png) · [迁移说明](../../client-migration-0.5.1-to-0.5.2.md)

## 结论与后续

本机退出无需所有设备同时在线。曾经配对、能够重新联系旧灯塔或其他幸存者且实现了相应协议，是远端收敛的前提。只有唯一桥接者突然永久失联且两侧此前没有配对或可用介绍路径时，无法凭空重建信任。多灯塔互联、其他端升级、长期离线超过一轮灯塔槽位有效期、真实公网和断电破坏文件系统都未在这里验证。下一步适合在其他客户端跟进后，复测长时间休眠、旧灯塔下线及移动端恢复。不要用离线时长作为退网证据。

日志已清理本机绝对路径，保留历史失败、合成节点标识和测量值，截图中不展示有效邀请码。实验包不含实际身份、私钥、模型配置和待送通知。
