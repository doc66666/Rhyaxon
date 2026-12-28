# 通用 MCP 工具接入

当前版本由执行节点按需加载获准的工具，司南默认只看设备资源与能力，必要时用 `find_nodes` 查用途摘要。大目录的加载器是 `load_mcp_tools`。近期使用记录只保留同一授权范围内的成功工具名，执行时重新核验当前绑定。

[配置 Skill 与模拟探头](unified-runtime.md#p3-适配) · [P3 真机交接](plan/handoff.md#p3-外设接入) · [六服务与渐进加载](mcp-progressive.md) · [工具前缀与会话复用](mcp-session.md) · [原生资料与 MCP 对照](plan-sources.md)

[独立客户端](../internal/extensions/mcp/client.go)使用 [MCP 官方 Go SDK](https://github.com/modelcontextprotocol/go-sdk) 和 [JSON Schema 校验](../internal/extensions/mcp/schema.go)。本次只接工具调用，互测时请求协议版本 `2025-11-25`。外设采样继续走 P3 的 [devices](../internal/extensions/devices) 和 `device.read`。Skill 目录无需 Embedding 服务。

## 本机配置

桌面在左栏选择「能力中心」，手机从「更多」进入。点「MCP → 安装服务」，可安装指定版本的 npm 包、启动本机程序或连接 Streamable HTTP 服务。选择允许调用的工具后再保存。详见[能力中心接入与界面复查](extension-center.md)。

### 启动清单兼容

由设备主人用启动选项 `-extensions` 指定可信清单。以下示例需要把程序和工作目录换成本机实际绝对路径。服务由本机运行，具有该程序实际拥有的机器权限。只使用可信程序与隔离的业务目录，先检查工具副作用。清单不放入项目交付目录。

```json
{
  "mcp": [
    {
      "id": "clock",
      "command": {
        "path": "D:\\tools\\mcp\\Scripts\\python.exe",
        "dir": "D:\\tools\\mcp",
        "args": ["-m", "mcp_server_time", "--local-timezone=Asia/Shanghai"]
      },
      "tools": [
        {
          "name": "get_current_time",
          "alias": "now",
          "description": "按 IANA 时区查询当前日期和时间",
          "capability": "time.convert",
          "delegated": true
        }
      ]
    }
  ]
}
```

- 传输选 `command` 或 `endpoint` 其一。后者为 Streamable HTTP URL，可用 HTTPS 或回环 HTTP。禁止用户信息、查询串和跳转。没有接入 OAuth 或私有认证头。stdio 服务不继承模型密钥。
- 每个工具需要主人明确列出原始名字、短别名和用途。服务 ID 与别名以小写字母开头，长度最多 27，可用小写字母、数字、短横线、下划线。服务 ID 不含连续双下划线。清单合计最多 48 个工具。优先登记用途明确的读取操作。当前没有写操作的逐次复核界面。
- `capability` 可选，填[标准发现词表](../internal/bridge/capability_ids.go)里的能力，例如 `time.convert`、`document.lookup`。标准能力帮助司南和蜂群找到设备。非标准服务仍可通过已选节点和明确授权使用。每个模型请求只包含该主体获准且当时可用的工具定义。工具多时仍有这些定义的 token 开销。
- 本机可信清单可用 `fixed` 绑定路径一类固定参数，例如 `{"repo_path":"D:\\demo\\orders"}`。这些键会从模型参数中移除，调用方提交同名参数会被拒绝。固定参数不代替服务端目录隔离，请在 Git 服务同时使用 `--repository`，不要把密钥写进参数定义、文件内容或工具描述。
- `delegated` 默认关闭。即使开启，仍须在已有的计划或蜂群授权中明确加入 `mcp.clock.now`。该别名映射到本机的模型函数 `mcp__clock__now`。绑定到任务的版本不能跨服务复用。用户明确给工程授权添加的工具也在所属节点运行，工具进程本身由宿主启动，不在工程命令沙箱中。

## 运行行为

- 初始化时分页发现已批准工具。本地模型与委托模型使用实际参数结构。未批准工具、宿主命令、固定参数值和完整参数定义不进入网络能力摘要。模型调用的业务数据仍会发送给节点选用的模型，必要的业务结果会随任务交接。
- 客户端复用会话，监听工具列表变化并定期刷新。断线后重建连接，不自动重放操作。服务端改变定义时暂停该工具，旧授权无法调用不同版本。进程内版本依据清单和工具定义计算，重新启动以届时的可信清单和首次发现结果为准。
- 本机操作使用现有工作台接口，`{"op":"mcp.status"}` 列出在线、暂停、可用和待处理项。对指定 `id` 支持 `mcp.refresh`、`mcp.pause`、`mcp.resume`、`mcp.approve`。最后一项重新发现并接受该服务当时的工具定义，使用前要核对服务方版本。变更后为协作者重新发放授权。配置变更需重启。现有 `skills.reload` 不启动 MCP 进程。
- 限定输入和输出类型。结果优先取结构化内容，其次读取文本。工具错误、参数不符、授权变更和断线会返回不同反馈。不支持任意二进制、资源订阅、远程提示模板或自动执行 Skill 脚本。

## P3 的接入边界

P3 继续管理硬件注册、驱动协议、设备稳定标识、来源、单位、采集时间、忙闲、拔插和硬件授权。现有 `probes`、`registerProbe`、`sampleDevice`、`inspect_device`、`invoke_capability`、`probe.withdraw` 全部保留。普通 MCP 标签不能代替硬件授权或生成物理传感器证据。以后需要复用通用传输时，可以从本机 `Hub.Bind` 获取受限的 `Handle`，在 P3 驱动内做类型验证和授权检查后调用 `Handle.Call`。实际设备读数继续从硬件接口交付，避免把同一外设作为普通工具另行委托。

## 复测入口

启动本机可信服务之前先运行以下回归。它们使用测试进程和模拟设备，无需模型密钥。

```sh
go test -count=1 ./internal/extensions/... ./internal/bridge
go test -tags mesh -count=1 -run 'Test(NamedSkill|SkillIndex|DelegationSkill|ScopedProbe|DeviceMesh|MCPPlanner|MCPSession|MCPProgressive)' ./cmd/rhyax ./internal/rhyax
```

准备好下方三个服务和[扩展服务环境](mcp-progressive.md#如何复测)后，运行 `go test -v -tags mesh -count=1 -run '^TestMCP(RealServers|WideServices|SetupServices|DirectoryWithdrawal)$' ./cmd/rhyax`。检查四项都显示 PASS。未设置 `RHYAX_MCP_TOOLS` 时会跳过外部服务用例。

[外部服务测试](../cmd/rhyax/mcp_services_test.go) 使用隔离目录、合成调度单和两个本地 Git 提交。没有读取个人文档或当前仓库历史。三个第三方实现分别是 `@modelcontextprotocol/server-filesystem@2.5.0`、`mcp-server-git==2026.12.18`、`mcp-server-time==2026.12.18`。需要 Node、Python 3.12 和 Git。测试目录按以下方式准备。

```powershell
$env:RHYAX_MCP_TOOLS = Join-Path (Get-Location) '.local/mcp-tools'
npm.cmd install --prefix $env:RHYAX_MCP_TOOLS --ignore-scripts --no-fund --no-audit @modelcontextprotocol/server-filesystem@2.5.0
uv venv --python 3.12 "$env:RHYAX_MCP_TOOLS/py"
uv pip install --python "$env:RHYAX_MCP_TOOLS/py/Scripts/python.exe" mcp-server-git==2026.12.18 mcp-server-time==2026.12.18
go test -tags mesh -count=1 -run '^TestMCPRealServers$' ./cmd/rhyax
go test -race -count=1 ./internal/extensions/mcp
```

[付费 GPT 联测](../cmd/rhyax/mcp_live_test.go) 另需 `mesh,plantrial` 构建标签、`RHYAX_API_KEY` 和单个试验选择器 `RHYAX_ROUTE_TRIAL`（`mcp-dispatch`、`mcp-window` 或 `mcp-combined`）。不设置则跳过。三种服务均为真实 stdio 进程，Streamable HTTP 使用本地 SDK 测试服务器。

## 四节点 GPT 联测记录

Windows 单机回环，四个独立运行时实例在同一测试进程中通过真实配对和网络传输协作。发起端不挂载服务。档案、费率仓库和时钟各在一台逻辑设备。资费规则只在组合场景放在费率节点的本地 Skill 里。仅开放指定读取工具。用户用自然语言提出业务目标，执行中追加一条业务变更，没有指定工具或调用顺序。计划模式从已配对的网络按能力查找，蜂群只给档案入口。未覆盖异地网络、物理外设或并发写入。

GPT-6.2 Sol，Responses API，high，三个场景先后运行。耗时从提交到任务结束，不含初始化和装载服务。以下为各场景最后一次运行，期间有修订，不能当作同一版本的稳定性统计。

| 场景 | 过程和交付 | 耗时 | 补充回执 | 输入 / 缓存 / 输出 |
| --- | --- | ---: | ---: | ---: |
| 计划 · dispatch-5 | 档案与 Git 并行查询。普通改为加急，BX-731 共 104 套，R7 单价 11 元，另加 57 元，共 1,201 元。时钟未启动任务。通过 | 26.57 秒 | 10 ms | 7486 / 0 / 1686 |
| 蜂群 · window-3 | 档案只读取值班表并找到时钟协作者，调用当前时间工具，时差由模型自行换算。青屿组 WX-52，上海时间 15:15 至 19:30，附柏林开单时间。未请求费率。通过 | 19.97 秒 | 5 ms | 8931 / 5435 / 858 |
| 计划 · combined-3 | 档案先核对数量，时钟换算与 Git 加优惠 Skill 并行。少一箱后为 96 套，原价 1056 元，加急费全免，另减 66 元，暂算 990 元。上海交接为 12 月 19 日 06:45。因版本日期存疑，复核后仍阻塞 | 72.82 秒 | 6 ms | 27814 / 16373 / 4913 |

组合场景实际出现了 `mcp__clock__convert`、`load_skill`、`mcp__history__log` 和档案列举、读取请求。Git 历史共查了三次，档案触发了两次读取，现有逐请求表无法推断两次读取的路径是否相同。模型发现本地仓库按运行日 12 月 24 日生成了提交，但计费日是 12 月 18 日。提交说明没有追溯适用条款。保留本次阻塞结论。之后将测试提交时间固定为 11 月 1 日、11 月 28 日，写明适用区间，并通过真实 Git 服务离线检查返回日期。没有再次付费验证修正后的完整任务。

### 调试记录与口径

- dispatch-1、2 发现业务资料缺少适用范围或执行节点额外索要计费规则。第 3 次测试驱动误把需要选择环节的回复当作更新成功，实际只给出普通费 1,144 元。此后校验任务版本、内容和环节，并在并行时模拟选中目标环节。第 4 次档案节点因缺别处的费率而报阻塞。修订工作范围提示后，第 5 次通过。
- window-1 没有必须读取时钟的业务需求，模型自己换算，另读了无关单据。第 2 次增加开单时刻，模型仍然留空。第 3 次通过。没有要求模型每次换算都调工具。
- combined-1 的合成单据缺少货品、服务级别和计费日。第 2 次在核对单据时越出分工索要费率。后续普通查询返回能核实的部分和缺口，司南负责汇总。保留工程和独立采样各自的规则。第 3 次的版本时间问题见上。
- [逐请求用量](mcp-usage.csv)含所有 11 次尝试。101 次请求中 93 次有用量回报，8 次因插话等中断无回报。已报告输入 97,077，含缓存 35,655（36.7%），输出 24,438。表中 HTTP 0 的零值代表未知，不能据此推算账单。工具列来自模型请求记录，实际工具结果另查后续请求的 `function_call_output`。本次组合场景阻塞时未跑完末尾的工具断言，之后已将断言移到独立清理回调，以便将来在阻塞时也能核对。
