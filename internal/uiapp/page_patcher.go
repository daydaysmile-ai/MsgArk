package uiapp

import (
	"context"
	"fmt"
	"strings"
	"time"

	"msgark/internal/patcher"
	"msgark/internal/winutil"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

func (m *Model) inspectCurrentApp() {
	m.inspection = patcher.Inspect(m.appKey, m.pathInput, m.bag)
	// Initialize checkbox defaults for newly discovered features.
	next := make(map[string]bool, len(m.inspection.AvailableFeatures))
	for _, feat := range m.inspection.AvailableFeatures {
		if containsStr(m.inspection.InstalledFeatures, feat) {
			next[feat] = false
		} else if prev, ok := m.featureChecks[feat]; ok {
			next[feat] = prev
		} else {
			next[feat] = true
		}
	}
	m.featureChecks = next
}

func (m *Model) selectApp(key string) {
	if m.appKey == key {
		return
	}
	m.appPaths[m.appKey] = m.pathInput
	m.appKey = key
	if saved := m.appPaths[key]; saved != "" {
		m.pathInput = saved
	} else if m.bag != nil {
		m.pathInput = patcher.FindInstallPath(key, m.bag.Apps[key])
		m.appPaths[key] = m.pathInput
	} else {
		m.pathInput = ""
	}
	m.inspectCurrentApp()
}

func (m *Model) startPatch() {
	if m.patching {
		return
	}
	if strings.TrimSpace(m.pathInput) == "" {
		m.toast("路径为空", "请先选择或自动探测目标软件安装目录", ui.ToastWarning)
		return
	}
	var selected []string
	if m.inspection.Status == patcher.StatusPattern {
		for _, f := range m.inspection.AvailableFeatures {
			if m.featureChecks[f] {
				selected = append(selected, f)
			}
		}
		if len(selected) == 0 {
			m.toast("未选择功能", "请至少勾选一项需要安装的功能补丁", ui.ToastWarning)
			return
		}
	}
	appKey := m.appKey
	installPath := m.pathInput
	bagSnap := m.bag.Clone()

	m.patching = true
	m.patchingPhase = fmt.Sprintf("正在为 %s 安装补丁...", appKey)
	m.addLog(fmt.Sprintf("开始为 %s 安装补丁（%s）...", appKey, joinOrDash(selected)), ToneNeutral)
	go func() {
		msg, err := patcher.ApplyPatch(appKey, installPath, selected, bagSnap)
		m.post(func() {
			m.patching = false
			if err != nil {
				m.addLog(fmt.Sprintf("安装失败: %v", err), ToneDanger)
				m.toast("补丁安装失败", err.Error(), ui.ToastError)
			} else {
				m.addLog(msg, ToneSuccess)
				m.toast("补丁安装成功", msg, ui.ToastSuccess)
			}
			m.inspectCurrentApp()
		})
	}()
}

func (m *Model) startRestoreApp() {
	if m.patching {
		return
	}
	appKey := m.appKey
	installPath := m.pathInput
	bagSnap := m.bag.Clone()
	m.patching = true
	m.patchingPhase = fmt.Sprintf("正在还原 %s 备份文件...", appKey)
	m.addLog(fmt.Sprintf("正在还原 %s 备份文件...", appKey), ToneNeutral)
	go func() {
		err := patcher.RestoreBackup(appKey, installPath, bagSnap)
		m.post(func() {
			m.patching = false
			if err != nil {
				m.addLog(fmt.Sprintf("还原失败: %v", err), ToneDanger)
				m.toast("还原失败", err.Error(), ui.ToastError)
			} else {
				m.addLog("已从 .h.bak 成功还原原始文件", ToneSuccess)
				m.toast("还原成功", "原始文件已恢复", ui.ToastSuccess)
			}
			m.inspectCurrentApp()
		})
	}()
}

func (m *Model) startUpdateRemoteRules() {
	if m.updatingRules {
		return
	}
	current := m.bag.Clone()
	m.updatingRules = true
	m.addLog("正在从镜像站获取最新补丁规则...", ToneNeutral)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		merged, srcURL, err := patcher.FetchRemotePatch(ctx, current)
		m.post(func() {
			m.updatingRules = false
			if err != nil {
				m.addLog(fmt.Sprintf("在线更新失败: %v", err), ToneWarning)
				m.toast("规则更新失败", err.Error(), ui.ToastError)
				return
			}
			m.bag = merged
			m.bagSource = fmt.Sprintf("在线更新（%s）", srcURL)
			_ = patcher.SaveCachedBag(merged)
			m.addLog(fmt.Sprintf("规则更新成功，当前规则版本 %d", merged.PatchVersion), ToneSuccess)
			m.toast("规则库已更新", fmt.Sprintf("版本 %d（已保留 QQ/TIM 本地规则）", merged.PatchVersion), ui.ToastSuccess)
			m.inspectCurrentApp()
		})
	}()
}

func (m *Model) importLocalRuleFile() {
	_ = desktopOpenJSON(func(path string) {
		merged, err := patcher.LoadLocalPatch(path, m.bag)
		if err != nil {
			m.addLog(fmt.Sprintf("导入本地规则失败: %v", err), ToneDanger)
			m.toast("导入失败", err.Error(), ui.ToastError)
			return
		}
		m.bag = merged
		m.bagSource = "本地导入: " + path
		_ = patcher.SaveCachedBag(merged)
		m.addLog(fmt.Sprintf("已导入本地规则（版本 %d）", merged.PatchVersion), ToneSuccess)
		m.toast("导入成功", "已合并本地补丁规则", ui.ToastSuccess)
		m.inspectCurrentApp()
	})
}

func (m *Model) renderPatcherPage(theme gfx.Theme) {
	SectionHeader(theme, "防撤回与多开补丁", "兼容微信 4.x、微信 3.x、QQNT、QQ 旧版与 TIM，自动备份 .h.bak 支持随时还原")

	if m.availableRemoteBag != nil {
		NoticeBanner(
			theme,
			ToneSuccess,
			fmt.Sprintf("检测到新补丁规则版本 %d（当前 %d），点击即可应用并自动缓存到本地。", m.availableRemoteBag.PatchVersion, m.bag.PatchVersion),
			"一键应用新规则",
			m.ApplyAvailableRemoteRules,
		)
	}

	// App selector row
	appKeys := make([]string, len(patcher.SupportedApps))
	appLabels := make(map[string]string, len(patcher.SupportedApps))
	for i, s := range patcher.SupportedApps {
		appKeys[i] = s.Key
		appLabels[s.Key] = s.DisplayName
	}
	chosen := m.appKey
	ui.Choice(&chosen, appKeys, func(k string) string { return appLabels[k] })
	if chosen != m.appKey {
		m.selectApp(chosen)
	}

	// Status KPI cards
	verText := m.inspection.Version
	if verText == "" {
		verText = "未检测"
	}
	bakText := "无备份"
	bakSub := "打补丁时将自动创建"
	if m.inspection.BackupExists {
		bakText = "已就绪"
		if m.inspection.BackupVersionOK {
			bakSub = ".h.bak 版本一致"
		} else {
			bakSub = ".h.bak 与当前版本不同"
		}
	}
	supportColorFrom, supportColorTo := gfx.RGB(148, 163, 184), gfx.RGB(100, 116, 139)
	switch m.inspection.Status {
	case patcher.StatusExact, patcher.StatusPattern:
		supportColorFrom, supportColorTo = gfx.RGB(16, 185, 129), gfx.RGB(5, 150, 105)
	case patcher.StatusUnsupported:
		supportColorFrom, supportColorTo = gfx.RGB(239, 68, 68), gfx.RGB(220, 38, 38)
	}
	ui.Row().FillWidth().Gap(12).Children(func() {
		StatCard(theme, "目标版本", verText, m.appKey, gfx.RGB(59, 130, 246), gfx.RGB(37, 99, 235))
		StatCard(theme, "支持状态", m.inspection.StatusText, joinOrDash(m.inspection.AvailableFeatures), supportColorFrom, supportColorTo)
		StatCard(theme, "备份状态", bakText, bakSub, gfx.RGB(245, 158, 11), gfx.RGB(217, 119, 6))
	})

	// Install path card
	CardSurface(theme, func() {
		ui.Text("安装路径").Weight(gfx.WeightMedium)
		prevPath := m.pathInput
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.pathInput, "安装目录", "请点击自动探测或手动选择安装目录").Grow(1)
			if ui.Button("自动探测").Outline().Shrink(0).Clicked() {
				found := patcher.FindInstallPath(m.appKey, m.bag.Apps[m.appKey])
				if found == "" {
					m.toast("未找到安装目录", "请手动选择目标软件的安装路径", ui.ToastWarning)
				} else {
					m.pathInput = found
					m.appPaths[m.appKey] = found
					m.inspectCurrentApp()
					m.toast("探测成功", found, ui.ToastSuccess)
				}
			}
			if ui.Button("选择目录").Outline().Shrink(0).Clicked() {
				m.pickFolder("选择目标软件安装目录", func(dir string) {
					m.pathInput = dir
					m.appPaths[m.appKey] = dir
					m.inspectCurrentApp()
				})
			}
			if ui.Button("打开").Ghost().Shrink(0).Clicked() {
				if m.pathInput != "" {
					_ = winutil.OpenInExplorer(m.pathInput)
				}
			}
		})
		if m.pathInput != prevPath {
			m.appPaths[m.appKey] = m.pathInput
			m.inspectCurrentApp()
		}
		if m.inspection.Error != "" {
			ui.Text(m.inspection.Error).Color(theme.WarningColor()).FontSize(theme.Metrics.FontSizeS).Ellipsis()
		}
	})

	// Feature selection & action card
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Children(func() {
			ui.Text("功能选项").Weight(gfx.WeightMedium)
			if len(m.inspection.InstalledFeatures) > 0 {
				Badge(theme, ToneSuccess, "已安装: "+strings.Join(m.inspection.InstalledFeatures, " / "))
			}
		})
		switch m.inspection.Status {
		case patcher.StatusPattern:
			if len(m.inspection.AvailableFeatures) == 0 {
				ui.Text("当前规则未提供可选功能项。").Muted().FontSize(theme.Metrics.FontSizeS)
			} else {
				ui.Row().FillWidth().Gap(24).Items(ui.Center).Children(func() {
					m.featureCheckBuf = ensureBoolSlice(m.featureCheckBuf, len(m.inspection.AvailableFeatures))
					for i, feat := range m.inspection.AvailableFeatures {
						ui.Key("feat_" + feat)
						m.featureCheckBuf[i] = m.featureChecks[feat]
						label := feat
						if containsStr(m.inspection.InstalledFeatures, feat) {
							label = feat + "（已安装）"
						}
						if ui.Checkbox(&m.featureCheckBuf[i], label).Changed() {
							m.featureChecks[feat] = m.featureCheckBuf[i]
						}
					}
				})
			}
			if len(m.inspection.Tips) > 0 {
				ui.Text("规则备注：" + strings.Join(m.inspection.Tips, "；")).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
			}
			if m.featureChecks["防撤回(老)"] && m.featureChecks["防撤回带提示(新)"] {
				NoticeBanner(theme, ToneWarning, "「防撤回(老)」和「防撤回带提示(新)」通常二选一即可，同时勾选可能冲突。", "", nil)
			}
		case patcher.StatusExact:
			ui.Text("当前版本命中精确 SHA1 补丁规则，可直接点击「安装补丁」。").Muted().FontSize(theme.Metrics.FontSizeS)
		default:
			ui.Text("选择有效且受支持的安装目录后即可勾选并安装补丁。").Muted().FontSize(theme.Metrics.FontSizeS)
		}

		ui.Divider()

		if m.patching {
			phase := m.patchingPhase
			if phase == "" {
				phase = "正在处理补丁..."
			}
			ProgressRow(theme, phase, "大体积 DLL 扫描与备份可能需要数秒，请稍候...", -1, nil)
		}

		ui.Row().FillWidth().Gap(12).Items(ui.Center).Children(func() {
			canPatch := !m.patching && (m.inspection.Status == patcher.StatusExact || m.inspection.Status == patcher.StatusPattern)
			patchBtn := ui.Button("安装补丁").Primary()
			if m.patching {
				patchBtn = ui.Button("正在处理...").Primary().Disabled(true)
			} else if !canPatch {
				patchBtn = patchBtn.Disabled(true)
			}
			if patchBtn.Clicked() && canPatch {
				m.startPatch()
			}

			restoreBtn := ui.Button("还原备份").Outline()
			if m.patching || !m.inspection.BackupExists {
				restoreBtn = restoreBtn.Disabled(true)
			}
			if restoreBtn.Clicked() && !m.patching && m.inspection.BackupExists {
				m.confirmRestoreApp = true
			}

			ui.Spacer()
			ui.Text("提示：操作前请先退出微信/QQ/TIM").Muted().FontSize(theme.Metrics.FontSizeS)
		})
	})

	// Rule library card
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(12).Children(func() {
			ui.Column().Grow(1).Gap(2).Children(func() {
				ui.Text("补丁规则库").Weight(gfx.WeightMedium)
				ui.Text(m.bagSource).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
			})
			ui.Row().Gap(8).Shrink(0).Items(ui.Center).Children(func() {
				if ui.Checkbox(&m.settings.AutoCheckRules, "启动检查规则").Changed() {
					m.saveSettings()
				}
				upd := ui.Button("在线更新规则").Outline()
				if m.updatingRules {
					upd = ui.Button("更新中...").Outline().Disabled(true)
				}
				if upd.Clicked() && !m.updatingRules {
					m.startUpdateRemoteRules()
				}
				if ui.Button("导入本地 JSON").Outline().Clicked() {
					m.importLocalRuleFile()
				}
			})
		})
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.customRulePath, "规则文件路径", "也可直接粘贴 patch.json 路径后点击加载").Grow(1)
			if ui.Button("加载").Outline().Shrink(0).Clicked() && strings.TrimSpace(m.customRulePath) != "" {
				merged, err := patcher.LoadLocalPatch(strings.TrimSpace(m.customRulePath), m.bag)
				if err != nil {
					m.toast("加载失败", err.Error(), ui.ToastError)
				} else {
					m.bag = merged
					m.bagSource = "本地规则: " + strings.TrimSpace(m.customRulePath)
					_ = patcher.SaveCachedBag(merged)
					m.addLog(fmt.Sprintf("已加载本地规则（版本 %d）", merged.PatchVersion), ToneSuccess)
					m.toast("加载成功", "规则已合并", ui.ToastSuccess)
					m.inspectCurrentApp()
				}
			}
		})
		if m.updatingRules {
			ProgressRow(theme, "正在在线更新补丁规则...", "正在从镜像站拉取最新补丁规则（超时 20 秒）...", -1, nil)
		}
	})

	// Operation logs
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Children(func() {
			ui.Text("操作日志").Weight(gfx.WeightMedium)
			if ui.Button("清空").Ghost().Clicked() {
				m.logs = nil
			}
		})
		if len(m.logs) == 0 {
			ui.Text("暂无记录").Muted().FontSize(theme.Metrics.FontSizeS)
		} else {
			maxLogs := 8
			if m.winHeight > 820 {
				maxLogs = 16
			}
			limit := len(m.logs)
			if limit > maxLogs {
				limit = maxLogs
			}
			ui.Column().FillWidth().Gap(4).Children(func() {
				for i := 0; i < limit; i++ {
					entry := m.logs[i]
					ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.Text(entry.Time).Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
						tag := "信息"
						switch entry.Tone {
						case ToneSuccess:
							tag = "成功"
						case ToneWarning:
							tag = "提示"
						case ToneDanger:
							tag = "错误"
						}
						Badge(theme, entry.Tone, tag)
						ui.Text(entry.Text).FontSize(theme.Metrics.FontSizeS).Grow(1).Ellipsis()
					})
				}
			})
		}
	})
}

func desktopOpenJSON(done func(string)) error {
	// Uses native Viva OpenFiles dialog filtered to .json.
	return openSingleFile("选择 patch.json 规则文件", "JSON", "json", done)
}
