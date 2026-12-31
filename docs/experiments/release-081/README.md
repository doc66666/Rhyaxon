# 0.8.1 回归与历史实验源码

[发布索引](../../release-0.8.1.md) · [第 01 至 11 轮的提交、结果和失败案例](../../client-0.8.0-index.md) · [0.8.1 迁移说明](../../client-migration-0.8.0-to-0.8.1.md) · [下载文件校验值](results/SHA256SUMS)

## 本轮发布复核

在本目录执行 `python replay.py` 即可读取留存样本。它不启动应用、访问网络或调用模型。发布核验使用现有包和确定性测试，未重跑历史付费模型实验。

| 范围 | 证据与结论 |
| --- | --- |
| 灯塔与网络 | [mesh 测试](results/mesh.txt)通过。cmd/lighthouse 本身没有单元测试，另行校验了 Linux x64 灯塔归档内的文件 |
| 协作、稀疏组网与回执 | [23 个顶层用例](results/regression.txt)首轮通过 22 个，缺少旧程序跳过 1 个。用 v0.5.2 的 cmd/lighthouse 设置 RHY_052_LIGHTHOUSE 后[单独补跑通过](results/legacy.txt)。该场景只验证老灯塔没有公开目录时的私码、回执、私信与附件 |
| 工程诊断与蜂群 | [工程诊断和交接结果](results/rings.txt) · [新增用例](../../../cmd/rhyax/swarm_rings_mesh_test.go)。真实回环身份、独立状态和接手路径，模型以固定交接请求替代。2、3、4 个执行者均在第二轮无进展闭环冻结，分别为 4、6、8 次确认交接 |
| Git 隔离及启动器 | [Windows](results/win-pool.txt) 和 [Fedora WSL2](results/linux-pool.txt) 的 TestGitNullConfigAndHooks 均通过。Windows Git 2.51.0.windows.2，Linux Git 2.54.0。另用 [Windows PowerShell 5.1](results/launcher-test.txt) 验证启动器。受限环境用模拟宿主响应复现，未在当事人机器上提升权限 |
| 发布后 Windows 安装 | [Windows Server 2022 与 2025](https://github.com/doc66666/Rhyaxon/actions/runs/52997414129) 各自下载并核验安装器、隔离安装、浏览器回退和随包工具，两项均通过 |

从仓库根目录运行新增专项测试，Windows 和 Linux 的包测试不需要模型密钥。

```sh
go test -count=1 -v ./internal/pool -run '^TestGitNullConfigAndHooks$'
go test -count=1 -v ./internal/bridge -run '^TestSwarmCountsConfirmedEdges$'
go test -count=1 -tags=mesh -v ./cmd/rhyax -run '^(TestSwarmFreezeMeshRings|TestProjectDiagnostic|TestProjectCheckLocalOnly)$'
```

## 12 月 31 日的拓扑刷新对照

[稳定网络](testdata/13/run.mjs)和[停机重启](testdata/13/restart.mjs)均使用四个独立 Windows 工作台和一个本机灯塔。先在 db1a06b 观察，再以 073441e 复测。各轮四端版本一致，缩放 125%。[修复前](topology/before)出现整图重建，[修复后](topology/after)四端共 1,622 帧，没有整图重建或头像画布缺失。统计来自浏览器动画帧回调，不能换算为网络掉包率。

[第四个工作台退出和恢复](topology/real-drop/phases.json)时，另三端本机已连数量均为 3 → 2 → 3，选中设备及缩放保留。逐帧文件的 status 数组前三项为设备数、缺失头像数和图上全部边数，包含邻居报告，和本机连接数分开计。上述证据限于单子网，跨子网的 [#34](https://github.com/doc66666/Rhyaxon/issues/34)、[#35](https://github.com/doc66666/Rhyaxon/issues/35)、[#36](https://github.com/doc66666/Rhyaxon/issues/36) 仍待验证。

## 历史脚本存档

[testdata](testdata) 按轮次保存原实验脚本，统一行尾，去掉已完整包含于两份 UI 脚本的临时拼接片段。各轮工作台入口、校验器和失败现场的采集方式可能不同。脚本按原版本归档，不作为当前版本一键测试套件。原始用户配置、私有身份、密钥、模型对话、运行目录和原始交付物未随库发布。依赖这些输入的校验器需配套的本地证据。

| 目录 | 范围 |
| --- | --- |
| [00](testdata/00) · [01](testdata/01) · [02](testdata/02) | 0.6.2 多网基线、并发、用户入口和接单卡 |
| [03](testdata/03) · [04](testdata/04) · [05](testdata/05) · [06](testdata/06) | 跨跳同步、重复交付、司南掉线接管、恢复和回执 |
| [07](testdata/07) · [08](testdata/08) · [09](testdata/09) | 跨网委托、续作换人、多人修改和上下文隔离 |
| [10](testdata/10) · [11](testdata/11) | 工程独立验收、博客部署及实际访问 |
| [12](testdata/12) | 蜂群、司南和清理后的同步 |
| [13](testdata/13) | 头像与连线刷新、掉线重连、移动界面模拟 |

重跑前先核对脚本对应版本、参数和原始实验边界。动态实验请使用独立的临时目录和隔离设备。部分场景会停止测试进程、重启工作台或改写测试文件。部分历史用例设置了原构建哈希，另有脚本依赖单独的测试素材。使用真实模型的脚本会产生费用，不应批量自动执行。

复测第 13 轮时，将 LAB_BIN 指向工作台可执行文件，在同路径加 .sha 后缀的文件中放入小写 SHA-256。LAB_LIGHT 指向灯塔程序，LAB_PW 填可由 Node 解析的 Playwright 模块路径。安装 Chrome 后分别执行 `node testdata/13/run.mjs fresh-stable` 和 `node testdata/13/restart.mjs fresh-drop`。每次使用新的输出目录。移动界面模拟另需编译后的 handset.js，不代表 Android 实机验收。
