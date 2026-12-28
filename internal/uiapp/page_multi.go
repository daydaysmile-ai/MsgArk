package uiapp

import (
	"fmt"
	"strconv"

	"msgark/internal/multiinstance"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/style"
	"github.com/vivaui/viva/ui"
)

func (m *Model) startRefreshProcs() {
	if m.procScanning {
		return
	}
	m.procScanning = true
	go func() {
		procs, err := multiinstance.ListWeChatProcesses()
		m.post(func() {
			m.procScanning = false
			if err != nil {
				m.multiStatus = fmt.Sprintf("刷新失败: %v", err)
				m.toast("进程扫描失败", err.Error(), ui.ToastError)
				return
			}
			// Preserve MutexClosed flags for still-running PIDs.
			prev := make(map[uint32]multiinstance.WeChatProcStatus, len(m.procs))
			for _, p := range m.procs {
				prev[p.PID] = p
			}
			for i := range procs {
				if old, ok := prev[procs[i].PID]; ok && old.MutexClosed {
					procs[i].MutexClosed = true
					procs[i].ClosedCount = old.ClosedCount
				}
			}
			m.procs = procs
			m.multiStatus = fmt.Sprintf("检测到 %d 个运行中的微信进程", len(procs))
		})
	}()
}

func (m *Model) startUnlockAllMutex() {
	if m.procUnlocking {
		return
	}
	if len(m.procs) == 0 {
		m.toast("没有运行中的微信", "请先启动一个微信实例后再解除互斥锁", ui.ToastInfo)
		return
	}
	pids := make([]uint32, len(m.procs))
	for i, p := range m.procs {
		pids[i] = p.PID
	}
	m.procUnlocking = true
	m.multiUnlockDone = 0
	m.multiUnlockTotal = len(pids)
	m.multiUnlockCurrentPID = pids[0]
	m.multiStatus = "正在扫描并解除微信互斥句柄（已启用超时保护）..."
	go func() {
		type outcome struct {
			pid    uint32
			closed int
			err    error
		}
		results := make([]outcome, 0, len(pids))
		totalClosed := 0
		for i, pid := range pids {
			curPID := pid
			curDone := i
			m.post(func() {
				m.multiUnlockCurrentPID = curPID
				m.multiUnlockDone = curDone
			})
			n, err := multiinstance.CloseMutexHandles(pid)
			results = append(results, outcome{pid: pid, closed: n, err: err})
			totalClosed += n
			doneAfter := i + 1
			m.post(func() {
				m.multiUnlockDone = doneAfter
			})
		}
		m.post(func() {
			m.procUnlocking = false
			resMap := make(map[uint32]outcome, len(results))
			for _, r := range results {
				resMap[r.pid] = r
			}
			errCount := 0
			for i := range m.procs {
				if r, ok := resMap[m.procs[i].PID]; ok {
					if r.err != nil {
						m.procs[i].LastError = r.err.Error()
						errCount++
					} else if r.closed > 0 {
						m.procs[i].MutexClosed = true
						m.procs[i].ClosedCount += r.closed
						m.procs[i].LastError = ""
					}
				}
			}
			if errCount > 0 && totalClosed == 0 {
				m.multiStatus = "解除失败：请以管理员身份运行本工具后重试"
				m.toast("解除互斥锁失败", "请以管理员身份重启 MsgArk", ui.ToastError)
			} else {
				m.multiStatus = fmt.Sprintf("操作完成：共关闭 %d 个互斥句柄，现在可以直接启动新的微信实例", totalClosed)
				m.toast("互斥锁已处理", fmt.Sprintf("已关闭 %d 个句柄", totalClosed), ui.ToastSuccess)
			}
		})
	}()
}

func (m *Model) renderMultiPage(theme gfx.Theme) {
	SectionHeader(theme, "微信多开工具", "通过解除运行中微信的互斥句柄实现免修改 DLL 多开，同时兼容 Weixin.exe (4.x) 与 WeChat.exe (3.x)")

	// Process overview KPI row
	closedProcs := 0
	for _, p := range m.procs {
		if p.MutexClosed {
			closedProcs++
		}
	}
	ui.Row().FillWidth().Gap(12).Children(func() {
		StatCard(theme, "运行中实例", strconv.Itoa(len(m.procs)), "Weixin.exe / WeChat.exe", gfx.RGB(59, 130, 246), gfx.RGB(37, 99, 235))
		StatCard(theme, "已解除互斥锁", strconv.Itoa(closedProcs), "可安全多开", gfx.RGB(16, 185, 129), gfx.RGB(5, 150, 105))
		StatCard(theme, "超时保护", "120 ms", "防止 NtQueryObject 卡死", gfx.RGB(139, 92, 246), gfx.RGB(124, 58, 237))
	})

	// Running process table card
	CardSurface(theme, func() {
		ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).Gap(12).Children(func() {
			ui.Column().Grow(1).Gap(2).Children(func() {
				ui.Text("运行中的微信进程").Weight(gfx.WeightMedium)
				ui.Text(m.multiStatus).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
			})
			ui.Row().Gap(8).Shrink(0).Children(func() {
				rf := ui.Button("刷新进程").Outline()
				if m.procScanning {
					rf = ui.Button("刷新中...").Outline().Disabled(true)
				}
				if rf.Clicked() && !m.procScanning {
					m.startRefreshProcs()
				}
				ul := ui.Button("一键解除互斥锁").Primary()
				if m.procUnlocking {
					ul = ui.Button("正在解除...").Primary().Disabled(true)
				} else if len(m.procs) == 0 {
					ul = ul.Disabled(true)
				}
				if ul.Clicked() && !m.procUnlocking && len(m.procs) > 0 {
					m.startUnlockAllMutex()
				}
			})
		})

		if m.procUnlocking {
			frac := float32(-1)
			detail := fmt.Sprintf("正在处理 PID %d...", m.multiUnlockCurrentPID)
			if m.multiUnlockTotal > 0 {
				frac = float32(m.multiUnlockDone) / float32(m.multiUnlockTotal)
				detail = fmt.Sprintf("进度 %d / %d · 正在处理 PID %d（已启用 120ms 防卡死超时）",
					m.multiUnlockDone, m.multiUnlockTotal, m.multiUnlockCurrentPID)
			}
			ProgressRow(theme, "正在解除微信互斥锁...", detail, frac, nil)
		} else if m.procScanning {
			ProgressRow(theme, "正在扫描微信进程...", "正在枚举运行中的 Weixin.exe / WeChat.exe 实例...", -1, nil)
		}

		if len(m.procs) == 0 {
			EmptyState(theme, "未检测到运行中的微信", "请先启动微信后再点击「刷新进程」与「一键解除互斥锁」。")
		} else {
			rows := make(ui.TableRows, len(m.procs))
			for i, p := range m.procs {
				state := "待处理"
				if p.LastError != "" {
					state = "失败: " + p.LastError
				} else if p.MutexClosed {
					state = fmt.Sprintf("已解除 (%d)", p.ClosedCount)
				}
				rows[i] = []string{
					strconv.FormatUint(uint64(p.PID), 10),
					p.Name,
					state,
					p.ExePath,
				}
			}
			var ts ui.TableState
			tableH := m.winHeight - 430
			if tableH < 220 {
				tableH = 220
			}
			ui.Table(&ts, ui.TableSpec{
				Striped:     true,
				FitHeadings: true,
				Columns: []style.TableColumn{
					{Title: "PID", Width: 88, Alignment: style.TableAlignLeft},
					{Title: "进程名", Width: 130, Alignment: style.TableAlignLeft},
					{Title: "互斥锁状态", Width: 150, Alignment: style.TableAlignLeft},
					{Title: "可执行路径", Alignment: style.TableAlignLeft},
				},
				Source: &rows,
			}).FillWidth().Height(tableH)
		}
	})

	// Launch new instance card
	CardSurface(theme, func() {
		ui.Text("快速启动新实例").Weight(gfx.WeightMedium)
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.wxExePath, "微信程序路径", "Weixin.exe 或 WeChat.exe 的完整路径").Grow(1)
			if ui.Button("选择程序").Outline().Shrink(0).Clicked() {
				_ = openSingleFile("选择微信可执行文件", "Executable", "exe", func(path string) {
					m.wxExePath = path
				})
			}
			if ui.Button("启动新微信").Primary().Shrink(0).Clicked() {
				if err := multiinstance.LaunchInstance(m.wxExePath); err != nil {
					m.toast("启动失败", err.Error(), ui.ToastError)
				} else {
					m.toast("已发起启动", "若未弹出新登录窗口，请先点击「一键解除互斥锁」", ui.ToastSuccess)
					m.startRefreshProcs()
				}
			}
		})
		if len(m.wxExeCandidates) > 1 {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text("已探测到:").Muted().FontSize(theme.Metrics.FontSizeS)
				for i, c := range m.wxExeCandidates {
					ui.Key(fmt.Sprintf("wx_cand_%d", i))
					if ui.Button(c).Ghost().Clicked() {
						m.wxExePath = c
					}
				}
			})
		}
	})
}
