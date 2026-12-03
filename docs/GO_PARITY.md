# Go 版功能对齐清单

范围：Python `inkbridge.py`（v1.2.0）与 Go `main` 的功能对照。当前 Go 版
使用纯 Go 的 `go-azw3` + `go-weread`，不再安装或调用 Calibre/Node/omni；
`v1.3.0` 增加微信读书笔记拉取与独立笔记书；`v1.3.1` 修正书架末行、书名溢出和 Windows 标题栏；`v2.0.0` 移除 KOReader、加入三图标计数、红/蓝点与最短优先同步队列。
状态说明：

- **对齐**：Go 具备同等用户可见行为。
- **有意差异**：行为或实现不同，但由明确需求决定，不降低功能。
- **外部依赖**：Go 版无外部 CLI 依赖。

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
| 环境检查 | `--doctor` | `--doctor`；分区、挂载、缓存、Clippings、原生登录态 | 对齐 |
| 检查组件 | `--check-deps` | `--check-deps`；报告纯 Go 运行时 | 对齐 |
| 安装组件 | `--install` | `--install` 为兼容 no-op | 有意差异 |
| 扫码登录 | `--login` | `--login` | 对齐 |
| 保持挂载 | `--keep-mounted` | `--keep-mounted` | 对齐 |
| 非交互确认 | `--yes` | `--yes`（Go 路径无需确认，参数兼容） | 有意差异 |
| 根目录覆盖 | 无 | `--root` | 增强 |
| 状态目录覆盖 | 环境变量 | `--state-dir` | 增强 |
| 设置路径覆盖 | 无 | `--settings` | 增强 |

## GUI

| 能力 | Go 实现 |
| --- | --- |
| 顶栏 | 应用图标、标题、微信读书/Kindle 状态 chip；窗口按钮使用原生装饰 |
| 工具栏 | `笔记同步`（自动拉取双方，只上传差异我的笔记）、`刷新`、`搜索:` + 输入框 |
| 封面网格 | 112x150 封面、固定两行书名、两个计数图标（友人+云数、我+云数）；148px 最小卡宽、8px 间距、末行左对齐，卡片 264px 高 |
| 封面状态 | 无本地 AZW3→封面变暗 + 右上角下载图标；有点击下载/推送；删除后立即变灰并清除封面/计数圆点 |
| 图标规则 | 仅本地有 AZW3 时显示状态圆点：友人数字不一致→红点；我的云端多→红点，本地多→蓝点；文件过期/不一致→封面红点 |
| 卡片交互 | 单击选中；双击打开只读详情页；长按进入编辑模式（封面抖动、红色删除图标、完成按钮）；删除需确认；友人/我图标分别直达详情页“书友/我的”；更新红点强制重建 |
| 只读详情页 | 右侧滑入；封面、书名/作者、本地状态、微信读书阅读进度、简介、推荐值/元数据、我的笔记、书友公开内容；Esc/遮罩/关闭按钮退出；无同步/上传/导出/推送/选择/删除控件；卡片/图标有浮动提示 |
| 阅读进度写回 | Kindle `.sdr` 最近位置 → AZW3 原文 → EPUB 章节/偏移 → 微信读书章节 UID；底部“同步进度”显式确认；POST `/web/book/read` 一次写入，回读校验，不一致不重试；CLI `--progress [all/ID/书名]`，加 `--yes` 才写 |
| 详情数据 | 简介与元数据来自 `/web/book/info`，单次读取并缓存 7 天；笔记只读本地缓存，打开详情不触发拉取 |
| 笔记同步中心 | 已随旧笔记抽屉退役；唯一同步入口为工具栏“笔记同步” |
| 笔记书 | 主书 AZW3 内追加只读笔记附录；我的划线精确匹配时在正文插入 `[注]` 链接；同时保留独立《书名 - 读书笔记》EPUB → AZW3。笔记变化重建主书时优先复用缓存的基础 EPUB，不重新下载章节。 |
| 选中状态 | 首本书自动选中；蓝色 2px 边框；底部详情栏同步更新 |
| 详情栏 | `书名 | 作者 | Kindle | 笔记 本地N / 云端M / 书友P | 同步状态` |
| 状态栏 | 左侧状态文本，右侧不定进度/章节进度条 |
| 登录 | 主体覆盖式二维码，不弹独立窗口；扫码成功后自动收起并刷新书架；失败可重试；API 未开启显示开通步骤 |
| USB 轮询 | 2 秒轮询；chip 显示未连接/连接中/已连接/挂载失败；断开自动回本地缓存 |
| 同步全部笔记 | 计算需同步书目、方向（上传/下载/双向）和顺序；上传优先、双向次之、纯下载最后，同方向笔记少者先跑 |
| 封面缓存 | 状态目录 `covers/` 磁盘缓存 + 内存缓存；占位图按在架状态着色 |
| 主题 | 跟随系统初始值，支持 `INKBRIDGE_THEME=dark|light`；Python 无手动切换按钮，Go 同样不显示 |
| 应用图标/窗口标题 | 内嵌 256px 图标，标题含版本 |
| 原生窗口装饰 | Windows 11 DWM 深色 caption/圆角/边框；Linux X11 可去除原生边框并用 40px 自定义 titlebar（最小化/最大化/关闭/拖动/边缘缩放）；失败回退原生；macOS 原生 | 有意差异（系统原生控件） |
| 启动时组件自动安装 | 不再需要；纯 Go 运行时无外部组件 | 对齐 |
| 登录缓存 | 有效凭据启动直接进入书架；无凭据或失效才扫码；顶栏头像可刷新登录或登出 | 有意差异（不再每次强制扫码） |

## TUI

| 能力 | Go 实现 |
| --- | --- |
| 双线外框 | `curses_frame` 等价的双线边框 |
| CJK 等宽对齐 | `go-runewidth` + 显示宽度截断/换行 |
| 登录页 | 应用标题、居中二维码、底部 `微信扫码登录，成功后自动继续   Q 退出`，右侧 `微信读书未登录` |
| 等待 Kindle | 登录后等待页，检测到分区自动继续；Q 退出 |
| 书目列表 | 书名/作者/Kindle/笔记/同步列，首行表头，反色选中 |
| 详情页 | Enter 打开，上下/PageUp/PageDown 滚动，Enter/Esc 返回 |
| 刷新/推送/笔记 | R/K/S；S 带 Y/N 确认 |
| 登录失败 | R 重试，错误文本可滚动，Q 退出 |
| 状态栏 | 左侧操作/提示，右侧 `微信读书已登录 · USB已连接` |

## 核心流程

| 流程 | 关键实现 | 验证 |
| --- | --- | --- |
| Kindle 检测/挂载/卸载 | `internal/kindle`，Linux `lsblk` 递归、Windows 盘符、macOS 卷 | `kindle_test.go` |
| Kindle 缓存与书架扫描 | `internal/library.ScanBooks` | `library_test.go` |
| 微信读书签名与请求 | `internal/weread`，MD5、URL-safe query、shard 解码 | `sign_test.go`、`session_test.go` |
| 网络书架 | `FetchShelfBooks`，封面、格式、状态 | `library_test.go` |
| EPUB 构建 | `internal/epub`，章节、图片、CSS、封面、目录、注字脚注、损坏分片清理、原子输出 | `build_test.go` |
| AZW3 转换 | `internal/convert` + `go-azw3`，纯 Go KF8、暂存、原子复制、state 记录 | `convert_test.go` |
| My Clippings 解析 | `internal/clippings`，分组配对、作者匹配、稳定 key | `clippings_test.go` |
| Kindle 笔记导出 | `internal/notes`，Markdown/JSON、ledger | `notes_test.go` |
| 微信读书笔记拉取 | `internal/weread.Bookmarks/Reviews` + `internal/annotations`，当前账号 `mine=1`、只读缓存、去重、导出；下载书籍时自动拉取 | `weread/notes_test.go`、`annotations_test.go` |
| 书友公开内容 | `internal/weread.BestBookmarks/PublicReviews/ReadReviews` + `annotations.PullPublic`，公开书评/热门划线/公开想法、作者标注、独立缓存、只读、上传白名单外 | `weread/public_notes_test.go`、`annotations/public_test.go` |
| 笔记书 | `internal/epub.BuildNotesBookWithPublic` + `internal/convert`，独立 EPUB/AZW3、书友公开附录 | `notesbook_test.go`、实机待验收 |
| 笔记上传 | `internal/omni` + `go-weread`，章节匹配、原生 addBookmark/review、ledger 记账 | `omni_test.go`、`service_test.go` |
| 登录 | `go-weread.StartLogin` 流式二维码 + 原生 credentials | `go-weread` 测试 |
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

无。Go 版不再调用或安装 Calibre、Node、weread-omni。

- EPUB → AZW3：`go-azw3`（纯 Go KF8 writer）。
- 微信读书登录/笔记/想法：`go-weread`（原生 HTTP 客户端）。
- 两个库独立仓库、独立 tag；InkBridge 通过 `go.mod` 固定版本。
- 微信读书接口仍是非公开接口；接口变更或 `-2041` 人工验证直接报错，不回落外部 CLI。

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
