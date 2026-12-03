# Changelog

## 2.0.0 — 移除 KOReader、封面操作与最短优先同步

- TUI 彻底移除：删除 `internal/tui`、`--tui` 开关、termbox 依赖与相关文档；无图形环境时使用 `--plain` 或 `--list`。

- 独立《读书笔记》AZW3 退役：笔记只保留在主书内嵌附录中；同步/重建时自动删除旧的 `书名 - 读书笔记.azw3`、暂存 `-notes.azw3`、生成 EPUB 与 `.sdr`，避免同一本书出现两个文件、书友想法被当成独立正文。

- 退役旧笔记抽屉，改为右侧滑入的只读书籍详情页：封面、书名/作者、本地状态、微信读书简介、推荐值/元数据、我的笔记与书友公开内容。
- 双击书目卡片或点击底部“查看详情”打开详情页；友人/我的计数图标分别直达“书友/我的”分区；Esc、遮罩和关闭按钮退出。
- 详情页不含同步、上传、导出、推送、选择或删除控件；旧面板的导出/生成笔记书按钮随面板退役。
- 详情页简介通过 `/web/book/info` 单次读取并缓存 7 天；打开详情不会自动拉取笔记；书友内容保持只读。
- 主书 EPUB/AZW3 追加只读《我的笔记 / 书友公开内容》附录，目录可跳转；我的划线与热门书友划线若能在正文中精确匹配，会在原句后插入 `[注]` 链接。笔记变化时重建主书，但优先使用缓存的基础 EPUB，不再重新下载章节。
- 详情页读取并显示微信读书阅读进度；新增 Kindle → 微信读书进度写回：解析 `.sdr` 最近位置，按 AZW3 原文匹配 EPUB 章节与字符偏移，再映射到微信读书章节 UID。写回前显示目标位置与云端当前进度并确认，POST `/web/book/read` 只写一次，写后回读校验，不一致即停止、不重试。微信读书可能保留更高的历史进度百分比，只更新当前章节位置。新增 CLI `--progress`（需 `--yes` 才写）。
- EPUB/AZW3 现在写入真实封面（`cover-image`），并修复微信读书正文中的畸形图片地址（`https:/`、`res.wereawvqq.com` → `res.weread.qq.com`）；生成器版本升至 4，旧缓存会重建一次，Kindle 不再显示通用封面/破图。
- 书本操作移到封面：无本地 AZW3 时封面变暗并显示右上角下载图标；长按封面进入编辑模式，封面抖动并显示红色删除图标，确认后删除 Kindle/暂存 AZW3 与 `.sdr`，立即变灰并清除封面、友人/我圆点。移除计数旁独立的 AZW3 图标。
- 新增原生风格浮动 tooltip：卡片、AZW3、友/我徽标、更新红点悬停显示说明；不抢焦点，详情页打开时隐藏。
- 转换后保留基础 EPUB 缓存，删除工作用注释 EPUB；后续笔记同步只重新注入附录并转换，阅读进度 `.sdr` 不主动删除。
- 新增 CLI `--public-notes` 拉取/查看书友公开内容，`--book-info ID` 实时检查书籍简介；详情页显示本地书友缓存摘要。
- 修复旧审查项：`state/epub` 只认 `*- full.epub`、CLI `--convert` 缺少 EPUB 时先重建、同步队列期间局部刷新、刷新结果 generation 防旧快照覆盖、同名书不再仅按标题猜 Kindle 书架、0 字节 AZW3 校验。
- 本地 AZW3 状态改为由 Catalog 扫描结果缓存；0 字节占位文件不再算已下载，搜索/重绘不再逐本 stat。
- 标题栏显示微信读书账号头像；点击头像可刷新登录或登出。
- 有效登录态启动时直接进入书架，不再每次强制扫码；登出后写入标记，旧凭据不会在下次启动自动登录。
- 书架固定按书名排序，删除 Kindle 文件后不再重排。
- 微信读书扫码页显示“登录中”，不再误显示“已登录”。
- 工具栏仅保留单一“笔记同步”：自动计算需同步书目、方向和顺序，排队执行。
- 详情栏显示本地/云端/书友数量；卡片只显示云端友人/我两个数字。
- 下载书籍到 Kindle 时自动拉取并生成《读书笔记》EPUB/AZW3；删除书籍时一并删除笔记书。
- 2.0.0 移除 KOReader 输出；EPUB 作 AZW3 中转，转换后删除工作用注释副本，保留基础 EPUB 缓存与章节索引供笔记匹配。
- 笔记明确标记“我的”：只读当前账号，上传只写当前账号。
- EPUB 内嵌注字图片转换为可点击脚注链接，保留 alt 中的注释文本；兼容分片中的损坏 class/alt 字节。
- 跳过已转换的注字图标、清理损坏的 CSS 链接和缺失的背景图 URL，避免 Kindle 出现破图。
- 笔记面板新增“书友”页签：拉取公开书评、热门划线及热门划线下的公开想法；显示作者/点赞/划线人数，独立缓存，只读。工具栏“笔记同步”同时拉取我的笔记与书友公开内容。
- 书友内容不进入“我的笔记”、不参与上传、不写入 `weread-notes.*`；《读书笔记》新增独立“书友公开内容”附录并标注来源。
- 我的笔记拉取失败时仍继续拉取书友公开内容；书友页直接显示失败原因，不再只留空白。
- EPUB 写入生成器版本；旧版本缓存的 EPUB/AZW3 标记“有更新”，下载或转换前自动重建，避免继续使用缺少注字脚注的旧文件。
- 卡片只显示云端“友人/我”两个数字；仅本地有 AZW3 时显示圆点：友人数字与本地不一致→红点；我的云端多→红点，本地多→蓝点；文件过期/不一致→封面红点。
- 点击封面红点强制重拉笔记并重建 EPUB/AZW3；同步中心、详情栏、卡片计数在拉取后立即刷新。
- 卡片改为两个计数图标：友人（双人）+云端数、我（单人）+云端数；本地 AZW3 状态移到封面（变暗/下载图标/编辑删除），不再显示本地计数。
- 笔记面板移除拉取/上传按钮，只保留查看、导出和生成笔记书。
- 同步调度按方向分类：仅上传→双向→纯下载；同方向按笔记数少者优先，以减少总完成时间。
- 修复同步时坏 URL（如 `https:/...`）导致 EPUB 构建空指针闪退。
- 启动窗口在主屏幕水平/垂直居中。

- Linux X11 去除原生窗口装饰，绘制 40px 自定义 titlebar：图标/标题、微信读书/Kindle chip、最小化/最大化/关闭、拖动、边缘缩放；Wayland/失败回退原生。
- 书架改为 148px 最小卡宽、8px 间距、末行左对齐；卡片 264px 高，封面/标题/双行动作区留白固定。
- 最大化图标切换为高对比恢复图标；主题切换同步更新。

## 1.3.1 — 书架布局与 Windows 标题栏

- 书架末行不足一列时居中排列，避免右侧固定空白；完整行仍铺满窗口宽度。
- 书名固定为两行、宽度按卡片内容测量并禁止二次换行，卡片高度 248px，动作图标不再被挤出或覆盖。
- Windows 标题栏改为按进程 ID 枚举窗口句柄，稳定应用 DWM 深色 caption、圆角、文字色和边框；主题切换时重新应用。
- 设计稿 `local/design/inkbridge-ui.html` 同步更新卡片尺寸、末行居中与版本号。

## 1.3.0-r1 — 微信读书笔记拉取

- 新增只读笔记拉取：`/web/book/bookmarklist` + `/web/review/list`，缓存划线、想法与批注，不修改原书。
- 新增右侧笔记面板：微信读书 / Kindle / 合并三页，支持选择、导出 Markdown/JSON、上传 Kindle 笔记。
- 新增“拉到 Kindle”：生成独立《书名 - 读书笔记》EPUB，再转 AZW3；原书和 `.sdr` 阅读进度不变。
- 新增“笔记同步中心”：按书查看两边笔记数量，逐本打开面板；拉取与上传方向分开。
- 卡片笔记入口改为打开面板；有云端缓存时显示 `云N` 或 `笔N云M`。
- go-weread 发布 v0.2.0，新增网页只读 `Bookmarks` / `Reviews`。
- 明确边界：只做新增拉取与新增上传；微信读书更新/删除接口未验证，不做镜像删除。

## 1.2.0-r3

- Cover grid columns stretch to fill the window width.
- Card titles are capped at two measured lines so action icons stay inside the card.
- Windows title bar uses DWM dark caption, rounded corners, and matching colors.
- Added Kindle/macOS acceptance checklist and optional signing scripts.

## 1.2.0-r2 — pure-Go runtime

- EPUB → AZW3/KF8 now uses the pure-Go `go-azw3` library; Calibre/`ebook-convert`
  is no longer required.
- WeRead QR login, token refresh, bookmarks, and private thoughts now use the
  pure-Go `go-weread` library; Node and weread-omni are no longer required.
- Existing weread-omni E-Ink credentials are read on migration.
- `--check-deps` reports the pure-Go runtime; `--install` is a no-op.

## 1.2.0-r1 (Go)

- Go GUI 按 Python 版布局复刻：顶栏状态 chip、工具栏、封面网格、底部详情栏、状态栏。
- Go GUI 卡片复刻封面/书名/KOReader/Kindle/笔记/同步元素及点击响应。
- Go GUI 登录改为覆盖式二维码；修复 Linux 扫码成功后界面卡死。
- Go TUI 复刻登录页、等待 Kindle 页、书目/详情页、双线边框和底部快捷键提示。
- Go TUI 恢复登录 -> 等待 Kindle -> 书架顺序。
- 已发布包包含上述 GUI/TUI 修正。

## 1.2.0 — 2026-11-29

- GUI 灰色下载图标支持再次点击移出下载队列；正在下载/转换时再次点击可确认取消。
- 下载与 EPUB 转换支持协作式取消：停止章节下载、终止 ebook-convert 并清理临时文件。
- 微信读书提示「API 未开启」时捕获错误，并在 GUI/TUI/CLI 显示开通微信读书 Skill 的步骤。
- 新增 `install.sh`、`install.ps1`、`install.cmd` 一键安装脚本，并通过 GitHub Pages 发布：
  <https://robinhoo1973.github.io/InkBridge/>。
- README 增加 TUI 终端界面截图。
  - Windows 安装到 `%LOCALAPPDATA%\Programs\InkBridge` 并写入用户 PATH。
  - Linux/macOS 安装到 `~/.local/share/InkBridge`，命令写入 `~/.local/bin`。
  - 两个平台只提供 `inkbridge` 命令。
  - 主程序改为 `inkbridge.py`，启动器改为 `inkbridge.sh` / `inkbridge.cmd`。
  - 删除旧版 `kws.py` / `kws.sh` / `kws.cmd`；安装器升级时会主动清理旧文件和旧命令。
- Linux 系统组件安装自动识别 apt / dnf / yum / pacman / zypper / apk。
- 代码审查修复：笔记按书名+作者分组并按位置配对、EPUB 嵌套目录/样式回退、过期判断避免 vfat 误判、
  AZW3/EPUB 原子写入、第三方图片不携带微信读书 Cookie、weread-omni 健康检查与自动重装、
  GUI 排队任务/USB 轮询恢复、CLI 失败退出码。
- 修复 weread-omni 安装损坏：npm 的 bin 符号链接曾被包装脚本覆盖，导致
  `dist/cli.js` 变成 shell 脚本，登录时报 `SyntaxError: Unexpected string`。
  现在安装时先清理旧包、删除旧符号链接再写包装脚本；启动检查能识别损坏安装并自动重装。

## 1.1.0 — 2026-11-29

- Cover-grid GUI with real WeRead covers and responsive layout.
- Windows 11 / Linux custom title bar; system light/dark palette.
- Per-book App icons: click to download or delete; delete requires confirmation.
- Sync all notes from the toolbar.
- Login QR centered, themed background, forced re-login on each GUI start.
- Automatic dependency check/install on Windows, Linux, macOS.
- Windows taskbar icon and AppUserModelID.
- TLS fixes for corporate proxies (`--use-system-ca`, truststore).
- Linux cover pipeline converts to PNG, no ImageTk dependency.

## 1.0.0

- Initial local release: WeRead EPUB download, AZW3 conversion, Kindle shelf copy,
  My Clippings extraction, WeRead note upload, TUI.
