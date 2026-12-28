# Windows x64 便携开发工具

将 `Tools-Windows-x64.zip` 解压到包含 `Start.ps1` 的客户端目录。保留整棵 `Tools` 目录。目录内有 `node/node.exe`、`node/npm.cmd`、`node/node_modules/npm` 和 `git/cmd/git.exe`。无需运行安装器、修改系统 PATH 或执行 Node 目录内的 `install_tools.bat`。请在本地短路径解压，避免旧版解压工具遇到过长的 npm 依赖路径。

Git 用于启动时打开上下文仓库，以及后续保存和读取历史。今晚的工程模式需要可运行 `--permission` 和 `--test-isolation=none` 的 Node.js。若本机 Node 过旧，请让客户端启动进程使用包内的 Node。安装 npm 来源的 MCP 服务还会使用该 Node 旁的 npm CLI。包内没有额外的第三方 MCP 服务或 Go、Python 开发环境。

## 校验与重建

本次发放的工具包共 97,556,119 字节，SHA256 为 `e72ab46b310371ffee0a18cab613e71897697823aed6ad70425527cf8e579c0d`。在下载目录可用下列命令核对后再解压。

```powershell
Get-FileHash -Algorithm SHA256 -LiteralPath .\Tools-Windows-x64.zip
```

重建时在代码仓库根目录执行 `pwsh -NoProfile -File .\scripts\night-tools.ps1`。脚本使用官方 ZIP，缓存到 `.local/night-tools`，分别核对固定摘要后才生成 `.local/tonight/Tools-Windows-x64.zip`。已有缓存时可加 `-Offline`。下载失败、文件缺失或摘要不符会报错，本轮不会发布新包。请保留报错，核对原始地址和摘要。不同压缩实现生成的外层包摘要可能不同，每次发放以本次构建打印的摘要为准。

| 官方原包 | 发布方校验信息 | 原包 SHA256 |
|---|---|---|
| [Node.js 24.24.0 x64](https://nodejs.org/dist/v24.24.0/node-v24.24.0-win-x64.zip) | [Node.js 文件摘要](https://nodejs.org/dist/v24.24.0/SHASUMS256.txt) | `97cde0e6f2bfc44422cdb37ea507ca06f257b8bd70852ee532d44684e46561fc` |
| [MinGit 2.56.1.2 x64](https://github.com/git-for-windows/git/releases/download/v2.56.1.windows.2/MinGit-2.56.1.2-64-bit.zip) | [Git for Windows 发布页](https://github.com/git-for-windows/git/releases/tag/v2.56.1.windows.2) | `e9a9cad9be796c049d2bf709aadb728d85615011675b8e0c67548bda66f30d28` |

保留原版 `Tools/node/LICENSE`、`Tools/git/LICENSE.txt` 及两者随附组件的许可文件。来源和上游代码链接在 `Tools/SOURCES.txt`。本次两个官方包均下载成功，2,327 个原始文件与外层包逐字节比对一致。

## 已验证范围

本机以临时用户数据目录和测试进程独立的 PATH 验证，PATH 只含解压后的工具目录及 Windows 系统目录。Node.js 24.24.0、npm 11.21.3 和 Git 2.56.1.windows.2 均可运行。上下文池的 7 项 Go 测试通过。工程文件用例 `TestProjectFiles` 在 Windows AppContainer 中完成 Node 单元测试、子进程权限限制和语法检查。本轮未在其他型号的笔记本上验证。
