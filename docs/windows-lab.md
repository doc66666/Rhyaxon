# Windows x64 内部联调

## 管理员打包

在仓库根目录执行。需要已安装项目依赖的 Node.js、Go 和 Windows PowerShell。请提前把**客户端灯塔准入文件**放在 `.local\tonight-server\lighthouse.json`，切勿复制灯塔服务端身份目录。

```powershell
npm run build:clients -- windows-amd64
powershell.exe -NoProfile -File .\scripts\package-windows-lab.ps1
```

脚本读取 `.local\clients\windows-amd64\rhyaxon.exe`，生成 `.local\tonight\Rhyaxon-Windows-x64.zip` 并显示 SHA-256。可用 `-Binary`、`-Lighthouse`、`-Output` 指定其他路径。打包只写入客户端、启动脚本、内部说明和灯塔的三个准入字段，不收集本机的用户身份、模型密钥、SSH 配置、已安装扩展或历史文件。

**压缩包含私有灯塔准入凭据，仅限授权人员。** 用可信渠道逐台分发，另行核对文件摘要。请勿公开上传 ZIP、解压目录或灯塔文件。灯塔准入只让设备找到通信路径。新设备仍须在工作台完成配对，远端查看与控制需要另行授权。

## 每台笔记本

1. 把整个 ZIP 解压到本人可访问的本地目录，普通用户双击 `Start.cmd`。脚本不会申请管理员权限或改动防火墙。
2. 回车先测网络。此方式不使用任何模型密钥，不能执行模型任务。若需执行任务，按 Ctrl+C 停止后重新打开，选 2 或 3，根据提示填 DeepSeek 或 OpenAI 的模型与密钥。密钥为隐藏输入，启动器不保存到配置文件。模型调用可能产生费用。
3. 已有兼容提供方配置时可选 4，使用当前进程的 `RHYAX_BASE_URL`、`RHYAX_MODEL` 和可选 `RHYAX_API_KEY`。确认地址可信。只在该模式读取自定义模型环境。可从解压目录运行 `powershell.exe -NoProfile -File .\Start.ps1 -Mode Environment -Port 47831`。可选模式有 `Network`、`DeepSeek`、`OpenAI` 和 `Environment`。
4. 看到客户端启动成功后打开 [本机工作台](http://127.0.0.1:47831/)。四台电脑属于同一用户时，第一台创建子网，其他电脑分别通过已加入的设备生成自有设备邀请并完成确认。若服务器已经创建这个子网，可直接使用服务器邀请。不同用户应保留各自身份并按工作台指引配对。
5. 默认网络参数为 `-node auto -mesh-udp 0.0.0.0:0 -mesh-lighthouse <包内灯塔文件>`。混合网络下保证客户端可以出站访问灯塔。若无法直连，查看工作台的实际连接状态。各电脑默认管理端口 47831 仅在本机访问。
6. 运行期间请保留窗口和解压目录。退出用 Ctrl+C。升级时先退出，再解压新包启动。客户端固定位置为 `%LOCALAPPDATA%\Rhyaxon\Tonight\Bin\rhyaxon.exe`。同目录上一级的 `state.json`、`state.json.network`、`state.json.extensions` 和 `Workspace` 会复用。此联调配置与普通安装版本隔离。不要复制数据目录给其他电脑。

## 仅组织者访问 Linux 管理端

在已配置 SSH 别名 `rhyaxon-gateway`（可用环境变量 `RHYAX_LAB_SSH` 指定已有别名） 的本机双击 [owner-console.cmd](../scripts/owner-console.cmd)。先确认主机身份，待连接成功后访问 [服务器管理台](http://127.0.0.1:47931/) 或 [手机授权页](http://127.0.0.1:47931/mobile)。该脚本仅把本机回环 47931 转发到服务器回环 47931，不会打进联调包。SSH 只用于本人管理，笔记本间通信仍经 P2P。手机走独立 HTTPS，参见 [手机管理](mobile.md)。
