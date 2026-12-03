# InkBridge · 墨桥

**Bridge WeRead and your e-reader.**  
把微信读书的书与笔记接到 Kindle 原生书架，一个命令完成下载、转换、推送与笔记回写。

<p align="center">
  <img src="docs/images/gui-light.png" alt="InkBridge GUI 浅色" width="860">
</p>

<p align="center">
  实际运行截图 · 浅色 / 深色自动跟随系统 · Windows 11 风格标题栏 · 微信读书封面网格
</p>

## 功能

- **微信读书书架直连**：扫码登录，读取账号书架、封面与书籍信息。
- **EPUB 下载**：按微信读书阅读接口获取章节，本地组装 EPUB；支持图片、CSS、TXT 书；内嵌注字转换为可点击脚注。
- **Kindle 原生书架**：EPUB → AZW3，写入 `documents/`，原生阅读器直接可见。
- **主书内嵌笔记**：主书 AZW3 末尾追加只读的《我的笔记 / 书友公开内容》，目录可跳转；我的划线文本能精确匹配时，在正文原句后插入 `[注]` 链接。笔记变化会重建主书，但优先使用缓存的基础 EPUB，不重新下载章节；转换后删除工作用注释 EPUB，保留基础 EPUB 缓存。
- **封面书架 GUI**：Fyne 封面网格、搜索、详情与队列/取消；深色/浅色主题跟随系统。
- **Kindle 笔记回写**：解析 `My Clippings.txt`，按原文定位到微信读书章节，写入划线/笔记；支持逐本或全部同步。
- **微信读书笔记拉取**：把当前账号已有划线、想法、批注缓存到本地，可导出 Markdown/JSON；同时把只读笔记附录注入主书 AZW3，并可生成独立《读书笔记》AZW3。下载书籍时自动拉取该书笔记。
- **书友公开内容**：详情页“书友”分区展示公开书评、热门划线和热门划线下的公开想法；只读、标注作者，独立缓存，不进入上传。
- **我的笔记与书友公开内容分离**：我的笔记使用当前账号的 `bookmarklist` 与 `review/list?mine=1`；书友内容只读公开接口（`bestbookmarks`、`readreviews`、公开书评），上传只允许我的笔记，私密想法保持私有。
- **三种界面**：Fyne GUI、termbox TUI、非交互 CLI；SSH 无 X11 时自动使用字符界面。
- **精简启动**：纯 Go 运行时，启动和转换都不调用 Calibre/Node/weread-omni。

## 展示

| 浅色 | 深色 |
|---|---|
| ![](docs/images/gui-light.png) | ![](docs/images/gui-dark.png) |

### TUI 终端界面

![InkBridge TUI 终端界面示意](docs/images/tui.png)

TUI 终端界面示意（示例书目）。↑↓ 选择、回车查看详情、K 推送 Kindle、S 同步笔记、R 刷新、Q 退出。

交互式设计稿：`docs/design.html`（浏览器打开，含登录、USB 未连接、删除确认状态）。

## 平台

| 能力 | Linux | Windows 10/11 | macOS |
|---|---|---|---|
| 图形界面 | Fyne | Fyne | Fyne |
| 字符界面 | termbox | termbox | termbox |
| Kindle 识别 | `/media/.../Kindle` | 盘符 + 卷标 `Kindle` | `/Volumes/Kindle` |
| 自动挂载/卸载 | mount / umount | 手动安全弹出 | diskutil unmount |
| 依赖安装（显式） | apt / dnf / yum / pacman / zypper / apk | winget | Homebrew |
| 一键安装 | `curl … install.sh \| bash` | `irm … install.ps1 \| iex` | `curl … install.sh \| bash` |

## 快速开始

### 一键安装（推荐）

Linux / macOS：

```bash
curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | bash
```

Windows PowerShell：

```powershell
irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
```

Windows CMD：

```bat
curl.exe -fsSL https://robinhoo1973.github.io/InkBridge/install.cmd -o "%TEMP%\inkbridge-install.cmd" && "%TEMP%\inkbridge-install.cmd"
```

安装脚本托管在 GitHub Pages：<https://robinhoo1973.github.io/InkBridge/>。

当前版本为 Go 二进制（安装包校验 `SHA256SUMS`）：

```bash
curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | bash
```

```powershell
irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
```

指定版本：`INKBRIDGE_TAG=v2.0.0-r1`。安装器自动选择最新 Go release；没有可用 release 资产时回退 Python `main`。
Release 同时提供 Windows amd64/arm64（zip + setup 安装器，可选当前用户或所有用户）、Linux amd64/arm64 的 deb/rpm/tar.gz、macOS arm64/amd64 的 app/dmg/pkg。Go 版可用
`--tui` / `--gui` / `--plain` 选择界面，无参数时优先图形界面。

安装位置与命令：

| 系统 | 程序目录 | 命令 |
|---|---|---|
| Linux / macOS | `~/.local/share/InkBridge`（默认） | `inkbridge` |
| Windows | `%LOCALAPPDATA%\Programs\InkBridge` | `inkbridge` |

Linux/macOS 会把 `~/.local/bin` 加入 PATH；Windows 会把安装目录加入用户 PATH。新开终端后可在任意位置运行。
安装阶段会删除旧版 Python 启动器、`inkbridge.py/.sh/.cmd` 和 `kws.*`；Go 运行时不再安装或调用 Calibre/Node/weread-omni。

### 从仓库直接运行

```bash
cd go
go build -o inkbridge ./cmd/inkbridge
go build -o inkbridge-gui ./cmd/inkbridge-gui
./inkbridge                        # GUI（有显示时）
./inkbridge --tui                  # 终端界面
./inkbridge --plain                # 纯文本菜单
```

Linux 构建 GUI 需要 `libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev`；
Windows 需要 MinGW，macOS 需要 Xcode command line tools。

### 运行时依赖

Go 版为纯 Go 运行时，不调用 Calibre、Node 或 weread-omni。
`inkbridge --check-deps` 只报告这一点；`--install` 保留为兼容参数。

## 使用

启动后：

1. 已有有效登录态时直接进入书架；无登录态或登录失效时才显示二维码。登录态保存在本机，重启不再强制扫码。
2. 顶栏头像：点击可“刷新登录”或“登出”；登出会清除本机凭据，下次启动重新扫码。
3. 加载微信读书书架；Kindle 未连接时仍可浏览，连接后自动刷新本地状态。
4. 双击书目卡片或点击底部“查看详情”，从右侧打开只读详情页：
   - 显示封面、书名/作者、本地状态、微信读书简介、推荐值/出版社/字数，以及我的笔记与书友热门划线/想法/书评。
   - 详情页不含同步、上传、导出、推送、选择或删除控件；打开详情不会自动拉取笔记。详情页显示微信读书阅读进度；写回需在底部“同步进度”显式确认，写入后回读校验，失败不重试。
- 卡片与图标支持浮动提示；阅读进度从 Kindle `.sdr` 映射到微信读书章节/偏移，写回前显示目标位置与云端当前进度。微信读书可能保留更高的历史进度百分比，只更新当前章节位置。
   - `友人`（双人图标）+ 云端数字：点击直达“书友”；仅本地有 AZW3 且与云端不一致时显示红点。
   - `我`（单人图标）+ 云端数字：点击直达“我的”；仅本地有 AZW3 且与云端不一致时显示红点/蓝点。
   - 封面右上角下载图标：无本地 AZW3 时封面变暗并显示，点击下载并推送到 Kindle。
   - 长按封面进入编辑模式：所有封面左右抖动，有本地 AZW3 的封面右上角出现红色删除图标；点击后确认删除 Kindle AZW3、暂存 AZW3 和 `.sdr`；点“完成”或 Esc 退出。
   - 删除后封面立即变暗并显示下载图标，封面红点、友人/我圆点同时清除。
   - 封面红点：本地有 AZW3 且数字不一致或文件过期；点击红点强制重拉笔记并重建 EPUB/AZW3。
5. 工具栏：**笔记同步**、**刷新**、**下载队列**（显示当前书与排队书，可单项取消）、搜索框。详情页用 Esc、遮罩或关闭按钮退出。

### 非交互命令

```bash
inkbridge --list
inkbridge --download all
inkbridge --download 853992
inkbridge --convert all
inkbridge --notes all
inkbridge --notes all --upload
inkbridge --public-notes all
inkbridge --progress all
inkbridge --progress all --yes
inkbridge --book-info 23364890
inkbridge --doctor
inkbridge --login
```

下载、转换或笔记上传失败时命令返回非零，便于脚本判断。

`--gui` / `--tui` 强制界面；SSH + X11 转发可用时自动 GUI，否则字符界面。
GUI 默认转到后台运行，`--foreground` 保持前台并占用终端。

## 工作方式

```text
微信读书账号
   │  扫码登录（原生 go-weread，e-ink 接口）
   ▼
微信读书书架 / 章节接口
   │  本地组装
   ▼
   │
   │  go-azw3（纯 Go KF8 写入）
   ▼
AZW3（含笔记附录）──► Kindle documents/ 原生书架
   ▲
   │  My Clippings.txt + 章节文本定位
Kindle 笔记 ───────► 微信读书划线 / 笔记

微信读书划线 / 批注 ──► 本地笔记缓存 ──► Markdown / JSON
                                   └──► 主书内嵌附录 + 独立《读书笔记》AZW3
```

拉取只读、只新增；不覆盖原书、不删除远端笔记。上传在唯一“笔记同步”确认后执行，只上传本地与云端不同的我的笔记。

## 依赖

| 组件 | 用途 | 来源 |
|---|---|---|
| Go 成品二进制 | 运行 | release/deb/rpm/setup/pkg |
| [go-azw3](https://github.com/robinhoo1973/go-azw3) | EPUB → AZW3/KF8 | Go module，静态链接 |
| [go-weread](https://github.com/robinhoo1973/go-weread) | 扫码登录、笔记/想法读取与上传 | Go module，静态链接 |
| GUI 运行库 | Fyne | deb/rpm 依赖；tar 用户需系统 Mesa/X11/Wayland |

不再需要 Calibre、Node、npm 或 weread-omni。

## 安全与隐私

- 已登录时复用本地登录态；无登录态才显示扫码。登出会删除本机微信读书凭据并写入登出标记，重新扫码成功前不会自动登录。
- 笔记上传前确认；阅读进度写回前显示目标位置并确认；删除 Kindle 文件/阅读进度前确认。
- 不写入微信读书密码；登录二维码由原生 go-weread 生成。
- 代码不包含任何账号、Cookie、Token。
- 下载书内第三方图片时不携带微信读书 Cookie；只有 `weread.qq.com` 使用登录态。
- AZW3/EPUB 复制使用临时文件后原子替换，中断不会留下半截文件。
- 微信读书接口为**非官方**：可能违反服务条款，存在账号风控风险。
  GUI/TUI 上传笔记前会确认；命令行 `--upload` 不会二次确认，建议先加 `--dry-run`。
- 在 GUI 中删除 Kindle 文件会同时删除 `.sdr`（阅读进度/笔记），操作前二次确认。

## 常见问题

### 扫码后提示「微信读书 API 未开启」

程序会捕获这类错误并显示开通指引。手动处理步骤：

1. 打开手机微信读书 App。
2. 进入 **我 → 设置 → 微信读书 Skill**。
3. 点击 **获取 API Key**，确认已生成（`wrk` 开头）。
4. 也可访问 <https://weread.qq.com/r/weread-skills> 查看官方说明。
5. 若仍失败，先退出电脑版微信，再回到本程序重新扫码。

API Key 属于个人凭证，不要发给他人。

## 已知限制

- Kindle 必须以 USB 大容量存储出现盘符/挂载点；MTP-only 设备无法直接写入。
- 微信读书 PDF 格式暂不下载。
- 远程组装 EPUB 的版式/图片保真度低于官方 App。
- 付费书仅能获取当前账号已授权的内容。
- 原生 KF8 输出仍需真实 Kindle 验收封面、目录、图片、划线/笔记。
- 微信读书写接口为非公开接口；接口变更或 `-2041` 人工验证会直接报错，不回落 Node。
- 微信读书阅读进度百分比只增不减，且无公开重置接口；如误写最远进度，只能在微信读书 App 的阅读记录中删除该书后重新同步。

## 开发

```bash
cd go
go test ./...
go vet ./...
go build ./cmd/inkbridge ./cmd/inkbridge-gui
```

目录：

- `go/cmd/inkbridge`：CLI/TUI
- `go/cmd/inkbridge-gui`：Fyne GUI
- `go/internal/`：微信读书、EPUB、转换、笔记、Kindle、GUI/TUI/服务层
- `install.sh` / `install.ps1` / `install.cmd`：一键安装脚本
- `packaging/`：deb/rpm、桌面文件、Inno Setup、macOS pkg 清理脚本
- `.github/workflows/`：CI、release、Pages
- `docs/RELEASE.md`：发布/版本/build 说明

## 许可证

MIT License，见 [LICENSE](LICENSE)。

## 作者

**Robin Hoo**  
GitHub: [@robinhoo1973](https://github.com/robinhoo1973)

---

非官方项目，与腾讯、微信读书、Amazon、Kindle、KOReader 无隶属关系。请仅用于个人已授权内容。
