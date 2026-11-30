# Go 版功能对齐清单

范围：Python `inkbridge.py`（v1.2.0）与 Go `main` 的功能对照。发布基线为
`v1.2.0-r1`；r1 资产已覆盖下载、转换、笔记、GUI、安装与三平台包。main 上
后续补全的 doctor 检查会进入下一 build，尚未重新发布。
状态说明：

- **对齐**：Go 具备同等用户可见行为。
- **有意差异**：行为或实现不同，但由明确需求决定，不降低功能。
- **外部依赖**：Python 与 Go 都调用同一外部工具。

## 入口

| 能力 | Python | Go | 状态 |
| --- | --- | --- | --- |
| 自动选择 GUI/TUI | 无参数时 GUI，失败回退 TUI | 无参数时 GUI；无显示环境时 TUI | 对齐 |
| 强制 GUI | `--gui` | `--gui` | 对齐 |
| 强制 TUI | `--tui` | `--tui` | 对齐 |
| 纯文本菜单 | `--plain` | `--plain` | 对齐 |
| 前台运行 GUI | `--foreground` | `--foreground` | 对齐 |
| 后台启动 GUI | `detach_gui()` | `launchGUI()` + 独立 helper | 对齐 |
| 版本 | `--version` | `--version` | 对齐 |
| 列出书与状态 | `--list` | `--list` | 对齐 |
| 下载 | `--download all/missing/ID/书名` | 同名参数，同一选择语义 | 对齐 |
| 转换推送 | `--convert all/pending/ID/书名` | 同名参数，同一待处理判定 | 对齐 |
| 笔记 | `--notes all/ID/书名` | 同名参数 | 对齐 |
| 上传笔记 | `--upload` | `--upload` | 对齐 |
| 预演 | `--dry-run` | `--dry-run` | 对齐 |
| 环境检查 | `--doctor` | `--doctor`；分区、挂载、缓存、Clippings、Calibre、Node、omni、登录 | 对齐 |
| 检查组件 | `--check-deps` | `--check-deps` | 对齐 |
| 安装组件 | `--install` | `--install` | 对齐 |
| 扫码登录 | `--login` | `--login` | 对齐 |
| 保持挂载 | `--keep-mounted` | `--keep-mounted` | 对齐 |
| 非交互确认 | `--yes` | `--yes`（Go 路径无需确认，参数兼容） | 有意差异 |
| 根目录覆盖 | 无 | `--root` | 增强 |
| 状态目录覆盖 | 环境变量 | `--state-dir` | 增强 |
| 设置路径覆盖 | 无 | `--settings` | 增强 |

## GUI

| 能力 | Go 实现 |
| --- | --- |
| 封面网格、自适应列、滚动 | `container.NewGridWrap` + `VScroll` |
| 搜索书名/作者、清空 | 搜索框，过滤后保留选中项 |
| 详情面板 | 封面、标题、作者、KOReader/Kindle 状态、笔记数 |
| 下载/推送/笔记按钮 | 按钮文案随状态切换；删除、取消、待推送均覆盖 |
| 灰色下载图标语义 | 已排队再次点击移除；执行中确认取消；否则入队 |
| 串行任务队列 | `jobsMu`、`queued`、`workerLoop`，完成后自动刷新 |
| 进度与错误 | 进度条、状态栏、错误对话框 |
| 扫码登录 | 二维码位图、轮询、超时、重试、API 未开启帮助 |
| USB 轮询 | 2 秒轮询，自动挂载/断开切换，挂载失败只提示一次 |
| 同步全部笔记 | 统计书与笔记数，确认后批量入队 |
| 封面缓存 | 状态目录 `covers/` 磁盘缓存 + 内存缓存 |
| 主题 | 深/浅色 InkBridge 主题，持久化选择，跟随系统初始值 |
| 应用图标/窗口标题 | 内嵌 256px 图标，标题含版本 |
| 键盘快捷键 | R 刷新、L 登录、W 下载、K 推送、S 笔记 |
| 原生窗口装饰 | Fyne 原生标题栏，替代 Python 自绘 Windows chrome | 有意差异（体验更好） |
| 启动时组件自动安装 | 改为设置页「自动安装缺失组件」 | 有意差异（避免启动即检查 Python 组件） |
| 登录缓存 | 复用有效登录态；顶部按钮可重新扫码 | 有意差异（避免每次启动强制重登） |

## TUI

| 能力 | Go 实现 |
| --- | --- |
| 双线外框 | `curses_frame` 等价的双线边框 |
| CJK 等宽对齐 | `go-runewidth` + 显示宽度截断/换行 |
| 书目列表与详情 | 上下/PageUp/PageDown/Enter/Esc，详情滚动 |
| 刷新/下载/推送/笔记 | R/W/K/S，S 带 Y/N 确认 |
| 扫码登录 | 二维码、轮询、错误帮助、Esc 返回 |
| 等待 Kindle | 连接 Kindle 提示页，检测到分区后进入 |
| 登录失败重试 | R 重试，错误可滚动 |

## 核心流程

| 流程 | 关键实现 | 验证 |
| --- | --- | --- |
| Kindle 检测/挂载/卸载 | `internal/kindle`，Linux `lsblk` 递归、Windows 盘符、macOS 卷 | `kindle_test.go` |
| Kindle 缓存与书架扫描 | `internal/library.ScanBooks` | `library_test.go` |
| 微信读书签名与请求 | `internal/weread`，MD5、URL-safe query、shard 解码 | `sign_test.go`、`session_test.go` |
| 网络书架 | `FetchShelfBooks`，封面、格式、状态 | `library_test.go` |
| EPUB 构建 | `internal/epub`，章节、图片、CSS、封面、目录、原子输出 | `build_test.go` |
| Calibre 转换 | `internal/convert`，AZW3、暂存、原子复制、state 记录 | `convert_test.go` |
| My Clippings 解析 | `internal/clippings`，分组配对、作者匹配、稳定 key | `clippings_test.go` |
| 笔记导出 | `internal/notes`，Markdown/JSON、ledger | `notes_test.go` |
| 笔记上传 | `internal/omni`，章节匹配、review add、ledger 记账 | `omni_test.go`、`service_test.go` |
| 登录 | `omni.StartLogin` 流式二维码 | `omni_test.go` |
| 状态/台账 | `internal/state` 原子 JSON，格式兼容 Python | `state_test.go` |
| 封面 | `service.Cover`，WeRead 域名白名单 + 磁盘缓存 | 手动/GUI |
| 统一工作流 | `internal/service`，GUI/TUI/CLI 共用 | `service_test.go` |

## 平台与发布

| 能力 | 状态 |
| --- | --- |
| Linux amd64/arm64 deb/rpm/tar | 已发布 |
| Windows amd64/arm64 zip + Inno Setup | 已发布；安装时可选当前用户/全局 |
| macOS arm64/amd64 tar/app.zip/dmg/pkg | 已发布 |
| 安装时清理旧 Python 启动器/程序文件 | Linux deb/rpm postinst、macOS pkg postinstall、Windows setup、curl/irm 安装器 |
| 不再调用/兼容 `kws.*` | 已移除 |
| 版本与 build 号 | `version.txt` + `BUILD_STATE` + tag floor，同 luci-app-causeway 模式 |
| GitHub Release 资产 | `MANIFEST.json`、`SHA256SUMS`、build-info，发布前校验 |
| 已发布资产实装 | release-smoke 安装 deb/setup/pkg 并执行 `--version` |
| 已发布 GUI 启动 | Linux/Windows 已用发布二进制启动；macOS 需桌面机验收 |
| Windows Authenticode / macOS 公证 | 未做；无证书，不影响功能对齐 |

## 外部依赖

Python 与 Go 的转换/上传都依赖：

- Calibre `ebook-convert`：EPUB -> AZW3。
- Node >= 22.13：运行 weread-omni。
- weread-omni：扫码登录、笔记上传。

安装器只删除 InkBridge 自己的旧 Python 文件，不删除这三个外部工具；删除会直接破坏转换/上传功能。
Go 在 `--install` 或 GUI 设置页按需安装，不在每次启动时自动检查。

## 验证命令

```bash
cd go
gofmt -l .
go vet ./...
go test ./...
```

发布后：

```bash
gh workflow run release-smoke.yml -f tag=v1.2.0-r1
```

release-smoke 在三个平台安装已发布包：

- Linux：Xvfb 下启动已发布 `inkbridge-gui`。
- Windows：桌面会话启动已发布 `inkbridge-gui.exe`。
- macOS：安装已发布 `.pkg` 并执行已安装 CLI；GUI 构建由 macOS 上的
  headless Fyne 测试覆盖。

macOS 托管 runner（arm64 与 Intel 均实测）没有可用的 NSGL pixel format，
启动真实窗口会报 `NSGL: Failed to find a suitable pixel format`。这是 runner
图形环境限制，不是应用逻辑差异；Windows 和 Linux 已用已发布二进制完成真实
窗口启动验证。

macOS 人工验收（任意带桌面会话的 Mac）：

```bash
sudo installer -pkg inkbridge_1.2.0-r1_macos_arm64_go.pkg -target /  # Intel 用 amd64
open /Applications/InkBridge.app
```

检查项：封面网格出现、搜索可过滤、详情面板可选中、扫码登录窗口可打开、
关闭窗口后进程退出、`~/Library/Application Support/kindle-weread-sync` 可写。
