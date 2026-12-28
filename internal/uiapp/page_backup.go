package uiapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"msgark/internal/storage"
	"msgark/internal/winutil"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func (m *Model) refreshBackupManifest() {
	dst := strings.TrimSpace(m.backupDst)
	if dst == "" {
		m.backupManifest = nil
		return
	}
	man, err := storage.ReadBackupManifest(dst)
	if err != nil {
		m.backupManifest = nil
		return
	}
	m.backupManifest = man
}

func (m *Model) startPreviewBackupDiff() {
	if m.backupDiffing || m.backingUp || m.backupVerifying {
		return
	}
	src := strings.TrimSpace(m.backupSrc)
	dst := strings.TrimSpace(m.backupDst)
	if src == "" || dst == "" {
		m.toast("路径不完整", "请先指定源目录和备份目标目录", ui.ToastWarning)
		return
	}
	scope := m.backupScope
	m.backupDiffing = true
	m.backupDiffStatus = "正在计算待备份差异..."
	go func() {
		diff, err := storage.CompareBackupDiff(src, dst, scope)
		m.post(func() {
			m.backupDiffing = false
			if err != nil {
				m.backupDiffStatus = "差异预检失败: " + err.Error()
				m.toast("预检失败", err.Error(), ui.ToastError)
				return
			}
			m.backupDiff = diff
			m.backupDiffStatus = fmt.Sprintf("预检完成：新增 %d 个，变更 %d 个，未变 %d 个；本次需拷贝 %s（总计 %s）",
				diff.NewFiles, diff.ModifiedFiles, diff.UnchangedFiles,
				storage.FormatBytes(diff.DeltaBytes), storage.FormatBytes(diff.TotalBytes))
		})
	}()
}

func (m *Model) startVerifyBackup() {
	if m.backupVerifying || m.backingUp {
		return
	}
	dst := strings.TrimSpace(m.backupDst)
	if dst == "" {
		m.toast("请选择备份目录", "请先指定包含清单文件的备份目录", ui.ToastWarning)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.backupCancel = cancel
	m.backupVerifying = true
	m.backupVerify = nil
	m.backupProgress = storage.BackupProgress{Phase: "正在校验备份 SHA-256..."}
	go func() {
		res, err := storage.VerifyBackupIntegrity(ctx, dst, func(p storage.BackupProgress) {
			m.post(func() { m.backupProgress = p })
		})
		m.post(func() {
			m.backupVerifying = false
			m.backupCancel = nil
			if err != nil {
				m.backupLastMsg = "完整性校验失败: " + err.Error()
				m.toast("校验失败", err.Error(), ui.ToastError)
				return
			}
			m.backupVerify = res
			if res.MissingFiles == 0 && res.CorruptedFiles == 0 {
				m.backupLastMsg = fmt.Sprintf("校验通过：%d 个备份文件 SHA-256 全部一致（耗时 %v）",
					res.VerifiedFiles, res.Duration.Round(1000000))
				m.toast("备份完整", m.backupLastMsg, ui.ToastSuccess)
			} else {
				m.backupLastMsg = fmt.Sprintf("校验异常：完整 %d / 缺失 %d / 损坏 %d",
					res.VerifiedFiles, res.MissingFiles, res.CorruptedFiles)
				m.toast("发现异常备份文件", m.backupLastMsg, ui.ToastError)
			}
		})
	}()
}

func (m *Model) startIncrementalBackup() {
	if m.backingUp || m.backupVerifying {
		return
	}
	src := strings.TrimSpace(m.backupSrc)
	dst := strings.TrimSpace(m.backupDst)
	if src == "" || dst == "" {
		m.toast("路径不完整", "请同时指定源账号数据目录和备份目标目录", ui.ToastWarning)
		return
	}
	scope := m.backupScope
	ctx, cancel := context.WithCancel(context.Background())
	m.backupCancel = cancel
	m.backingUp = true
	m.backupProgress = storage.BackupProgress{Phase: "正在统计待备份文件..."}
	go func() {
		sum, err := storage.IncrementalBackup(ctx, src, dst, scope, func(p storage.BackupProgress) {
			m.post(func() { m.backupProgress = p })
		})
		m.post(func() {
			m.backingUp = false
			m.backupCancel = nil
			if err != nil {
				if err == context.Canceled {
					m.backupLastMsg = "备份已取消"
					return
				}
				m.backupLastMsg = fmt.Sprintf("备份失败: %v", err)
				m.toast("备份失败", err.Error(), ui.ToastError)
				return
			}
			m.settings.LastBackupUnix = time.Now().Unix()
			m.saveSettings()
			m.backupDiff = nil
			m.backupLastMsg = fmt.Sprintf("备份完成：新增/更新 %d 个 (%s)，跳过未变更 %d 个，耗时 %v",
				sum.CopiedFiles, storage.FormatBytes(sum.CopiedBytes), sum.SkippedFiles, sum.Duration.Round(1000000))
			m.refreshBackupManifest()
			m.toast("增量备份完成", m.backupLastMsg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) startBackupRestore() {
	if m.backingUp || m.backupVerifying {
		return
	}
	src := strings.TrimSpace(m.backupSrc)
	dst := strings.TrimSpace(m.backupDst)
	overwrite := m.restoreOverwrite
	if src == "" || dst == "" {
		m.toast("路径不完整", "请先选择备份目录和还原目标目录", ui.ToastWarning)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.backupCancel = cancel
	m.backingUp = true
	m.backupProgress = storage.BackupProgress{Phase: "准备从备份还原..."}
	go func() {
		sum, err := storage.RestoreBackup(ctx, dst, src, overwrite, func(p storage.BackupProgress) {
			m.post(func() { m.backupProgress = p })
		})
		m.post(func() {
			m.backingUp = false
			m.backupCancel = nil
			if err != nil {
				m.backupLastMsg = fmt.Sprintf("还原失败: %v", err)
				m.toast("还原失败", err.Error(), ui.ToastError)
				return
			}
			m.backupLastMsg = fmt.Sprintf("还原完成：恢复 %d 个文件 (%s)，跳过 %d 个",
				sum.RestoredFiles, storage.FormatBytes(sum.RestoredBytes), sum.SkippedFiles)
			m.toast("备份还原完成", m.backupLastMsg, ui.ToastSuccess)
		})
	}()
}

func (m *Model) renderBackupPage(theme gfx.Theme) {
	SectionHeader(theme, "增量备份与完整性校验", "基于 SHA-256 清单增量备份，支持差异预检、完整性校验与定期备份提醒")

	// Overdue reminder banner
	if elapsed, overdue := m.settings.BackupOverdueDays(); overdue {
		msg := fmt.Sprintf("定期备份提醒：您已超过 %d 天未执行备份（设定周期每 %d 天）。", elapsed, m.settings.BackupReminderDays)
		if m.settings.LastBackupUnix <= 0 {
			msg = fmt.Sprintf("定期备份提醒：尚未记录成功备份（设定周期每 %d 天）。", m.settings.BackupReminderDays)
		}
		NoticeBanner(theme, ToneWarning, msg, "", nil)
	}

	// Backup manifest status cards
	lastTime := "暂无备份"
	manFiles := "0"
	manBytes := "0 B"
	if m.backupManifest != nil {
		lastTime = m.backupManifest.UpdatedAt.Format("2006-01-02 15:04")
		manFiles = fmt.Sprintf("%d", m.backupManifest.TotalFiles)
		manBytes = storage.FormatBytes(m.backupManifest.TotalBytes)
	}
	ui.Row().FillWidth().Gap(12).Children(func() {
		StatCard(theme, "上次备份", lastTime, "来自清单记录", gfx.RGB(59, 130, 246), gfx.RGB(37, 99, 235))
		StatCard(theme, "已归档文件", manFiles, "跳过未变更项", gfx.RGB(16, 185, 129), gfx.RGB(5, 150, 105))
		StatCard(theme, "备份总容量", manBytes, "不含临时缓存", gfx.RGB(245, 158, 11), gfx.RGB(217, 119, 6))
	})

	CardSurface(theme, func() {
		ui.Text("源数据目录").Weight(gfx.WeightMedium)
		if len(m.accounts) > 0 {
			idxs := make([]int, len(m.accounts))
			for i := range m.accounts {
				idxs[i] = i
			}
			sel := m.backupAccountIdx
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text("已探测账号").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
				ui.Select(&sel, idxs, func(i int) string { return m.accounts[i].DisplayName }).Grow(1).MinWidth(260)
				ui.Text(fmt.Sprintf("共 %d 个", len(m.accounts))).Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
			})
			if sel != m.backupAccountIdx && sel >= 0 && sel < len(m.accounts) {
				m.backupAccountIdx = sel
				m.backupSrc = m.accounts[sel].Path
			}
		}
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.backupSrc, "源账号目录", "选择要备份的微信账号目录").Grow(1)
			if ui.Button("同清理目录").Ghost().Shrink(0).Clicked() && m.storageRoot != "" {
				m.backupSrc = m.storageRoot
			}
			if ui.Button("选择源目录").Outline().Shrink(0).Clicked() {
				m.pickFolder("选择源微信数据目录", func(dir string) {
					m.backupSrc = dir
				})
			}
		})

		ui.Text("备份目标目录").Weight(gfx.WeightMedium)
		prevDst := m.backupDst
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.backupDst, "备份存储目录", "建议选择移动硬盘或其他分区").Grow(1)
			if ui.Button("选择目标目录").Outline().Shrink(0).Clicked() {
				m.pickFolder("选择备份存储目录", func(dir string) {
					m.backupDst = dir
					m.refreshBackupManifest()
				})
			}
			if ui.Button("打开备份目录").Ghost().Shrink(0).Clicked() && m.backupDst != "" {
				_ = winutil.OpenInExplorer(m.backupDst)
			}
		})
		if m.backupDst != prevDst {
			m.refreshBackupManifest()
		}

		ui.Row().FillWidth().Gap(16).Items(ui.Center).Children(func() {
			ui.Column().Grow(1).Gap(4).Children(func() {
				ui.Text("备份范围").Weight(gfx.WeightMedium)
				scopes := []storage.BackupScope{storage.ScopeAll, storage.ScopeDatabases, storage.ScopeMediaAndFiles}
				ui.Choice(&m.backupScope, scopes, func(s storage.BackupScope) string {
					switch s {
					case storage.ScopeDatabases:
						return "仅数据库"
					case storage.ScopeMediaAndFiles:
						return "仅文件媒体"
					default:
						return "完整数据"
					}
				})
			})
			ui.Column().Grow(1).Gap(4).Children(func() {
				ui.Text("定期备份提醒").Weight(gfx.WeightMedium)
				daysOpts := []int{0, 7, 30}
				if ui.Choice(&m.settings.BackupReminderDays, daysOpts, func(d int) string {
					switch d {
					case 7:
						return "每 7 天"
					case 30:
						return "每 30 天"
					default:
						return "关闭提醒"
					}
				}).Changed() {
					m.saveSettings()
				}
			})
		})

		if m.backupDiffStatus != "" {
			NoticeBanner(theme, ToneNeutral, m.backupDiffStatus, "", nil)
		}

		ui.Divider()

		if m.backingUp || m.backupVerifying {
			frac := float32(-1)
			if m.backupProgress.TotalFiles > 0 {
				frac = float32(m.backupProgress.DoneFiles) / float32(m.backupProgress.TotalFiles)
			}
			detail := fmt.Sprintf("%d/%d · %s", m.backupProgress.DoneFiles, m.backupProgress.TotalFiles, m.backupProgress.CurrentFile)
			ProgressRow(theme, m.backupProgress.Phase, detail, frac, func() {
				if m.backupCancel != nil {
					m.backupCancel()
				}
			})
		} else if m.backupDiffing {
			ProgressRow(theme, "正在预检备份差异...", "正在扫描目录并对比备份清单，文件较多时可能需要数秒...", -1, nil)
		}

		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			backupBusy := m.backingUp || m.backupVerifying || m.backupDiffing
			startBtn := ui.Button("开始增量备份").Primary()
			if backupBusy {
				startBtn = startBtn.Disabled(true)
			}
			if startBtn.Clicked() && !backupBusy {
				m.startIncrementalBackup()
			}
			diffBtn := ui.Button("预检差异").Outline()
			if m.backupDiffing {
				diffBtn = ui.Button("预检中...").Outline().Disabled(true)
			} else if backupBusy {
				diffBtn = diffBtn.Disabled(true)
			}
			if diffBtn.Clicked() && !backupBusy {
				m.startPreviewBackupDiff()
			}
			verifyBtn := ui.Button("校验完整性").Outline()
			if backupBusy || m.backupManifest == nil {
				verifyBtn = verifyBtn.Disabled(true)
			}
			if verifyBtn.Clicked() && !backupBusy && m.backupManifest != nil {
				m.startVerifyBackup()
			}
			restoreBtn := ui.Button("从备份还原").Outline()
			if backupBusy || m.backupManifest == nil {
				restoreBtn = restoreBtn.Disabled(true)
			}
			if restoreBtn.Clicked() && !backupBusy && m.backupManifest != nil {
				m.confirmBackupRestore = true
			}
			ui.Spacer()
			ui.Text("建议备份数据库前先退出微信").Muted().FontSize(theme.Metrics.FontSizeS)
		})

		if m.backupLastMsg != "" {
			tone := ToneSuccess
			if m.backupVerify != nil && (m.backupVerify.MissingFiles > 0 || m.backupVerify.CorruptedFiles > 0) {
				tone = ToneDanger
			}
			NoticeBanner(theme, tone, m.backupLastMsg, "", nil)
		}
		if m.backupVerify != nil && len(m.backupVerify.CorruptedPaths) > 0 {
			ui.Column().FillWidth().Gap(2).Children(func() {
				for _, p := range m.backupVerify.CorruptedPaths {
					ui.Text("• " + p).Color(theme.Danger).FontSize(theme.Metrics.FontSizeS).Ellipsis()
				}
			})
		}
	})
}
