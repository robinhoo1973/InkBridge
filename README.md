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
- **KOReader 支持**：EPUB 直接放入微信读书插件缓存，插件/ KOReader 可读。
- **封面书架 GUI**：tkinter 封面网格，多列自适应窗口宽度；点击封面图标下载、删除或同步。
- **Kindle 笔记回写**：解析 `My Clippings.txt`，按原文定位到微信读书章节，写入划线/笔记；支持逐本或全部同步。
- **三种界面**：图形界面、curses TUI、非交互 CLI；SSH 无 X11 时自动使用字符界面。
- **自动依赖检查**：启动器自动安装 Python、Calibre、Node、weread-omni、tkinter、Pillow 等缺失组件。

## 展示

| 浅色 | 深色 |
|---|---|
| ![](docs/images/gui-light.png) | ![](docs/images/gui-dark.png) |

交互式设计稿：`docs/design.html`（浏览器打开，含登录、USB 未连接、删除确认状态）。

## 平台

| 能力 | Linux | Windows 10/11 | macOS |
|---|---|---|---|
| 图形界面 | tkinter | 自带 tkinter | 自带 tkinter |
| 字符界面 | curses | windows-curses | curses |
| Kindle 识别 | `/media/.../Kindle` | 盘符 + 卷标 `Kindle` | `/Volumes/Kindle` |
| 自动挂载/卸载 | mount / umount | 手动安全弹出 | diskutil unmount |
| 依赖安装 | apt | winget + pip | Homebrew + pip |

## 快速开始

### Windows

```bat
:: 1. 下载/解压仓库
:: 2. 双击或运行
kws.cmd
```

首次启动会自动安装缺失的 Python、Calibre、Node、weread-omni、tkinter、Pillow、windows-curses、truststore。

### Linux / macOS

```bash
chmod +x kws.sh
./kws.sh
```

`kws.sh` 会检查 Python >= 3.10，缺失时用 apt / Homebrew 安装，然后补齐组件。

### 手动

```bash
python3 kws.py --check-deps   # 只检查
python3 kws.py --install     # 安装缺失组件
python3 kws.py               # 启动 GUI/TUI
```

## 使用

启动后：

1. 强制重新登录微信读书，终端或 GUI 内显示二维码。
2. 加载微信读书书架；Kindle 未连接时仍可浏览，连接后自动刷新本地状态。
3. 点击封面卡片上的图标：
   - 📖 / ⬇：KoReader 已缓存则确认删除；未缓存则下载。
   - 📕 / ⬆：Kindle 已上架则确认删除 AZW3 和 `.sdr`；未上架则转换推送。
   - 📝 / ☁：同步该书 Kindle 笔记到微信读书。
4. 工具栏：**同步所有笔记**、**刷新**。

### 非交互命令

```bash
kws.py --list
kws.py --download all
kws.py --download 853992
kws.py --convert all
kws.py --notes all
kws.py --notes all --upload
kws.py --doctor
kws.py --login
```

`--gui` / `--tui` 强制界面；SSH + X11 转发可用时自动 GUI，否则字符界面。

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
| Python >= 3.10 | 运行 | Linux: apt / macOS: brew / Windows: winget |
| Calibre (`ebook-convert`) | EPUB → AZW3 | apt / brew / winget |
| Node >= 22.13 | weread-omni 运行时 | 用户级下载，不覆盖系统 Node |
| [weread-omni](https://github.com/teng-lin/weread-omni) | 非官方微信读书登录/写接口 | npm |
| tkinter | GUI | apt `python3-tk` / 官方 Python 自带 |
| Pillow | 封面处理 | apt `python3-pil` / pip |
| windows-curses | Windows TUI | pip |
| truststore | Windows SSL 兼容 | pip |

## 安全与隐私

- **每次 GUI 启动强制重新扫码**；启动时清除 `weread-omni` 本地登录凭证。
- 退出时再次清除登录凭证、临时构建目录，并清屏。
- 不写入微信读书密码；登录二维码由 weread-omni 生成。
- 代码不包含任何账号、Cookie、Token。
- 微信读书接口为**非官方**：可能违反服务条款，存在账号风控风险；上传笔记前会确认。
- 删除 Kindle 文件会同时删除 `.sdr`（阅读进度/笔记），操作前二次确认。

## 已知限制

- Kindle 必须以 USB 大容量存储出现盘符/挂载点；MTP-only 设备无法直接写入。
- 微信读书 PDF 格式暂不下载。
- 远程组装 EPUB 的版式/图片保真度低于官方 App。
- 付费书仅能获取当前账号已授权的内容。
- Windows 企业代理若做 HTTPS 解密，需系统信任企业根证书；脚本自动启用 `--use-system-ca` 与 truststore。
- `weread-omni` 0.1.2 不支持 `review --private` 时，笔记正文跳过上传，仅上传划线。

## 开发

```bash
python3 -m py_compile kws.py
python3 kws.py --version
python3 kws.py --doctor
```

代码为单文件 Python，便于审计和跨平台复制：

- `kws.py`：主程序（GUI/TUI/CLI、微信读书接口、EPUB 组装、转换、笔记同步）
- `kws.sh` / `kws.cmd`：Linux/macOS 与 Windows 启动器
- `docs/design.html`：GUI 交互设计稿

## 许可证

MIT License，见 [LICENSE](LICENSE)。

## 作者

**Robin Hoo**  
GitHub: [@robinhoo1973](https://github.com/robinhoo1973)

---

非官方项目，与腾讯、微信读书、Amazon、Kindle、KOReader、Calibre 无隶属关系。请仅用于个人已授权内容。
