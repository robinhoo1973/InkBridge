# InkBridge · 墨桥

**把微信读书的书，搬进 Kindle。**

亚马逊中国区 Kindle 电子书店停运后，Kindle 不该只剩吃灰。InkBridge 在电脑上把微信读书的书转成 Kindle 原生书籍：不刷机，Kindle 端不装 App；USB 写入或 Send to Kindle 投送，封面、目录、脚注和笔记都能跟着书走。

<p align="center">
  <img src="docs/images/readme-hero.png" alt="InkBridge 书架界面" width="100%">
</p>

<p align="center">
  <sub>封面书架 · 微信读书与 Kindle 状态一屏可见 · 截图中账号头像已替换为通用微信读书图标（未登录时应用也显示同一图标）</sub>
</p>

## 为什么值得一试：Kindle 还能读微信读书

**Kindle 上没有微信读书 App，但 InkBridge 能让它读微信读书的书。**

亚马逊中国区 Kindle 电子书店停运后，很多人的中文书和笔记都留在了微信读书。InkBridge 是电脑端工具：不越狱、不刷机，Kindle 上不用装 App；扫码登录微信读书，用 USB 连上 Kindle（或走 Send to Kindle），在电脑上点封面后，下载、排版、写入都在电脑后台完成。

- **书进的是 Kindle 图书馆**：USB 路径生成 Kindle 原生 KF8 / AZW3；Send to Kindle 投送 EPUB 后由亚马逊入库。封面、目录、插图和脚注都在，不是把网页塞进文件夹。
- **笔记不再困在手机里**：微信读书的划线和笔记会整理成书末附录；Kindle 上新增的划线，可以在确认后写回微信读书。
- **阅读进度也能接着走**：Kindle 进度写回微信读书前，会先显示目标位置和云端进度，确认后才写回。
- **书架状态一眼就懂**：没下载、转换中、有更新、出错，封面角标直接标出来，不用逐本点开猜。
- **电脑后台处理，不卡界面**：下载、转换、投送排队执行，进度和取消都在手边；USB 连接时 Kindle 会进入驱动器模式，走 Send to Kindle 时可以在 Kindle 上继续读别的书。
- **删除、覆盖、上传前先说清楚**：中文提示写清后果，再请你确认。

适合手里有 Kindle、中文书和笔记主要在微信读书，希望两边不要再分居的人。

> **开始前**：一台电脑 + 一根支持数据传输的 USB 线（充电线不行；先确认 Kindle 是 USB-C 还是 Micro-USB，[看接口对照](https://robinhoo1973.github.io/InkBridge/cables.html)）+ 微信扫码登录；Kindle 需进入 USB 驱动器模式。走 Send to Kindle 还需授权 Amazon 账号。PDF 暂不支持，复杂版式和漫画不保证；阅读进度写回会覆盖云端位置且只增不减；非官方接口存在账号风控风险，请只处理你账号内已授权的内容，不要传播或售卖；不破解、不绕过付费或 DRM。

## 界面一览

### 书架与搜索

<p align="center">
  <img src="docs/images/readme-search.png" alt="搜索书架" width="100%">
</p>

按书名或作者即时过滤。封面下方三个数字分别是热门划线（热）、书友想法（友）和我的笔记（我）；数字右上角出现红点，表示云端与本地计数不一致，点一下就能重建。

### 书籍详情

<p align="center">
  <img src="docs/images/readme-detail.png" alt="书籍详情" width="100%">
</p>

封面、作者、微信读书阅读进度、简介、推荐值和书友内容都在右侧展开；顶部只显示当前状态可用的操作：下载、同步、删除或取消。

### 新手引导

<p align="center">
  <img src="docs/images/readme-guide.png" alt="使用引导" width="100%">
</p>

第一次打开会自动开始 13 步引导：对应元素会自己闪烁、放大，旁边的说明卡解释每个图标和状态。可以随时跳过，也可以从工具栏的「使用引导」重播。

### 系统托盘

关闭主窗口后，InkBridge 会留在系统托盘继续下载、转换、USB 轮询和同步；点击托盘图标可重新打开窗口。右键菜单：

| 菜单项 | 作用 |
| --- | --- |
| 显示窗口 | 把主窗口恢复到前台 |
| 使用引导 | 随时重播 13 步新手引导 |
| 应用设置 → 切换主题 | 深色 / 浅色主题即时切换 |
| 应用设置 → 连接提示音 | 开关设备连接提示音 |
| 应用设置 → 开机自启动 | 登录系统时自动启动 InkBridge |
| 应用设置 → Kindle 云端 | 管理 Amazon 授权、发送设备和云端投送 |
| 应用设置 → 状态目录 | 打开本地缓存、笔记和账本所在目录 |
| 关于应用 | 查看版本、构建号和运行平台 |
| 退出应用 | 结束后台任务并退出 |

### 角标图例

<p align="center">
  <img src="docs/images/readme-badges.png" alt="封面角标图例" width="640">
</p>

右上角负责下载状态：`↓` 未下载、红色 `×` 下载中（点击取消）、蓝点有更新、橙点同步中、红点同步部分失败。右下角云朵表示云端投送，USB 图标表示线缆传输。

### 敏感操作有确认

<p align="center">
  <img src="docs/images/readme-confirm.png" alt="删除确认" width="640">
</p>

删除会同时移除 Kindle 上的 AZW3、本地副本、`.sdr` 阅读进度和之前生成的“读书笔记”书文件；不会删除微信读书云端的划线、笔记和阅读进度，也不会清除应用内的笔记记录。确认框会写清楚范围，默认不替你做决定。

## USB 连接：数据线，不是充电线

<p align="center">
  <img src="docs/images/kindle-usb-mode-zh.png" alt="Kindle 屏幕显示 USB 驱动器模式（中文）" width="300">
  <img src="docs/images/kindle-usb-mode-en.png" alt="Kindle 屏幕显示 USB Drive Mode（英文）" width="300">
</p>

<p align="center"><sub>Kindle 屏幕出现“USB 驱动器模式 / USB Drive Mode”，才说明数据线已被电脑识别为磁盘（仅保留屏幕区域）</sub></p>

**这是最容易卡住的一步：普通充电线只能供电，电脑不会出现 Kindle 磁盘，应用也无法写入。** 必须使用支持数据传输的 USB 线——Kindle 原装线，或明确标注“数据/传输”的线。只充电的线、部分廉价线、纯充电集线器都不行。

Kindle 上只有两种充电口：椭圆的是 USB-C，梯形的是 Micro-USB；USB-A 是电脑那头的长方形口。拿不准接口或线材，先看 [Kindle 数据线识别与选购](https://robinhoo1973.github.io/InkBridge/cables.html)：按机型和接口对照，先认口，再选支持数据传输的线。

连接后按顺序确认：

1. 解锁 Kindle；屏幕上出现上图的 **“USB 驱动器模式 / USB Drive Mode”** 提示。
2. 电脑文件管理器出现 Kindle 磁盘；没有磁盘就换线或换 USB 口，不要继续。
3. 应用标题栏的 Kindle 图标变为 **绿色 ✓**；点开可见容量、微信读书文档和其他文档数量，才表示进入了 USB 读写模式。

<p align="center">
  <img src="docs/images/readme-usb.png" alt="应用内 Kindle USB 设备概况" width="560">
</p>

<p align="center"><sub>应用侧确认：能看到 3.1 GB 总容量、微信读书同步文档和其他文档数量，说明电脑已经能读写 Kindle，而不是仅仅在充电</sub></p>

## 第一次使用

1. **连上 Kindle**：用**支持数据传输的 USB 线**连接，确认 Kindle 屏幕进入 USB 驱动器模式、电脑出现 Kindle 磁盘（充电线不行，详见上一节）。
2. **扫码登录**：首次启动弹出微信读书二维码，手机扫码即可；登录态保存在本机，之后启动不用重复扫码。
3. **点封面下载**：封面右上角有 `↓` 的书点一下，下载转换完成后会自动写入 Kindle；底部「下载队列」可以看进度或取消。

> 建议先点右上角的「使用引导」走一遍，13 个步骤会把封面、书名、计数、进度条、角标、连接面板、刷新、托盘菜单和右下角操作都指给你看。

## 功能清单

- 微信读书书架直连，封面网格、搜索、详情、队列与取消。
- EPUB 下载与本地组装，支持图片、CSS、TXT；内嵌注释转成可点击脚注。
- 纯 Go EPUB → AZW3（KF8），写入 Kindle `documents/`，原生阅读器可见。
- 主书末尾追加只读的《我的笔记 / 书友公开内容》，目录可跳转；正文原句可插入 `[注]` 链接。
- Kindle `My Clippings.txt` 解析，按原文定位回微信读书章节，写回划线/笔记。
- 阅读进度双向同步：写回前显示目标位置与云端当前进度，明确确认后执行。
- 我的笔记与书友公开内容严格分离：只上传自己的笔记，私密想法不上传。
- 系统托盘常驻、关闭窗口继续后台任务；支持开机自启动、深色/浅色主题、浮动提示和可缩放窗口。
- 笔记缓存或状态目录不可写、Kindle 卷只读时给出明确告警，不把失败伪装成 0 条笔记。
- 纯 Go 实现，单个图形界面。

## 安装

### 一键安装（推荐）

Linux / macOS：

```bash
curl -fsSL https://robinhoo1973.github.io/InkBridge/install.sh | bash
```

Windows PowerShell：

```powershell
irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
```

安装脚本与说明页：<https://robinhoo1973.github.io/InkBridge/>

安装后运行 `inkbridge`。Release 提供 Windows amd64/arm64、Linux amd64/arm64（deb/rpm/tar.gz）和 macOS arm64/amd64（app/dmg/pkg）。可用 `INKBRIDGE_TAG` 指定版本。

### 从源码运行

```bash
cd go
go build -o inkbridge ./cmd/inkbridge
./inkbridge
```

Linux 构建需要 `libgl1-mesa-dev xorg-dev libwayland-dev libxkbcommon-dev`；Windows 需要 MinGW；macOS 需要 Xcode command line tools。

## 隐私与安全

- 登录二维码由本机生成，不写入微信读书密码；你的账号、Cookie 与登录 Token 只保存在本机。
- 笔记上传、阅读进度写回、覆盖云端副本、删除 Kindle 文件都会二次确认。
- 下载书内第三方图片时不携带微信读书 Cookie；只有 `weread.qq.com` 使用登录态。
- EPUB/AZW3 复制使用临时文件原子替换，中断不会留下半截文件。
- 微信读书接口为非官方接口，可能违反服务条款并存在账号风控风险；请仅用于个人已授权内容。
- Kindle 必须以 USB 大容量存储方式出现；MTP-only 设备无法直接写入。
- 微信读书 PDF 暂不支持下载；远程组装的版式保真度低于官方 App。
- 微信读书阅读进度百分比只增不减，且无公开重置接口；误写最远进度后，只能在微信读书 App 的阅读记录中删除该书后重新同步。

## 支持开发

如果 InkBridge 帮你省了时间，可以自愿支持持续维护，金额随意，不影响功能使用：

- 爱发电：<https://ifdian.net/a/InkBridge>
- 微信赞赏码：

<p align="left">
  <img src="docs/images/reward-wechat-qr.png" alt="微信赞赏码" width="160">
</p>

## 文档

- [完整使用指南](https://robinhoo1973.github.io/InkBridge/guide.html)：安装、连接 Kindle、登录、下载、笔记与进度、云端投送和常见问题。
- [首次使用引导](docs/ONBOARDING.md)：13 步引导的交互、动效、触发与测试。

## 许可证

MIT License，见 [LICENSE](LICENSE)。

---

非官方项目，与腾讯、微信读书、Amazon、Kindle 无隶属关系。<br>
作者：Robin Hoo · [@robinhoo1973](https://github.com/robinhoo1973)
