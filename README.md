<p align="center">
  <img src="assets/logo.png" width="128" height="128" alt="MsgArk 信舟 Logo" />
</p>

<h1 align="center">MsgArk · 信舟</h1>

<p align="center">
  <strong>消息守护与数据方舟</strong> — 现代原生 Windows 桌面端消息防撤回、微信多开与聊天数据管理工具
</p>

<p align="center">
  <a href="https://github.com/daydaysmile-ai/MsgArk/releases/latest">
    <img src="https://img.shields.io/github/v/release/daydaysmile-ai/MsgArk?style=flat-square&color=07C160&label=Release" alt="Latest Release" />
  </a>
  <a href="https://github.com/daydaysmile-ai/MsgArk/actions/workflows/ci.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/daydaysmile-ai/MsgArk/ci.yml?branch=main&style=flat-square&label=CI" alt="CI Status" />
  </a>
  <a href="https://github.com/daydaysmile-ai/MsgArk/actions/workflows/release.yml">
    <img src="https://img.shields.io/github/actions/workflow/status/daydaysmile-ai/MsgArk/release.yml?style=flat-square&label=Release%20Build" alt="Release Build Status" />
  </a>
  <img src="https://img.shields.io/badge/platform-Windows%2010%2F11-0078D6.svg?style=flat-square" alt="Windows" />
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8.svg?style=flat-square" alt="Go" />
  <img src="https://img.shields.io/badge/ui-Viva%20GPU-08A879.svg?style=flat-square" alt="Viva" />
  <img src="https://img.shields.io/badge/license-GPL--3.0-blue.svg?style=flat-square" alt="GPL-3.0" />
</p>

<p align="center">
  <a href="#产品简介">产品简介</a> •
  <a href="#界面预览">界面预览</a> •
  <a href="#核心功能">核心功能</a> •
  <a href="#快速上手">快速上手</a> •
  <a href="#安全与隐私">安全与隐私</a> •
  <a href="#本地构建">本地构建</a>
</p>

---

## 产品简介

**MsgArk（信舟）** 是一款专为 Windows 桌面端打造的**纯 Go + Viva 原生 GPU 渲染**工具箱，将日常使用微信、QQ、TIM 时最常遇到的四大痛点整合进一个轻量、干净、零依赖的桌面客户端中：

1. **消息怕撤回**：支持微信 4.x / 3.x、QQNT、QQ 旧版与 TIM 的防撤回与多开补丁，自动备份原始文件，随时一键还原。
2. **账号要多开**：通过解除运行中微信进程的互斥锁句柄实现**免修改 DLL 多开**，兼容 `Weixin.exe` 与 `WeChat.exe`。
3. **磁盘被撑爆**：微信目录动辄几十上百 GB，提供高速三级哈希去重、**NTFS 硬链接无损去重**、大文件专清与按月归档迁出，**聊天数据库始终隔离保护**。
4. **换机怕丢数据**：基于 SHA-256 清单执行跨盘增量备份、差异预检与完整性校验，支持定期备份提醒。

### 为什么选择 MsgArk？

| 特性维度 | MsgArk（信舟） | 传统 WebView / 脚本类工具 |
| --- | --- | --- |
| **体积与依赖** | 单文件 `MsgArk.exe`（约 **12 MB**），**无 WebView、无 .NET/Python 依赖** | 动辄 80–200 MB 或需额外运行环境 |
| **渲染与交互** | **Viva 原生 GPU 渲染**，启动快、明暗双主题、窗口自适应缩放 | 内存占用高，大列表易卡顿 |
| **大目录扫描与去重** | 6 并发遍历 + 三点 8KB 抽样 + NTFS 硬链接预过滤 + 持久化哈希缓存 | 逐个全量哈希，二次扫描仍耗时 |
| **防误删与数据安全** | 聊天数据库隔离保护 + 风险分级提示 + **NTFS 硬链接无损去重** | 直接删副本易造成聊天裂图或文件失效 |
| **长时间操作反馈** | 扫描、回收站清理、硬链接、迁出、备份、校验、多开解锁**全场景实时进度条**（支持中断取消） | 批量删除时易假死或无进度提示 |
| **跨区域兼容** | 原生 Win32 / UTF-16 COM（`IShellLinkW`），中/英/多语言 Windows 均可正常使用 | `WScript.Shell` 等脚本易在非中文区域乱码报错 |

---

## 界面预览

> 以下截图均使用脱敏演示数据渲染，不包含任何真实账号或个人文件路径。

### 1. 防撤回与多开补丁（浅色主题）
自动探测微信 4.x / 3.x、QQNT、QQ 旧版与 TIM 安装路径，展示目标版本、规则支持状态、`.h.bak` 备份状态与实时操作日志，支持在线镜像热更新规则库与本地 JSON 导入。

<p align="center">
  <img src="assets/screenshots/patcher-light.png" width="900" alt="MsgArk 防撤回与多开补丁页面（浅色主题）" />
</p>

### 2. 空间分析、缓存清理与重复文件去重（浅色主题）
自动识别微信 4.x（`xwechat_files`）与 3.x（`WeChat Files`）账号目录，清晰展示空间分类占比、三级 SHA-256 重复分组树（可展开逐份勾选，表头全选/半选，并标注风险等级与类型说明），搭配「智能推荐 / 加密图(.dat) / 仅勾迁移」等快捷筛选。

<p align="center">
  <img src="assets/screenshots/storage-dedup-light.png" width="900" alt="MsgArk 空间分析与重复文件去重页面（浅色主题）" />
</p>

### 3. 大文件专清与深色主题
原生深色主题舒适护眼，支持按体积阈值（≥5/20/50/100 MB）、时间范围、文件类型与关键词筛选大文件，一键移入回收站或按月分目录迁出归档。

<p align="center">
  <img src="assets/screenshots/storage-dark.png" width="900" alt="MsgArk 大文件专清页面（深色主题）" />
</p>

### 4. 微信多开工具
免改 DLL 解除运行中微信进程的互斥锁句柄，带 **120 ms 超时保护**防止系统调用卡死，解除后即可直接点击启动新的微信实例。

<p align="center">
  <img src="assets/screenshots/multi-instance.png" width="900" alt="MsgArk 微信多开工具页面" />
</p>

### 5. 增量备份与完整性校验
支持完整数据 / 仅数据库 / 仅文件媒体三种备份范围，基于 SHA-256 清单跳过未变更文件；提供差异预检、完整性校验与定期备份提醒。

<p align="center">
  <img src="assets/screenshots/backup-verify.png" width="900" alt="MsgArk 增量备份与完整性校验页面" />
</p>

---

## 核心功能

### 1. 防撤回与多开补丁

| 支持软件 | 识别标识 | 匹配策略 | 自动备份与还原 |
| --- | --- | --- | --- |
| **微信 4.x** | `Weixin` | PE 版本校验 + 精确 SHA-1 / 通配符 `0x3F` Boyer-Moore 特征码 | `.h.bak` 一键还原 |
| **微信 3.x** | `Wechat` | 同上 | `.h.bak` 一键还原 |
| **QQNT** | `QQNT` | 同上 | `.h.bak` 一键还原 |
| **QQ 旧版** | `QQ` | 同上 | `.h.bak` 一键还原 |
| **TIM** | `TIM` | 同上 | `.h.bak` 一键还原 |

- **规则库热更新**：内嵌合并规则（2.2 + 2.1），支持启动静默检查、在线镜像站拉取与本地 `patch.json` 导入，更新后持久化缓存到 `%AppData%\MsgArk\patch.json`。
- **操作进度提示**：大体积 DLL 扫描写入与在线拉取规则期间展示动态进度条，避免界面看似卡顿。

### 2. 微信多开工具

- 基于 `NtQuerySystemInformation` + **120 ms 超时保护**的 `NtQueryObject` 枚举并关闭 `Instance_Identity_Mutex_Name` 互斥句柄。
- 同时兼容 `Weixin.exe`（4.x）与 `WeChat.exe`（3.x），免修改程序 DLL 即可多开。
- 解除互斥锁时按进程 PID 实时推进进度条，支持从系统托盘菜单一键快捷解除并多开。

### 3. 空间分析、清理与去重

- **高速扫描引擎**：6 并发目录遍历 → **头/中/尾三点 8KB 抽样** → **NTFS 硬链接预过滤** → **1MB 池化全量 SHA-256**，结合 `%AppData%\MsgArk\hashcache.gob` 持久化缓存加速二次扫描。
- **精细化重复去重**：
  - 按文件粒度直接勾选（勾选 = 删除/去重、不勾 = 保留），表头支持全选/半选与多列排序；
  - 预设快捷选择：**智能推荐** / **大文件 ≥10MB** / **加密图(.dat)** / **全选安全项** / **仅勾迁移**；
  - 支持 **NTFS 硬链接去重**（只保留 1 份物理磁盘空间，同时保留所有路径让微信正常读取、避免裂图）、移入回收站、彻底删除，清理后**内存即时刷新**。
- **大文件专清与按月分布**：支持体积/时间/类型筛选、**按月分目录归档迁出**；点击任意月份可展开虚拟化文件明细，支持分类筛选、四列排序与导出 UTF-8 BOM Excel 友好 CSV 体检报告。
- **无侵入预览与导出**：内置 Windows 原生 `IShellItemImageFactory` 缩略图预览（`.mp4` 视频帧、`.pdf`、Office 等）与文本/代码预览；支持微信 3.x `.dat` 图片解码预览与**无损导出原图**。
- **全场景常驻进度条**：回收站批量删除、硬链接去重、彻底删除、缓存清理、大文件/按月迁出与账号目录删除均在窗口顶部固定栏实时显示进度（`已完成 / 总数`、百分比、已处理容量、当前文件名），支持随时点击「取消」并保留已完成结果与历史记录。

### 4. 增量备份与完整性校验

- 基于 `msgark-backup-manifest.json`（兼容旧版 `wetoolbox-backup-manifest.json`）记录文件大小、修改时间与 SHA-256。
- 支持**差异预检**、**增量备份**、**完整性校验**、**一键还原**（可选是否覆盖同名文件）与 7/30 天定期备份提醒。

### 5. 原生桌面体验

- **明暗双主题**一键切换，窗口宽度变化自动等比缩放布局。
- **Windows 系统托盘**：支持关闭窗口最小化到托盘，右键菜单快捷显示窗口、一键多开与退出。
- **白名单与清理历史**：忽略指定文件/目录以免下次扫描打扰，完整记录历次释放空间并汇总统计。
- **自动升级**：内置 GitHub Releases 检查更新，下载后校验 SHA-256 并自动替换重启。
- **原生 Unicode 快捷方式**：首次启动弹窗引导创建桌面快捷方式，底层使用 `IShellLinkW` + `IPersistFile` 原生 UTF-16 COM 接口。

---

## 快速上手

### 方式一：直接下载发布版（推荐）

1. 任选以下渠道下载 `MsgArk.exe`（推荐同时下载 `SHA256SUMS.txt` 校验完整性）：
   - **GitHub Releases（推荐）**：[GitHub Releases](https://github.com/daydaysmile-ai/MsgArk/releases/latest)
   - **Gitee 国内镜像**：[Gitee Releases](https://gitee.com/daydaysmile-ai/MsgArk/releases)
   - **百度网盘分流下载**：[百度网盘](https://pan.baidu.com/s/1c9yhO6Ae-4AVfgo3tOgyBg?pwd=rafy)（提取码：`rafy`）
2. （可选）在 PowerShell 中校验文件完整性：
   ```powershell
   Get-FileHash -Path .\MsgArk.exe -Algorithm SHA256
   Get-Content .\SHA256SUMS.txt
   ```
3. 双击运行 `MsgArk.exe`：
   - 修改 `Program Files` 下的 DLL 或解除其他进程互斥锁时，点击界面上的「**管理员重启**」即可通过 UAC 提权。
   - 执行防撤回补丁或从备份还原前，请先**完全退出**微信 / QQ / TIM。
   - 清理重复文件时，推荐优先使用「**硬链接去重（推荐）**」以兼顾空间释放与聊天引用完整。

### 方式二：从源码构建

详见下方 [本地构建](#本地构建)。

---

## 安全与隐私

- **完全本地运行**：除了你主动触发的「检查更新 / 在线更新规则」（及默认开启、可随时关闭的启动静默规则检查），不会上传任何聊天数据、账号信息或文件路径。
- **数据库隔离保护**：重复文件去重、按月分布与清理操作均自动跳过 `db_storage` 等聊天数据库目录。
- **风险分级与二次确认**：对 `business\migrate`、内部配置资源、`.dat` 加密图片/缩略图以及整组全选操作均给出明确风险分级提示与确认弹窗。
- **账号删除护栏**：校验目标路径，禁止误删磁盘根目录、用户主目录、文档目录、系统目录及 `WeChat Files` / `xwechat_files` 包装目录。
- **外部打开安全拦截**：预览或打开 `.exe`、`.msi`、`.bat`、`.ps1` 等可执行/脚本文件时不会直接运行，而是自动在资源管理器中定位高亮。

---

## 项目结构

```text
MsgArk/
├── cmd/msgark/                # 程序入口、托盘与 Windows 图标资源
├── internal/
│   ├── multiinstance/         # 微信进程枚举与互斥句柄解除（120ms 超时保护）
│   ├── patcher/               # 防撤回补丁引擎、PE 版本校验、特征码匹配与规则缓存
│   ├── storage/               # 目录探测、并发扫描、哈希缓存、去重/清理/迁出、增量备份、预览解码
│   ├── uiapp/                 # Viva 原生 UI 页面、弹窗、主题、设置与状态管理
│   ├── updater/               # GitHub Releases 更新检查、SHA-256 校验与自替换
│   └── winutil/               # UAC 提权、目录对话框、资源管理器打开与原生 COM 快捷方式
├── assets/                    # 应用 Logo、图标与 README 截图
└── .github/workflows/         # CI 验证与 tag 自动发布工作流
```

---

## 本地构建

**环境要求**：Windows 10/11（amd64）、Go 1.26+

```powershell
# 1. 克隆仓库
git clone https://github.com/daydaysmile-ai/MsgArk.git
cd MsgArk

# 2. 静态检查与测试
go vet ./...
go run github.com/vivaui/viva/cmd/viva@v0.7.1 vet ./...
go test -v ./... -count=1

# 3. 编译发布版 EXE（Windows GUI，无控制台黑框）
go build -ldflags="-H windowsgui -s -w -X main.Version=v1.0.0 -X main.GitHubRepo=daydaysmile-ai/MsgArk" -o MsgArk.exe ./cmd/msgark
```

## GitHub 自动发版与 Gitee 自动同步

仓库内置 [.github/workflows/release.yml](.github/workflows/release.yml)、[.github/workflows/ci.yml](.github/workflows/ci.yml) 与 [.github/workflows/sync-gitee.yml](.github/workflows/sync-gitee.yml)：

- 推送 `main` 或 `v*` 标签后，自动运行检查、测试并将代码与标签同步至 [Gitee 镜像仓库](https://gitee.com/daydaysmile-ai/MsgArk)（需在 GitHub Secrets 中配置 `GITEE_TOKEN`，未配置时自动跳过）。
- 推送 `v*` 标签后，自动编译发布版 `MsgArk.exe`、生成 `SHA256SUMS.txt`，发布到 GitHub Releases 并自动同步创建 Gitee Release 上传附件。

```powershell
git push origin main

# 推送 v* 标签即可自动运行检查、测试、编译、生成 SHA256SUMS.txt 并发布到 GitHub Releases
git tag v1.0.1
git push origin v1.0.1
```

---

## 致谢

本项目采用 **Go + Viva** 独立重写，补丁规则思路与默认特征配置致谢以下开源项目：

- [huiyadanli/RevokeMsgPatcher](https://github.com/huiyadanli/RevokeMsgPatcher)（GPL-3.0）
- [zetaloop/BetterWX](https://github.com/zetaloop/BetterWX)
- [NapNeko/NTQQAntiRecall](https://github.com/NapNeko/NTQQAntiRecall)
- [36huo/wechat_anti_revoke](https://github.com/36huo/wechat_anti_revoke)
- [vivaui/viva](https://github.com/vivaui/viva)

## 免责声明与开源协议

- 本项目仅供个人学习、技术研究与本地数据管理使用，请遵守相关软件的用户协议与当地法律法规。修改客户端二进制文件存在一定风险，使用前请确认理解并自行承担相应责任。
- 本项目基于 [GPL-3.0](LICENSE) 协议开源。
