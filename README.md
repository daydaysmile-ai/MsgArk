<p align="center">
  <img src="assets/logo.png" width="128" height="128" alt="MsgArk 信舟 Logo" />
</p>

<h1 align="center">MsgArk · 信舟</h1>

<p align="center">
  现代原生桌面端消息防撤回、微信多开与聊天数据管理工具（Go + Viva GPU 渲染）
</p>

<p align="center">
  <img src="https://img.shields.io/badge/platform-windows-0078D6.svg?style=flat-square" alt="Windows" />
  <img src="https://img.shields.io/badge/go-1.26+-00ADD8.svg?style=flat-square" alt="Go" />
  <img src="https://img.shields.io/badge/ui-viva%20v0.7.1-08A879.svg?style=flat-square" alt="Viva" />
  <img src="https://img.shields.io/badge/license-GPL--3.0-blue.svg?style=flat-square" alt="GPL-3.0" />
</p>

---

## 核心特性

- **防撤回与多开补丁**：支持 **微信 4.x (`Weixin`)**、**微信 3.x (`WeChat`)**、**QQNT**、**QQ 旧版**、**TIM**。自动探测安装目录、PE 版本校验、精确 SHA1 + 通配符 `0x3F` Boyer-Moore 特征码匹配、`.h.bak` 自动备份与一键还原。
- **规则库热更新**：内嵌合并规则，支持在线镜像拉取与本地 `patch.json` 导入，更新后持久化缓存到 `%AppData%\MsgArk\patch.json`。
- **微信多开工具**：通过 `NtQuerySystemInformation` + **120ms 超时保护** `NtQueryObject` 解除 `Instance_Identity_Mutex_Name` 互斥锁，兼容 `Weixin.exe` 与 `WeChat.exe`，免改 DLL 轻松多开。
- **聊天数据管理**：自动识别微信 3.x（`WeChat Files`）与 4.x（`xwechat_files`）账号目录，按文件/图片/视频/聊天数据库/缓存分类统计；6 并发目录遍历 + **头/中/尾三点 8KB 抽样** + **NTFS 硬链接预过滤** + **1MB 池化全量 SHA-256**，内置持久化哈希缓存（`%AppData%\MsgArk\hashcache.gob`）大幅加速二次扫描；**聊天数据库始终隔离保护**。
- **精细化清理与去重**：按文件粒度直接勾选（勾选 = 删除/去重、不勾 = 保留，表头支持全选/半选），提供「智能推荐 / 加密图(.dat) / 仅勾迁移」等快捷预选、**NTFS 硬链接去重**、移入回收站、彻底删除，以及清理后**内存即时刷新**。
- **大文件专清与月度明细**：支持体积/时间/类型筛选与**按月分目录归档迁出**；点击任意月份可展开虚拟化文件明细并支持四列排序与批量处理；支持一键导出 UTF-8 BOM Excel 友好 CSV 空间体检报告。
- **无侵入预览与导出**：内置 Windows 原生 `IShellItemImageFactory` 缩略图预览（`.mp4` 视频帧、`.pdf`、Office 等）与文本/代码片段预览；支持微信 3.x `.dat` 图片解码预览与**无损导出原图**，外部程序打开采用独立进程异步启动并拦截危险可执行文件。
- **增量备份与还原**：基于 `msgark-backup-manifest.json`（兼容旧版 `wetoolbox-backup-manifest.json`）记录 SHA-256，支持差异预检、完整性校验、定期备份提醒。
- **原生体验 & 自动升级**：纯 Go + Viva GPU 渲染（无 WebView、无 .NET 依赖），明暗双主题、窗口自适应缩放、Windows 系统托盘，内置 GitHub Releases 检查更新与 SHA-256 校验自替换。

## 本地构建

```powershell
# 静态检查与测试
go vet ./...
go run github.com/vivaui/viva/cmd/viva@v0.7.1 vet ./...
go test -v ./... -count=1

# 编译发布版 EXE（Windows GUI，无黑框）
go build -ldflags="-H windowsgui -s -w -X main.Version=v1.0.0 -X main.GitHubRepo=daydaysmile-ai/MsgArk" -o MsgArk.exe ./cmd/msgark
```

## GitHub 自动发版（无需在本地或 CI 配置 Token）

仓库已内置 [.github/workflows/release.yml](.github/workflows/release.yml)，使用 GitHub Actions 自带的 `${{ secrets.GITHUB_TOKEN }}`：

```powershell
git add .
git commit -m "chore: initial release"
git remote add origin https://github.com/daydaysmile-ai/MsgArk.git
git push -u origin main

# 打 tag 即可自动编译、生成 SHA256SUMS.txt 并发布到 GitHub Releases
git tag v1.0.0
git push origin v1.0.0
```

## 致谢

本项目采用 **Go + Viva** 独立重写，补丁规则思路与默认特征配置致谢以下开源项目：

- [huiyadanli/RevokeMsgPatcher](https://github.com/huiyadanli/RevokeMsgPatcher)（GPL-3.0）
- [zetaloop/BetterWX](https://github.com/zetaloop/BetterWX)
- [NapNeko/NTQQAntiRecall](https://github.com/NapNeko/NTQQAntiRecall)
- [36huo/wechat_anti_revoke](https://github.com/36huo/wechat_anti_revoke)
- [vivaui/viva](https://github.com/vivaui/viva)

## 开源协议

[GPL-3.0](LICENSE)
