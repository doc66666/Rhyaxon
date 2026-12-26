# 红米手机 USB 联调

主入口是[潮生原生 Android 应用](android.md)，也可以用[浏览器管理台](mobile.md)。本页的 USB 调试用于安装、现场检查与取证，日常配对和通信无需连接数据线。Inspect 只适用于浏览器管理台。原生 APK 的测试入口见[真机验收](android.md#真机验收)。

## 检查工具与手机授权

在仓库根目录使用 Windows PowerShell 5.1 或 PowerShell 7 执行。首条命令会把官方稳定版平台工具安装到 `.local\android-lab\platform-tools`，重复运行会核对文件。无需管理员权限、完整 Android SDK 或安装 APK。

```powershell
.\scripts\android-lab.ps1 -Action Install
.\scripts\android-lab.ps1 -Action Check
```

已固定 Windows Platform-Tools 37.0.3，ADB 1.0.41。下载地址取自 [Google Android SDK 稳定仓库元数据](https://dl.google.com/android/repository/repository2-3.xml)，压缩包与 ADB 主程序、两个 Windows DLL 均按本次核验过的 SHA-256 检查。版本背景见 [SDK Platform Tools 发布说明](https://developer.android.com/tools/releases/platform-tools)。

在红米开发者选项开启 USB 调试，解锁手机并使用可传数据的 USB 线直连电脑。首次连接时，请在手机端核对本人电脑并允许调试。无需打开无线调试、USB 安装或解锁引导程序。脚本不会替用户修改设置或安装驱动。ADB 的主机授权密钥由官方工具在 Windows 用户的 `.android` 目录管理，勿复制或分发。[Android 官方 USB 调试说明](https://developer.android.com/tools/adb#Enabling)

| Check 显示 | 处理方式 |
| --- | --- |
| 未发现设备 | 换数据线或 USB 接口，检查手机是否开启 USB 调试。若 Windows 未识别，只使用厂商官方支持渠道排查驱动。 |
| unauthorized | 手机解锁后确认 USB 调试授权。 |
| offline | 保持手机解锁，重新插拔后再查。 |
| device | 可以进行下一步。多部手机按各自 Serial 选择，避免公开分享序列号。 |

## 只调试浏览器

请在手机打开 Chrome。可直接在电脑 Chrome 使用 `chrome://inspect/#devices` 的 USB 发现功能。若需单独选一部设备，用下列脚本分配独立回环端口。它通过 USB 连接手机的 Chrome DevTools 服务，只用 `/json/version` 核对版本，不列出页面地址、不自动打开或操作标签页。[Chrome 官方远程调试说明](https://developer.chrome.com/docs/devtools/remote-debugging/#debug-manually-through-android-debug-bridge-adb)

```powershell
$phone = Read-Host '输入 Check 显示的 USB Serial'
.\scripts\android-lab.ps1 -Action Inspect -Serial $phone -Minutes 10
```

在电脑 Chrome 的 `chrome://inspect/#devices` 页面选择 Configure，添加脚本打印的 `127.0.0.1:端口`，只检查本次业务页。**调试权限可触及整个手机浏览器。** 请勿映射到外网、分享端口、导出网络请求或会话凭据。调试期间手机仍须自己访问公网 HTTPS 地址。脚本不做反向转发，不开无线 ADB。

按 Ctrl+C 或等待超时关闭，默认 10 分钟，最长 30 分钟。若窗口异常退出，可在另一窗口明确指定原设备与原端口清理。脚本仅移除匹配的 Chrome 转发，不会清空其他转发或停止整个 ADB 服务。[ADB 官方转发参数](https://android.googlesource.com/platform/packages/modules/adb/+/refs/heads/main/docs/user/adb.1.md)

```powershell
.\scripts\android-lab.ps1 -Action Close -Serial $phone -Port (Read-Host '输入此前显示的端口')
```

## 按需取证

**先完成配对，确认配对码、二维码、密钥、私人消息和通知均不会出现在画面中。** 只在已授权且可公开演示的测试页采集。采集范围是整块屏幕，脚本不会自动脱敏。以下两条命令互相独立，按需选择，每次都需指定设备并显式确认。

```powershell
.\scripts\android-lab.ps1 -Action Screenshot -Serial $phone -ConfirmSafeScreen
.\scripts\android-lab.ps1 -Action Record -Serial $phone -Seconds 8 -ConfirmSafeScreen
```

截图保存为 PNG。录屏限定 1 至 30 秒，默认 8 秒，使用系统的静音 MP4 录制，请保持竖屏或横屏不变。手机不支持当前分辨率时可改用截图。[Android 官方截图与录屏说明](https://developer.android.com/tools/adb#screencap)

文件保存在本机 `.local\android-lab\evidence`，成功后显示 SHA-256。工具会清理本次生成的 `/data/local/tmp` 随机临时文件，意外断线可能导致清理失败，请按实际提示核查。分享前请人工复查画面。联调结束后关闭检查窗口并断开 USB，需要时在手机撤回 USB 调试授权。
