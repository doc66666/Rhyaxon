# 潮生 Linux 0.5.2-1 验证记录

[安装与升级](../../linux.md) · [测试清单和运行指标](checks.json) · [六个发布包校验值](SHA256SUMS) · [成员协议迁移说明](../../client-migration-0.5.1-to-0.5.2.md)

## 范围和结论

本轮基于 v0.5.2，在 Linux 上检查了成员变更、掉线交接、并发和文件传输。服务器终端和桌面调用同一套本机成员接口。四个客户端在两座本地灯塔上测试，不使用生产邀请码。模型服务由本机模拟，全程不调用计费 API。

| Linux amd64 回归 | 通过 | 跳过 |
| --- | ---: | ---: |
| 桥接 | 25 | 0 |
| 组网 | 93 | 3 |
| Axon 运行时 | 257 | 13 |
| 客户端与任务接续 | 75 | 0 |
| 合计 | 450 | 16 |

按包和顶层测试名称计数。客户端最终分三组运行，与首轮 75 项逐一核对。额外用 Go 竞态检测运行两轮，每轮 17 项，不重复计入总数。跳过的 16 项涉及外部网络、长稳开关、辅助进程和需要单独输入的实况回放，名称见 checks.json。

## 发现与复验

首轮 TestLighthouseStationFile/upgrade 在直连建立后报告仍在中继。加上采样记录后，30 次均显示发起端读取旧快照，随后会话获取动作触发了新路由。旧测试只在一个方向拉取文件，却同时检查了两端的出站会话。对端并没有在新路径上发起拉取。

调整验证顺序，先等待两端都完成直连认证，双向各拉取并校验新文件，最后只读检查各自的发送连接池和展示路由，避免主动拨号影响判断。同一场景连续 30 次通过。此处仅修正了测试，没有改动生产路由选择。

- 48 个虚拟节点断开 18 次，恢复 18 次，连接峰值为 13。另测 12 节点热点迁移。
- 严格 NAT 下主中继断开和静默时，本轮切换分别耗时 155 毫秒和 4.52 秒。两次任务都只派发和执行一次，6,291,473 字节文件均从非零偏移继续并校验通过。用时是本轮测量值。
- 0.5.1 升级保留身份、模型和邀请。无效码、原网码和取消操作保留原连接。切网后设备名称保留，身份和配对切换。移除离线设备后，目标重启退回选网页。换灯塔后身份不变，退网重启后不必重配模型与灯塔。
- Debian 13 离线容器中验证 CLI 与 Desktop 的安装、替换、卸载和两种免安装包。WebKitGTK 在 Xvfb 下验证首次配置、工作台、成员对话框与取消。QEMU 验证 ARM64 两种包的程序一致性和启动、查询、关闭。

真实桌面输入法、窗口缩放、硬件图形加速、ARM64 真机和跨运营商表现仍需另测。云端只对真实节点做原地升级和状态核对，未对真实子网执行退网或移除。

## 复验方法

按 [构建说明](../../linux.md) 准备环境。安装包测试使用 [Linux 联测脚本](../../../scripts/linux-client-eval.py)，传入当前客户端和本地测试灯塔路径。可加 `--desktop --files` 测试桌面和文件，或加 `--upgrade-from 旧版程序路径` 验证迁移。测试使用独立的临时用户目录。

在仓库根目录用以下命令复验。go test 的竞态检测需要本机支持 cgo。

```sh
go test -tags=mesh,client ./internal/bridge ./internal/mesh ./internal/rhyax
cases=$(python3 -c 'import json; print(json.load(open("docs/experiments/linux-052/checks.json"))["client_selection"])')
RHYAX_WALL_TEST=95s go test -tags=mesh,client ./cmd/rhyax -run "$cases" -timeout 15m -count=1
go test -race -tags=mesh,client ./cmd/rhyax -run '^Test(Membership|Linux|LighthouseStationFile)' -count=2
go test -tags=mesh,client ./cmd/rhyax -run '^TestLighthouseStationFile$/^upgrade$' -count=30
```
