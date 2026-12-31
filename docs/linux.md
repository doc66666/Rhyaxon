# 潮生 Linux 0.8.1

服务器和桌面是同一种子网节点。桌面版包含终端命令。灯塔由管理员另行部署，客户端不会自动架设灯塔。

## 安装与打开

Debian 及兼容发行版从下载目录选择一个包。桌面版已经包含命令行，两种包可相互替换。使用正常登录账户运行客户端。

```sh
# x86_64 桌面
sudo apt install ./rhyaxon-desktop_0.8.1-1_amd64.deb
rhyaxon gui
```

```sh
# x86_64 服务器。ARM64 服务器将 amd64 换成 arm64
sudo apt install ./rhyaxon-cli_0.8.1-1_amd64.deb
rhyaxon
```

免安装包解压后在包内执行 `./rhyaxon` 或 `./rhyaxon gui`。保留同目录的 tools 和桌面组件。基础运行需要 Git、受信任的证书和 UTF-8 终端。桌面需要 GTK 3、WebKitGTK 4.1（2.40 以上）、GIO 和图形会话，构建机为 Debian 13，桌面启动器需要 glibc 2.34 以上。没有桌面环境时直接用终端。中文显示需要系统或 SSH 客户端有中文字形。

工程协作另需 Bubblewrap 0.8 以上和可用的非特权用户命名空间。安装包内置 Node.js 24.12.0，工程隔离进程优先用随包版本。本机已有 Node 时普通命令仍优先使用系统版本。自选 Go、Python 工程需要对应语言工具链。受限容器可能禁止工程隔离进程，普通对话和组网不依赖这些工具。不要为了试用在宿主机上全局关闭隔离。

## 从旧版更新

服务器选 CLI，桌面选 Desktop。先看 `rhyaxon tasks` 和 `rhyaxon flow`。有进行中的任务时先完成或手动暂停。由 systemd 管理的实例用 `systemctl --user stop rhyaxon` 停止，其他实例使用 `rhyaxon shutdown`。在原账户下保留配置和工作目录，使用上方安装命令升级。免安装包解压到新目录，保留原包。再用原启动方式打开，通过 `rhyaxon --version` 确认版本，通过 `rhyaxon status` 核对身份。

建议先备份当前用户的配置与工作目录。同灯塔发现需要先更新到 0.6.0 灯塔，保留身份、登记和端口。使用旧灯塔时新版客户端仍可通过私下联系码建立联系。从 0.6.0/0.6.1 升级无需重装灯塔或重新入网。先升级主备司南，再升级执行节点、发起端和查看端。旧司南可能拒绝新版的对话关联字段。升级前停止写入，备份配置、工作目录与任务清单。降级必须用独立目录恢复备份，不能让旧程序打开新版日志。旧司南不会验证新凭据，新司南收到旧执行端的口头完成时会显示未交付。0.5.2 会在切网后保存新的网络档案和活动指针。旧版无法识别这些指针，切换后不要在同一份数据上直接运行旧版。离线退出与移除需要接收端也升级。

0.5.1 的新任务不再共用 12 分钟倒计时。旧期限和授权期限照常生效。重启后默认按持久化回执继续已确认可恢复的工作，可能继续消耗模型额度。手动暂停保留，无法确认外部操作结果时需要复核。要关闭自动接续，在后台停止后运行 `rhyaxon start --resume-committed=false`。systemd 用户可用 `systemctl --user edit rhyaxon` 覆盖启动行，然后重启服务。

```ini
[Service]
ExecStart=
ExecStart=/usr/bin/rhyaxon serve --resume-committed=false
```

## 首次使用

1. 输入管理员提供的灯塔地址和 LH1 邀请。默认端口是 49285。选模型，配置自己的 API。密钥在终端隐藏输入。可选本机加密保存，以便重启后恢复。
2. 创建并命名子网，或输入 NET1 邀请加入。邀请在 24 小时内允许多台设备复用。邀请设备需在线，无需互填确认码。
3. 输入设备名，回车扫描并生成档案。可编辑职责、简介和标签。自动生成会调用已配置的模型一次，输入 `-` 可手填。中断后执行 `rhyaxon setup` 继续。

在已入网的设备运行 `rhyaxon invite` 查看子网邀请。`invite renew` 换新并使原码失效，`invite revoke` 撤销邀请。子网邀请只给自己的设备使用，避免在截图、共享日志或反馈中公开邀请码与密钥。

## 管理灯塔与子网

桌面选择「管理灯塔与子网」。终端执行下表命令，在交互工作台内加斜线，例如 /members。邀请码在提示后粘贴，终端隐藏输入。变更前核对设备和影响，输入 y 确认，直接回车取消。

| 命令 | 作用 |
| --- | --- |
| rhyaxon members | 查看当前灯塔、子网、自有设备、在线状态与默认司南。支持 --json，不返回邀请码或配对指纹 |
| rhyaxon remove 设备名 | 撤销指定自有设备的配对与共享。也可指定完整 ID 或至少六位的唯一末尾字符。重名时使用 ID |
| rhyaxon switch | 输入 NET1 邀请。验证通过后保留设备档案，以新身份加入。错误码或同网码不会退出原网 |
| rhyaxon leave | 退出当前子网或放弃未完成的加入。用 rhyaxon setup 接着创建或加入子网 |
| rhyaxon retry | 已提交切网但邀请方未回执时重试，无需重新填写设备档案 |
| rhyaxon lighthouse | 输入新灯塔地址和 LH1 邀请，验证后仅切换本机灯塔，保留当前身份、配对和任务 |

退网保留本机文件、聊天和模型，停止旧网共享，旧网记忆不会自动带到新网。能核对且未派发的文本计划会尝试交回原发起端，已在执行的任务按回执和备份处理。未确认的写入需核对。已经保存到其他设备上的文件不会远程删除。

离线退出或移除的通知由后台保留，旧灯塔和对端恢复可达后继续投递。若对端版本过旧或旧灯塔持续离线，设备名单可能暂时不同步。移除设备不会同时撤销其他有效邀请码，需要时在签发端运行 rhyaxon invite revoke。切换灯塔后原有子网邀请失效，需要在新灯塔上重新生成。不同灯塔之间不会自动互相发现。

## 跨子网联系

桌面打开「用户网络」添加联系人。终端用 `rhyaxon contacts` 区分已建立的联系和同灯塔公开名片，可加名称或 ID 搜索。设备入网仍走 `setup`，联系码只建立用户联系。查看目录不公开自己，也不会授权接单。私下码与公开名片独立，隐藏或撤销不影响已建立的联系。

| 终端命令 | 用途 |
|---|---|
| `rhyaxon contact show 青禾`、`rhyaxon contact hide` | 在当前主灯塔展示公开名片或关闭展示 |
| `rhyaxon contact code 青禾`、`rhyaxon contact revoke` | 显示 24 小时内可重复使用的联系码或撤销。有效期内重复执行返回原码，改名先撤销 |
| `rhyaxon contact add` | 隐藏输入对方的 CT1 联系码，核对名称和 ID 后按 y 添加。无需把码放入命令行历史 |
| `rhyaxon contact add 青禾` | 按公开名片添加。同名时使用完整 ID，对方离线时留意待回执状态 |
| `rhyaxon dm ID [消息]` | 私聊。省略消息查看最近记录、投递状态和附件 ID |
| `rhyaxon attach ID 路径`、`rhyaxon save ID 附件ID 新文件路径` | 发送文件或保存对方发来的附件，校验内容并保留已存在的文件 |
| `rhyaxon delegate ID 需求`、`rhyaxon jobs` | 发起普通委托、查看委托。使用 `jobs --json` 查看结果详情 |
| `rhyaxon accept 委托ID`、`rhyaxon decline 委托ID` | 接受或拒绝收到的委托 |
| `rhyaxon trust ID allow`、`rhyaxon trust ID ask` | 对这个联系人自动接收普通委托，或恢复逐次接收。自动执行会使用本机额度，联合计划和工程仍单独确认 |

上表的 ID 指联系人节点 ID，可用唯一的末尾 6 位或更长后缀。私聊及委托命令遇到带空格的名称请使用 ID。带空格的路径在 Shell 中用引号包裹。发现功能只看当前主灯塔，私下码不会出现在 `contacts --json`。网络详情在有近期成对测量时展示直连和中继延迟，短期偏好与当前传输路径分别显示。

## 终端工作台

输入需求即可发起对话。`/help` 查看命令，`/q` 离开。下列命令也可直接在 SSH 里执行。查询支持 `--json`，例如 `rhyaxon network --json`。

```sh
rhyaxon --version
rhyaxon status
rhyaxon limit
rhyaxon network
rhyaxon chat "当前工作目录在哪里"
rhyaxon send "请检查当前项目，输出一份 Markdown 说明"
rhyaxon tasks
rhyaxon flow
rhyaxon history
rhyaxon results
rhyaxon timers
rhyaxon transfers
```

- 用 `pause ID`、`resume ID`、`cancel ID` 控制本机任务或司南计划，`guide ID 补充要求` 引导本机任务。`plan 需求` 启动司南协作。跨用户授权、复杂表单、共享窗口和图形预览使用桌面工作台。
- `share 节点ID 文件路径` 共享文件。接收方用 `inbox 发送方节点ID` 查文件编号，`fetch 发送方节点ID 文件ID 保存路径` 保存到本机。已存在的目标文件会保留。路径含空格时在系统 shell 中加引号。
- `workspace 路径` 切换已有工作目录。`model` 更新模型。多终端与桌面共用会话，`chat` 等待本次请求的回复，`send` 立即返回消息编号。超过 90 秒可用 `history` 查看进度，任务仍在后台执行。

## 0.8.1 升级与执行资格

从 0.8.0 升级时沿用原灯塔、身份、模型、工作区和配对。先导出 `rhyaxon flow --json` 与 `rhyaxon history --json`，等运行中的任务结束或暂停。停服务后备份配置和工作区，再安装同架构的新包。先升级可接管任务的司南，再升级执行端和发起端。需要回退时，停止新版程序，使用旧版程序和同一时刻的备份恢复。不要让两个版本同时写入同一个目录。

`rhyaxon coordinator` 区分已授权、可执行和暂不可用的设备。`coordinator --json` 输出 allowed 与 executable。移动端可以通信、查看进度和发起请求，不能执行、担任司南或接管。目录同步期间等执行资格恢复后再指定司南。

本机作为司南时，`rhyaxon project --backup=设备完整ID 需求` 指定工程进度备份，`--backup=local` 仅保存在本机，省略该选项时自动选择。备份选项不改变其他参与设备的执行与交付权限。桌面保留暂不可用的手动选择，重新验证通过后可提交。

`flow 计划ID` 分别标注交付源缺失和本机副本缺失。只清理本机副本不会删除其他设备的文件。只读查询历史、蜂群接力与汇总容错和桌面共用同一套运行时。

## 跨网任务与验收

桌面工作台和终端共用一个节点。先从 contacts 取得联系人 ID。joint 会自动加入自己。下面的 ID、任务编号和保存路径都需替换为本机的实际值。

~~~sh
rhyaxon joint --project ID1:开发,ID2:复核 '完成并验收一个静态站点'
rhyaxon jobs
rhyaxon job 任务编号
rhyaxon job 任务编号 add '补齐窄屏布局'
rhyaxon job 任务编号 save 1 './交付文件.html'
rhyaxon job 任务编号 site start
rhyaxon job 任务编号 site open
rhyaxon job 任务编号 site stop
~~~

- 去掉 --project 即可启动联合计划。用 job --json 任务编号 查看结构化进度。发起人可用 pause、resume、stop、replace 原ID 新ID，参与方用 exit 退出。下一轮用 next 需求 继承已确认文件，或用 fresh 需求 从头开始。
- job 任务编号 fetch 附件ID 新路径 保存附件。save 的序号包含历史版本。接收时校验长度与 SHA-256，保留已存在的同名文件。
- plan、project、swarm 和 job 任务编号 add 丢失回执时，按提示使用 --key=原编号 和原文重试。新要求用新编号。history 关联计划编号、任期和修订。
- 静态网站交互验收需要本机可启动 Chromium 或 Chrome。没有浏览器时无法确认这项验收。普通对话、文件协作和灯塔无需浏览器。桌面显示需要 GTK 3、WebKitGTK 4.1 和 xdg-utils。终端服务器通过 site 查看回环地址，仅发起端能启动已验收的站点，图形登录后才能用 site open 打开。
- 独立工程验收使用本机可用的工具链。安装在用户目录的 Go 需要将 bin 放入服务的 PATH。隔离运行只挂载 SDK 所需组件，不挂载整个家目录。

## 拓扑与协作交付

`rhyaxon network` 展示本机、已配对设备和仅由邻居报告的节点。核对连接时看本机活动边。邻居报告附来源、跳数和时间，最近转发只表示历史使用。备用设备被发现时不会自动算作直连。可用 `rhyaxon network --json` 查看原始投影。

终端和桌面使用同一份计划。下列编号需要替换为 `flow` 中的实际值。在交互终端中使用命令时加前缀 `/`。

```sh
rhyaxon coordinator                  # 查看当前司南和候选
rhyaxon coordinator 设备名             # 同名时用完整设备 ID，local 切回本机
rhyaxon plan '制作一个静态站点，独立评审后再部署'
rhyaxon flow 计划ID                   # 查看步骤、执行记录、文件摘要、本机目录和完整答复
rhyaxon guide 计划ID/步骤ID '校验文章和静态资源后继续'
rhyaxon redo 计划ID/步骤ID '修改首页后重新验收'
rhyaxon extend 计划ID/步骤ID '继续补充使用说明'
```

`guide` 可补充运行中或排队的步骤。明确失败且标注可补充的普通计划会按当前版本修订失败步骤，保留有效上游。回执未知时先核对原任务。蜂群可用 `swarm` 发起，工程协作使用 `project`，适用各自的交付和修改规则。切换默认司南不会迁移旧任务。

发起端重连后会补齐详情和成果。等待“正在同步完整记录”和“正在同步交付文件”结束后，按 `flow 计划ID` 中的本机目录查收。不要直接打开别的节点报告的远端目录。

## 后台和配置

同一 Linux 用户的终端和桌面共用一份身份和后台。关闭窗口或退出终端后后台继续工作。`rhyaxon shutdown` 停止后台，`rhyaxon start` 再次启动。更新或卸载前先停止后台。桌面从系统应用菜单打开潮生，或运行 `rhyaxon gui`。

安装 deb 后可选用 `systemctl --user enable --now rhyaxon.service` 管理服务。先停掉手动启动的后台。用 `systemctl --user disable --now rhyaxon.service` 取消。是否允许最后一个登录会话结束后继续运行取决于宿主机的登录管理策略。

默认配置和日志在 `~/.config/Rhyaxon`（遵循 XDG_CONFIG_HOME），工作目录在 `~/Rhyaxon/Workspace`。用户私有目录权限为 0700。模型配置以 AES-GCM 保存，本地密钥单独存放在同一账户的 .model-key 文件中。能读取整份用户目录的进程也能恢复配置。卸载软件不会移除配置和成果。不要将配置目录打包发给其他测试者。

## 桌面验收清单

给测试者一份桌面包即可。推荐在普通用户的真实桌面测试，记录发行版、桌面环境、X11 或 Wayland、缩放比例以及出现问题的步骤。

1. 先用 `rhyaxon gui --self-check` 检查页面，已入网时还会打开并取消成员管理对话框，随后从应用菜单启动窗口。拖动标题栏、最大化、恢复、调整大小，在不同缩放下检查字体、菜单、中文输入和左下角波纹。
2. 用测试灯塔完成入网，校对设备名和能力。关窗重开，核对身份与消息。终端执行 `rhyaxon status`，两端设备 ID 应一致。
3. 从桌面选择含中文和空格的工作目录，生成 Markdown 和 HTML，核对项目归类、预览、关闭返回、另存为、打开方式和文件夹定位。
4. 两台设备互传文件并比对内容。启动任务后从另一入口暂停、补充、恢复或停止。观察拓扑、离线提示和恢复时间。跨设备测试使用独立用户目录，不复制身份。
5. 在测试子网上尝试取消切换、错误码、合法切换、移除离线设备再重连、换灯塔和退出。核对同名设备 ID、共享撤销、重启后的身份和已有文件。
6. 在同灯塔两个子网分别测试公开名片、联系码、二维码导入、私聊、附件和普通委托。核对仅授权的联系人可自动发起普通委托，子网成员保持独立。
7. 四端稀疏连接时，检查每端都能看到间接节点。将发起端、司南、评审分开，验证失败补充、重连、最终答复和本机文件。
8. 报告实际结果。只记录失败步骤所需的日志，隐去密钥和邀请码。没有满足条件的项目标记为未测。

## 源码构建与离线验证

原生 Linux 构建机使用 Go 1.25+、Node.js、npm、Python 3、dpkg-deb、C 编译器、pkg-config 和 libwebkit2gtk-4.1-dev。在仓库根目录执行 `npm ci` 和 `python3 scripts/build-linux.py`，产物位于 `.local/linux/dist`。只打服务器包增加 `--cli-only`。可加 `--arch arm64` 交叉编译终端版。构建脚本按固定 SHA-256 校验 Node 归档，许可证放在 tools/LICENSE。

解压桌面包后，可以在具备 Xvfb 和 D-Bus 的 Linux 上复现不消耗模型额度的测试。将 CLIENT 替换为解压后的 rhyaxon 文件路径。使用临时灯塔、独立临时用户目录和本机模拟模型。

```sh
go build -o .local/linux/lighthouse ./cmd/lighthouse
xvfb-run -a dbus-run-session -- python3 scripts/linux-client-eval.py "$CLIENT" .local/linux/lighthouse --desktop --files
```

在隔离的测试环境中复现评审受阻、补充、部署和离线回传。执行端需要 Python 3 和 GNU timeout。以下测试用回环模型发出工具调用，在临时目录实际执行文件和命令。PREVIOUS 指向 0.8.0-1 终端程序，OLD 指向缺少执行凭据的 0.6.0-1 终端程序。

```sh
python3 scripts/linux-client-eval.py "$CLIENT" .local/linux/lighthouse --delivery
python3 scripts/linux-client-eval.py "$CLIENT" .local/linux/lighthouse --delivery --disconnect
python3 scripts/linux-client-eval.py "$CLIENT" .local/linux/lighthouse --delivery --previous "$PREVIOUS"
python3 scripts/linux-client-eval.py "$CLIENT" .local/linux/lighthouse --delivery --mixed "$OLD"
```
