> 新版安装和协作流程见[桌面版与子网协作](./client-access.md)。下文保留旧版联调与源码运行记录。

# 潮生 · 今晚现场控制单

四台 Windows x64 笔记本、一台红米和一台 Linux 服务器即可。允许电脑使用不同网络。第一场同一测试用户管理四台设备，第二场保留甲的 A、B，把 C、D 切到乙、丙的独立身份。服务器提供灯塔和手机入口，手机负责发起单机对话、换端接续和观测。全场项目开发只在第一场进行。

[分机说明](night-operator.md) · [投屏题板](../lab/night/board.html) · [手机调试](android-lab.md) · [课程核对单](../lab/night/learning/organizer/answers.md) · [工程核对单](../lab/night/engineering/organizer/README.md)

## 开场前

1. 控制电脑保留完整仓库。给获准的测试电脑各发 `.local/tonight/Rhyaxon-字母-x64.zip`，用 SHA256-roles.txt 核对。包内含灯塔准入凭据，请勿公开。缺 Git 或 Node.js 版本较旧时，把[便携工具包](night-tools.md)解压到同一层。每台只开自己的客户端。避免把整个仓库、测试答案、个人密钥复制到其他设备。
2. 打开 [接入站管理转发](../scripts/owner-console.cmd)，用[本机管理地址](http://127.0.0.1:47931/)确认入口。此连接只供管理员操作。四台电脑运行 `1-Campus.cmd`，首先让 A 加入接入站已有的测试子网，再由 A 用三张独立自有设备邀请接入 B、C、D。网络模式仅测连接。正式开跑前，每台要执行任务的电脑单独启用模型、确认可用额度。凭据只在可信电脑上输入。档案摘要可能在配对时触发模型请求。
3. 在电脑各自运行 `3-Prepare.cmd` 并选 1，确认展示的身份和资料。核对各机器上显示的短码，A 选自己为默认司南。A 与接入站双向授权工作台。用[手机管理页](http://127.0.0.1:47931/mobile)给红米仅开放 A。优先使用[原生 Android 应用](android.md)，在手机右上角核对测试站信息后输入 12 位配对码。使用备用浏览器时先核对 HTTPS 证书及指纹。进入任务前确认红米使用移动数据，电脑可使用不同出口。手机初始只读，做接续时单独允许发文字。检查方法见[手机工作台](mobile.md)。
4. 在 A 的仓库根目录操作下方命令。短码必须来自各台当场显示的末八位。脚本只访问 A 本机回环端口，所有派发走现有客户端。没有远控其他电脑、代替同学同意或自动启用计费的入口。

```powershell
node scripts/night.mjs init
node scripts/night.mjs list
node scripts/night.mjs status
node scripts/night.mjs bind campus B=实际短码 C=实际短码 D=实际短码
node scripts/night.mjs snapshot
```

投屏题板可离线双击，左右键换题。答题后再点「展示追问」或「找回完整题面」。课堂 PNG 和题板均为合成练习，不能作为系统运行证据。拍摄时把题板和真实工作台分开，保留两者之间的切换。

若只有这一部红米，先拍电脑全景，再把手机切到移动网络做接续。手机与电脑同框时用另一台笔记本的摄像头或支架拍，拍不到就分别录两端，以当场复习卡编号和时间对齐。USB 线只供调试和取证，不要开启 USB 网络共享。

## 镜头前只讲一个问题

同学在手机上留下一个没听懂的问题，回电脑查原课件，发现自己的答案和组员又对不上。先自己作答，再向有原图和勘误记录的同学核实，最后把一条修正过的解释带回手机。用户选联系人后再确认发送。授权范围由界面表达，现场无需照读脚本。

1. 先请试用者用自己的话说出困惑，记录第一版答案。讲义 P8 讨论乱序，P12 讨论结束标志，两题独立，不能把两种错误混为一谈。
2. 把 P8 的学习效果留在镜头里。另给一道未展示过的题，按顺序到达两段数据，第一段从 6001 开始、长度 40，第二段从 6101 开始、长度 20，开始时接收方期待 6001，均没有 SYN 和 FIN，接收方会缓存乱序数据。请学生先说第二次 ACK 和理由。然后补齐中间缺的 60 字节，再请学生判断。控制人留底为 6041 和 6121。先记学生原话，再由系统反馈。答错也保留。
3. 让同学从自己的角度说一句哪一步省了事、哪一步麻烦。记录本人有无参与开发、是否需要提醒、找到依据用时，人工提示单独记。没有实测过的收益不要写成数字。
4. 计划勘误、方法迁移与工程开发分别录。温度、电压和无关通知属于对照试验，工程回放展示同一子网开发能力。演示剪辑时把它们单列，保留完整测试记录。不要让试用者对着镜头念题目编号、算法名称或委托范围。

## 第一场　自己的设备完成学习和开发

每条命令独立执行。预览题面时省略 `--send`。需要授权时，B、C、D 在自己的 `3-Prepare.cmd` 中选相应项目，输入 A 短码。每轮每机一次，授权在 15 分钟内发起有效。重启或过期需重给。

| 轮次 | 控制与配合 | 通过依据 |
| --- | --- | --- |
| 手机接续 | 手机上选 A，发「我把第二次 ACK 写成了 4521。先别报答案，我到底该看收到的最后一个字节，还是中间缺的那一段？」回电脑先看原问题，追问「我刚才是怎么想错的？给我一句能写进错题本的提醒。」 | 核对同一工作台的原题与回复。做完快查后，让学生在手机上用自己的话解释新题。核对手机摘要，刷新后不重复发起。 |
| 蜂群快查 | B 选 2。执行 `node scripts/night.mjs run swarm --send --follow`。 | 看 B 返回 N2 的位置与 P8 报文依据。此轮只向 B 开放蜂群入口，不用它证明开放网络的自动择优。 |
| 计划勘误 | B、C、D 各选 3。执行 `node scripts/night.mjs run plan --send --append`。 | 核对 G2、G1 与 S1 至 S6，追加一次 S2 假设。记录原计划修订、依据与原表是否保持不变。 |
| 记忆前测 | A、B 双向同意工作台后，执行 `node scripts/night.mjs run methodTest --send --round before`，也可在 B 本机粘贴预览文字。 | 保留 B 的首答，标明该设备此前是否已有相同习惯或对话。 |
| 方法分享 | A 先 `node scripts/night.mjs publish` 查看方法卡，经本人确认后执行 `node scripts/night.mjs publish --send`。B 刷新目录、预览、主动采用。 | 只发给 B。A 核对采用回执，C、D 不得出现该卡。表述为用户确认后分享的经验，不能说成系统自动习得。 |
| 迁移与对照 | 执行 `node scripts/night.mjs run methodTest --send --round after`，等 B 回答后再执行 `node scripts/night.mjs run methodControl --send`。 | 在 B 记录方法参考次数。实验复核命中，读书会通知不应命中。在 A 撤回，B 同步再核对。相同设备复问有历史影响，不能仅凭话术判断因果。GPU 编码状态需另取证。 |
| 工程开发 | B、C、D 各选 4。先 `node scripts/night.mjs ready engineering`。通过后执行 `node scripts/night.mjs run engineering --send --append --seconds 900`。 | A 负责司南，其他三台为可用候选，实际使用几台由任务决定。保留拓扑、工程接力、沙箱结果和真实运行输出。按[独立验收单](../lab/night/engineering/organizer/README.md)用公开和保留两份 CSV 验证。 |

自动追加只在执行中发生一次。文本补充给司南，开发补充发给正在统计或回放的步骤。若要亲自选择工程环节，先用 `run engineering --send` 启动，再运行 `node scripts/night.mjs watch --case engineering-1 --seconds 0` 对照序号与工作台，确定后运行 `node scripts/night.mjs watch --case engineering-1 --step 2 --append --send`，把 2 换成实际序号。错过执行窗口要如实记录。观察超时不取消任务，也不视为完成。

## 第二场　同学间答疑与交接

先确认工程已结束，保留第一场工作区。四台退出客户端再运行 `2-Classmates.cmd`。C、D 创建各自子网，新建档案。A、B 保留原身份。A 用普通联系人邀请分别配对 C、D。旧档案可能仍显示为离线，务必使用**新短码**。跨用户不给工作台权限。

```powershell
node scripts/night.mjs status
node scripts/night.mjs bind peers C=乙的新短码 D=丙的新短码
node scripts/night.mjs snapshot
```

1. 运行 `node scripts/night.mjs run delegate --send --follow`。只邀请乙。乙本人看清范围后接受。留存第一次回复，先不揭晓 FIN。
2. 展开题板第五页被遮挡的字段。运行 `node scripts/night.mjs run discuss --send`，用普通聊天向乙补充 FIN。乙在原对话作答。若乙未反问，记录为甲主动澄清。
3. 切到第六页，运行 `node scripts/night.mjs run handoff --send --follow`，独立邀请丙比较两版。丙核对自己包内的勘误记录，再把登记号和生效版单独回复甲。单机委托只收到获准的题面。持有人亲查原件与模型推算分别留证，不转发乙的对话。
4. 拍下每次实际收件人及无关方状态。记录甲、乙、丙三个子网的两次点对点协作，未发起联合工程或递归委托。

## 记录、停顿与恢复

- `.local/night-ops/47831/` 内的 shoot.csv 和 field.csv 共 28 个空白镜位，按镜号填写真实时间、设备、结果和片段路径。建议使用 `M2-A-01` 这样的名称。照片、视频、复核结果分别存到 photos、video、checks。安卓截图另存于 `.local/android-lab/evidence`，用编号关联。素材需获得现场参与者许可，先暂停拍摄配对码、口令和私聊，分享前另做脱敏。
- `snapshot` 只记录控制端能看到的路由、方法状态和计数器。运行中执行 `watch` 才能持续记录变化。runs 下是时间、节点代号、依赖、修改和结果摘要，不能单靠全局流量计数证明某一笔传输。control 内有本地任务标识，勿分发。关闭程序前把实际答案和交付文件另存。
- 若请求超时，先到原工作台核对是否已接收。用 `node scripts/night.mjs watch --case plan-1` 接续观察。要重开独立场次须显式指定 `--round 2`，绝不把重开当作接续。撤权或重新配对后，重新确认身份和短码。结束时撤回方法、手机授权和临时工作台访问，关闭本次调试转发。
- 离线复演依次执行 `node scripts/night-rehearsal.mjs`、`node scripts/night-engineering-rehearsal.mjs`、`node scripts/mobile-eval.mjs .local/clients/windows-amd64/rhyaxon.exe`。这些脚本用独立临时目录和本机替身。工程演练在写代码前按设计停止。真实模型交付、异网线路、红米证书与真机触控留给现场。
- 如需重新制作，先按[Windows 打包说明](windows-lab.md)构建客户端，在保有灯塔准入文件的本机运行 `python -X utf8 scripts/pack-night.py`。用 `node lab/night/learning/organizer/check.mjs` 验证资料与清单，运行 `node scripts/night-board.mjs` 在 .local/night-ops/teaching 生成宽屏和手机两套素材。
