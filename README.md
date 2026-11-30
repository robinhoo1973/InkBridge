# InkBridge · 墨桥

**Bridge WeRead and your e-reader.**  
把微信读书的书与笔记接到 Kindle 原生书架和 KOReader，一个命令完成下载、转换、推送与笔记回写。

<p align="center">
  <img src="docs/images/gui-light.png" alt="InkBridge GUI 浅色" width="860">
</p>

<p align="center">
  实际运行截图 · 浅色 / 深色自动跟随系统 · Windows 11 风格标题栏 · 微信读书封面网格
</p>

## 功能

- **微信读书书架直连**：扫码登录，读取账号书架、封面与书籍信息。
- **EPUB 下载**：按微信读书阅读接口获取章节，本地组装 EPUB；支持图片、CSS、TXT 书。
- **Kindle 原生书架**：EPUB → AZW3，写入 `documents/`，原生阅读器直接可见。
- **KOReader 支持**：EPUB 直接放入微信读书插件缓存，插件 / KOReader 可读。
- **封面书架 GUI**：tkinter 封面网格，多列自适应窗口宽度；点击封面图标下载、删除或同步。
- **Kindle 笔记回写**：解析 `My Clippings.txt`，按原文定位到微信读书章节，写入划线/笔记；支持逐本或全部同步。
- **三种界面**：图形界面、curses TUI、非交互 CLI；SSH 无 X11 时自动使用字符界面。
- **自动依赖检查**：启动器检查依赖，并按平台安装可自动处理的组件（Python、Calibre、Node、weread-omni、Pillow 等）。

## 展示

| 浅色 | 深色 |
|---|---|
| ![](docs/images/gui-light.png) | ![](docs/images/gui-dark.png) |

### TUI 终端界面

![InkBridge TUI 终端界面示意](docs/images/tui.png)

TUI 终端界面示意（示例书目）。↑↓ 选择、回车查看详情、W 推送 KoReader、K 推送 Kindle、S 同步笔记、R 刷新、Q 退出。

交互式设计稿：`docs/design.html`（浏览器打开，含登录、USB 未连接、删除确认状态）。

## 平台

| 能力 | Linux | Windows 10/11 | macOS |
|---|---|---|---|
| 图形界面 | tkinter | 自带 tkinter | 自带 tkinter |
| 字符界面 | curses | windows-curses | curses |
| Kindle 识别 | `/media/.../Kindle` | 盘符 + 卷标 `Kindle` | `/Volumes/Kindle` |
| 自动挂载/卸载 | mount / umount | 手动安全弹出 | diskutil unmount |
| 依赖安装 | apt / dnf / yum / pacman / zypper / apk | winget + pip | Homebrew + pip |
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

Go 二进制版（release 发布后；安装包内含 `MANIFEST.json` 与 `SHA256SUMS` 校验）：

```bash
curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | INKBRIDGE_RUNTIME=go bash
```

```powershell
$env:INKBRIDGE_RUNTIME="go"; irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
```

指定版本：`INKBRIDGE_TAG=v1.2.0-r1`。安装器会自动选择最新 Go release；没有可用 release 资产时回退 Python `main`。
Release 同时提供 Windows amd64/arm64（zip + setup 安装器，可选当前用户或所有用户）、Linux amd64/arm64 的 deb/rpm/tar.gz、macOS arm64/amd64 的 app/dmg/pkg。Go 版可用
`--tui` / `--gui` / `--plain` 选择界面，无参数时优先图形界面。

安装位置与命令：

| 系统 | 程序目录 | 命令 |
|---|---|---|
| Linux / macOS | `~/.local/share/InkBridge`（默认） | `inkbridge` |
| Windows | `%LOCALAPPDATA%\Programs\InkBridge` | `inkbridge` |

Linux/macOS 会把 `~/.local/bin` 加入 PATH；Windows 会把安装目录加入用户 PATH。新开终端后可在任意位置运行。
安装器会删除旧版 `kws.*` 文件和命令，只保留 `inkbridge`。

### 从仓库直接运行

Windows：

```bat
:: 1. 下载/解压仓库
:: 2. 双击或运行
inkbridge.cmd
```

Linux / macOS：

```bash
chmod +x inkbridge.sh
./inkbridge.sh
```

主启动器为 `inkbridge.sh` / `inkbridge.cmd`，主程序为 `inkbridge.py`。

启动器会检查依赖并自动安装当前平台可处理的组件：Python、Calibre、Node、weread-omni、Pillow 等。
Linux 自动选择 apt / dnf / yum / pacman / zypper / apk，并尝试安装 tkinter；
Windows 额外安装 windows-curses 与 truststore；macOS 缺 tkinter 时需 `brew install python-tk`。

### 手动

```bash
python3 inkbridge.py --check-deps   # 只检查
python3 inkbridge.py --install     # 安装缺失组件
python3 inkbridge.py               # 启动 GUI/TUI
```

Windows 将 `python3` 换成 `python`。

## 使用

启动后：

1. 强制重新登录微信读书，终端或 GUI 内显示二维码。
2. 加载微信读书书架；Kindle 未连接时仍可浏览，连接后自动刷新本地状态。
3. 点击封面卡片上的图标：
   - 书本图标（KoReader）：蓝色表示已缓存，灰色表示未下载；点击已缓存确认删除，未缓存则下载。
   - `K` 图标（Kindle）：橙色表示已在原生书架，灰色表示未上架；点击已上架确认删除 AZW3 和 `.sdr`，未上架则转换推送。
   - 📝N / 同步状态：同步该书 Kindle 笔记到微信读书。
   - 灰色图标：点击加入下载队列；再次点击已排队的书目会移出队列；正在下载或转换时再次点击会先确认再取消。
4. 工具栏：**同步所有笔记**、**刷新**、搜索框。

### 非交互命令

```bash
inkbridge --list
inkbridge --download all
inkbridge --download 853992
inkbridge --convert all
inkbridge --notes all
inkbridge --notes all --upload
inkbridge --doctor
inkbridge --login
```

未安装时用 `python3 inkbridge.py <参数>`；Windows 用 `python inkbridge.py <参数>`。
下载、转换或笔记上传失败时命令返回非零，便于脚本判断。

`--gui` / `--tui` 强制界面；SSH + X11 转发可用时自动 GUI，否则字符界面。
GUI 默认转到后台运行，`--foreground` 保持前台并占用终端。

## 工作方式

```text
微信读书账号
   │  扫码登录（weread-omni，e-ink 接口）
   ▼
微信读书书架 / 章节接口
   │  本地组装
   ▼
EPUB ──────────────► KOReader 微信读书插件缓存
   │
   │  Calibre ebook-convert
   ▼
AZW3 ──────────────► Kindle documents/ 原生书架
   ▲
   │  My Clippings.txt + 章节文本定位
Kindle 笔记 ───────► 微信读书划线 / 笔记
```

## 依赖

| 组件 | 用途 | 自动安装 |
|---|---|---|
| Python >= 3.10 | 运行 | Linux: apt / dnf / yum / pacman / zypper / apk；macOS: brew；Windows: winget |
| Calibre (`ebook-convert`) | EPUB → AZW3 | Linux 包管理器 / brew / winget |
| Node >= 22.13 | weread-omni 运行时 | 用户级下载，不覆盖系统 Node |
| [weread-omni](https://github.com/teng-lin/weread-omni) | 非官方微信读书登录/写接口 | npm（运行检查失败时自动重装） |
| tkinter | GUI | Linux 包管理器；Windows 官方 Python 自带；macOS 需 `brew install python-tk` |
| Pillow | 封面处理 | Linux 包管理器 / pip |
| windows-curses | Windows TUI | pip |
| truststore | Windows SSL 兼容 | pip |

## 安全与隐私

- **每次 GUI/TUI 启动强制重新扫码**；启动时清除 `weread-omni` 本地登录凭证。
- GUI/TUI 退出时再次清除登录凭证和临时构建目录；TUI 退出时额外清屏。
- 不写入微信读书密码；登录二维码由 weread-omni 生成。
- 代码不包含任何账号、Cookie、Token。
- 下载书内第三方图片时不携带微信读书 Cookie；只有 `weread.qq.com` 使用登录态。
- AZW3/EPUB 复制使用临时文件后原子替换，中断不会留下半截文件。
- 微信读书接口为**非官方**：可能违反服务条款，存在账号风控风险。
  GUI/TUI 上传笔记前会确认；命令行 `--upload` 不会二次确认，建议先加 `--dry-run`。
- 在 GUI 中删除 Kindle 文件会同时删除 `.sdr`（阅读进度/笔记），操作前二次确认。

## 常见问题

### 登录报 `SyntaxError: Unexpected string`

旧安装器可能损坏了 `weread-omni` 的 `dist/cli.js`。启动检查、`--login` 和上传前都会检测
`weread-omni --version` 是否可运行，失败时自动重装。也可手动执行：

```bash
inkbridge --install --yes
```

安装器会删除损坏的旧包和 npm 符号链接，重装后校验 `--version`。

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
- Windows 企业代理若做 HTTPS 解密，需系统信任企业根证书；脚本自动启用 `--use-system-ca` 与 truststore。
- 当前 `weread-omni` 0.1.2 的 `review add` 没有 `--private`；想法正文会跳过上传，只上传划线。

## 开发

```bash
python3 -m py_compile inkbridge.py
python3 inkbridge.py --version
python3 inkbridge.py --doctor
```

主程序为单文件 Python，便于审计和跨平台复制：

- `inkbridge.py`：主程序（GUI/TUI/CLI、微信读书接口、EPUB 组装、转换、笔记同步）
- `inkbridge.sh` / `inkbridge.cmd`：Linux/macOS 与 Windows 启动器（检查并安装 Python/组件）
- `install.sh` / `install.ps1` / `install.cmd`：一键安装脚本
- `site/index.html`：GitHub Pages 安装入口
- `.github/workflows/`：CI 与 Pages 部署
- `docs/design.html`：GUI 交互设计稿

## 许可证

MIT License，见 [LICENSE](LICENSE)。

## 作者

**Robin Hoo**  
GitHub: [@robinhoo1973](https://github.com/robinhoo1973)

---

非官方项目，与腾讯、微信读书、Amazon、Kindle、KOReader、Calibre 无隶属关系。请仅用于个人已授权内容。
