package uiapp

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"msgark/internal/multiinstance"
	"msgark/internal/patcher"
	"msgark/internal/storage"
	"msgark/internal/updater"
	"msgark/internal/winutil"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/desktop"
)

type NavPage int

const (
	PagePatcher NavPage = iota
	PageMulti
	PageStorage
	PageBackup
)

type patchLogEntry struct {
	Time string
	Text string
	Tone BadgeTone
}

// Model holds all UI state read and mutated on the window thread.
type Model struct {
	theme           gfx.Theme
	dark            bool
	active          NavPage
	isAdmin         bool
	elevating       bool
	relaunchAdminFn func() error
	exitFn          func(int)
	winWidth        float32
	winHeight       float32
	uiScale         float32
	delivery        *app.Delivery
	toaster         ui.Toaster

	// Build & updater metadata
	version            string
	githubRepo         string
	updateModalOpen    bool
	updateChecking     bool
	updateDownloading  bool
	updateDoneBytes    int64
	updateTotalBytes   int64
	updateHasNew       bool
	updateRelease      *updater.ReleaseInfo
	updateStatus       string
	availableRemoteBag *patcher.Bag
	remoteRuleSource   string
	trayAvailable      bool

	// One-time desktop shortcut prompt
	settingsPath      string
	settings          AppSettings
	shortcutModalOpen bool
	shortcutCreating  bool
	shortcutExistsFn  func() bool
	createShortcutFn  func() (string, error)

	// Shared patch rule bag
	bag            *patcher.Bag
	bagSource      string
	updatingRules  bool
	customRulePath string

	// Page 1: Anti-revoke patcher
	appKey            string
	appPaths          map[string]string
	pathInput         string
	inspection        patcher.InspectResult
	featureChecks     map[string]bool
	featureCheckBuf   []bool
	patching          bool
	patchingPhase     string
	confirmRestoreApp bool
	logs              []patchLogEntry

	// Page 2: Multi-instance
	procs                 []multiinstance.WeChatProcStatus
	procScanning          bool
	procUnlocking         bool
	multiUnlockDone       int
	multiUnlockTotal      int
	multiUnlockCurrentPID uint32
	wxExePath             string
	wxExeCandidates       []string
	multiStatus           string

	// Page 3: Storage cleanup & dedup
	accounts               []storage.AccountDir
	selectedAccount        int
	storageRoot            string
	storageTab             int
	scanningStorage        bool
	scanCancel             context.CancelFunc
	scanProgress           storage.ScanProgress
	scanReport             *storage.ScanReport
	dupFilter              string
	dupTable               ui.TableState
	dupTree                ui.TreeState
	dupSelection           ui.Selection
	dupCheckBuf            []bool
	dupHeaderCheck         bool
	dupFileChecks          [][]bool
	dupFilteredIdx         []int
	dupExpanded            map[int]bool
	dupSortCol             int
	dupSortDesc            bool
	dupInspectedGroup      int
	dupInspectedFile       int
	largeTree              ui.TreeState
	largeSelection         ui.Selection
	largeCheckBuf          []bool
	largeHeaderCheck       bool
	largeMinMB             int
	largeAgeFilter         int // 0=all, 1=6m, 2=1y, 3=2y
	largeTypeFilter        int // 0=all, 1=video, 2=doc, 3=archive, 4=installer, 5=other
	largeMoveByMonth       bool
	largeSortCol           int // 0=size, 1=time, 2=risk, 3=name
	largeSortDesc          bool
	largeFilter            string
	largeFilteredIdx       []int
	largeInspectedIdx      int
	previewCache           map[string]previewEntry
	previewLoading         map[string]bool
	previewModalOpen       bool
	previewModalEntry      storage.FileEntry
	previewModalExp        storage.FileExplanation
	previewModalLoading    bool
	previewModalBmp        gfx.Bitmap
	previewModalHasBmp     bool
	previewModalText       string
	previewModalNote       string
	previewModalSeq        uint64
	cleaning               bool
	cleanCancel            context.CancelFunc
	cleanProgress          storage.CleanProgress
	confirmHardDelete      bool
	confirmCleanCache      bool
	confirmSafetyGuide     bool
	confirmRecycleRisk     bool
	confirmWhitelist       bool
	confirmCleanMonth      bool
	cleanMonthTarget       storage.MonthStat
	selectedMonth          string
	monthCatFilter         int // 0=all, 1=files, 2=images, 3=videos, 4=other
	monthFilter            string
	monthSortCol           int // 0=size, 1=time, 2=name, 3=risk
	monthSortDesc          bool
	monthTree              ui.TreeState
	monthSelection         ui.Selection
	monthCheckBuf          []bool
	monthHeaderCheck       bool
	monthFilteredIdx       []int
	monthInspectedIdx      int
	confirmDeleteAccount   bool
	deleteAccountTarget    storage.AccountDir
	deleteAccountWXRunning bool
	deletingAccount        bool
	keepOldest             bool
	storageStatus          string

	// Page 4: Incremental backup & restore
	backupAccountIdx     int
	backupSrc            string
	backupDst            string
	backupScope          storage.BackupScope
	backupManifest       *storage.BackupManifest
	backupDiff           *storage.BackupDiff
	backupDiffing        bool
	backupDiffStatus     string
	backupVerify         *storage.VerifyResult
	backupVerifying      bool
	backingUp            bool
	backupCancel         context.CancelFunc
	backupProgress       storage.BackupProgress
	backupLastMsg        string
	confirmBackupRestore bool
	restoreOverwrite     bool
}

// NewModel creates a ready-to-use Model with default build metadata.
func NewModel() *Model {
	return NewModelWithBuild("v1.0.0", "")
}

// NewModelWithBuild creates a Model initialized with version and GitHub repository slug.
func NewModelWithBuild(version, githubRepo string) *Model {
	if strings.TrimSpace(version) == "" {
		version = "v1.0.0"
	}
	m := &Model{
		active:            PagePatcher,
		isAdmin:           winutil.IsAdmin(),
		relaunchAdminFn:   winutil.RelaunchAsAdmin,
		exitFn:            os.Exit,
		settingsPath:      DefaultSettingsPath(),
		shortcutExistsFn:  winutil.DesktopShortcutExists,
		createShortcutFn:  winutil.CreateDesktopShortcut,
		winWidth:          1080,
		winHeight:         720,
		uiScale:           1.0,
		version:           strings.TrimSpace(version),
		githubRepo:        strings.TrimSpace(githubRepo),
		appKey:            "Weixin",
		appPaths:          make(map[string]string),
		featureChecks:     make(map[string]bool),
		dupExpanded:       make(map[int]bool),
		dupSortCol:        5, // 可释放空间
		dupSortDesc:       true,
		dupInspectedGroup: -1,
		dupInspectedFile:  -1,
		largeMinMB:        5,
		largeSortCol:      0,
		largeSortDesc:     true,
		largeInspectedIdx: -1,
		monthSortCol:      0,
		monthSortDesc:     true,
		monthInspectedIdx: -1,
		previewCache:      make(map[string]previewEntry),
		previewLoading:    make(map[string]bool),
		bagSource:         "内置合并规则（2.2 + 2.1）",
		backupScope:       storage.ScopeAll,
		restoreOverwrite:  true,
	}
	m.settings = LoadSettings(m.settingsPath)
	if !m.settings.ShortcutPrompted && !m.shortcutExistsFn() {
		m.shortcutModalOpen = true
	}
	m.dupTable.Selection = &m.dupSelection
	m.applyTheme()

	bag, src, err := patcher.LoadInitialBag()
	if err != nil {
		m.addLog(fmt.Sprintf("加载内置规则失败: %v", err), ToneDanger)
		m.bag = &patcher.Bag{Apps: map[string]*patcher.AppConfig{}}
	} else {
		m.bag = bag
		m.bagSource = src
		m.addLog(fmt.Sprintf("已加载规则（%s，版本 %d）", src, bag.PatchVersion), ToneSuccess)
	}

	// Detect install paths once at startup (fast registry + local stat).
	for _, spec := range patcher.SupportedApps {
		if p := patcher.FindInstallPath(spec.Key, m.bag.Apps[spec.Key]); p != "" {
			m.appPaths[spec.Key] = p
		}
	}
	m.pathInput = m.appPaths[m.appKey]
	m.inspectCurrentApp()

	// Detect WeChat executable candidates for multi-instance launcher.
	m.wxExeCandidates = multiinstance.AutoFindWeChatExecutables(m.bag)
	if len(m.wxExeCandidates) > 0 {
		m.wxExePath = m.wxExeCandidates[0]
	}

	// Discover WeChat 3.x / 4.x account folders.
	m.accounts = storage.DiscoverAccounts()
	if len(m.accounts) > 0 {
		m.storageRoot = m.accounts[0].Path
		m.backupSrc = m.accounts[0].Path
	}

	m.refreshProcessesSync()
	return m
}

func (m *Model) applyTheme() {
	t := gfx.LightTheme()
	if m.dark {
		t = gfx.DarkTheme()
	}
	// Clean WeChat-inspired emerald primary accent
	if m.dark {
		t.Primary = gfx.RGB(34, 197, 94)
		t.PrimaryForeground = gfx.RGB(10, 20, 14)
	} else {
		t.Primary = gfx.RGB(7, 193, 96)
		t.PrimaryForeground = gfx.RGB(255, 255, 255)
	}
	t.Ring = t.Primary
	scale := m.uiScale
	if scale <= 0 {
		scale = 1.0
	}
	t = t.WithTextScale(scale).WithControlHeight(float32(math.Round(float64(32 * scale))))
	m.theme = t
}

func (m *Model) onResize(size gfx.Size) {
	if size.Width <= 0 || size.Height <= 0 {
		return
	}
	m.winWidth = size.Width
	m.winHeight = size.Height
	scale := float32(1.0)
	if size.Width > 1200 {
		scale = 1.0 + (size.Width-1200)/2400.0
		if scale > 1.25 {
			scale = 1.25
		}
	}
	// Quantize to 0.02 steps to prevent churn during live drags.
	scale = float32(math.Round(float64(scale)*50) / 50)
	if math.Abs(float64(scale-m.uiScale)) >= 0.015 {
		m.uiScale = scale
		m.applyTheme()
	}
}

func (m *Model) markShortcutPrompted() {
	if m.settings.ShortcutPrompted {
		return
	}
	m.settings.ShortcutPrompted = true
	_ = SaveSettings(m.settingsPath, m.settings)
}

func (m *Model) confirmCreateShortcut() {
	if m.shortcutCreating {
		return
	}
	m.shortcutCreating = true
	m.shortcutModalOpen = false
	m.markShortcutPrompted()
	createFn := m.createShortcutFn
	if createFn == nil {
		createFn = winutil.CreateDesktopShortcut
	}
	go func() {
		lnkPath, err := createFn()
		m.post(func() {
			m.shortcutCreating = false
			if err != nil {
				m.toast("创建快捷方式失败", err.Error(), ui.ToastError)
				return
			}
			m.toast("已创建桌面快捷方式", lnkPath, ui.ToastSuccess)
		})
	}()
}

func (m *Model) triggerElevation() {
	if m.elevating {
		return
	}
	m.elevating = true
	relaunch := m.relaunchAdminFn
	if relaunch == nil {
		relaunch = winutil.RelaunchAsAdmin
	}
	exitFn := m.exitFn
	if exitFn == nil {
		exitFn = os.Exit
	}
	go func() {
		err := relaunch()
		if err == nil {
			exitFn(0)
			return
		}
		m.post(func() {
			m.elevating = false
			m.toast("已取消提权", "如需修改 Program Files 下的文件，请重新点击提权", ui.ToastInfo)
		})
	}()
}

func (m *Model) post(fn func()) {
	if m.delivery != nil {
		if !m.delivery.Post(fn) {
			return
		}
		return
	}
	fn()
}

func (m *Model) toast(title, desc string, kind ui.ToastKind) {
	m.toaster.Show(title, desc, kind)
}

func (m *Model) saveSettings() {
	_ = SaveSettings(m.settingsPath, m.settings)
}

// SetTrayAvailable records whether a native system tray icon is active.
func (m *Model) SetTrayAvailable(ok bool) {
	m.trayAvailable = ok
}

// CloseToTrayEnabled reports whether closing the main window should hide it to the tray.
func (m *Model) CloseToTrayEnabled() bool {
	return m.settings.CloseToTray
}

// ToggleCloseToTray toggles minimize-to-tray preference and persists it.
func (m *Model) ToggleCloseToTray() {
	m.settings.CloseToTray = !m.settings.CloseToTray
	m.saveSettings()
}

// ToastFromTray safely displays a toast notification from a tray menu callback or background worker.
func (m *Model) ToastFromTray(title, desc string, kind ui.ToastKind) {
	m.post(func() {
		m.toaster.Show(title, desc, kind)
	})
}

// DefaultWeChatExe returns the first auto-detected WeChat/Weixin executable path.
func (m *Model) DefaultWeChatExe() string {
	return m.wxExePath
}

// StartQuietRuleCheck checks remote patch.json once in the background without blocking or nagging on errors.
func (m *Model) StartQuietRuleCheck() {
	if !m.settings.AutoCheckRules || m.bag == nil {
		return
	}
	current := m.bag.Clone()
	curVer := current.PatchVersion
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		merged, srcURL, err := patcher.FetchRemotePatch(ctx, current)
		if err != nil || merged == nil || merged.PatchVersion <= curVer {
			return
		}
		m.post(func() {
			m.availableRemoteBag = merged
			m.remoteRuleSource = srcURL
			m.addLog(fmt.Sprintf("检测到新规则库版本 %d，可在补丁页一键应用", merged.PatchVersion), ToneSuccess)
			m.toast("发现新补丁规则", fmt.Sprintf("规则版本 %d 可更新（当前 %d）", merged.PatchVersion, curVer), ui.ToastInfo)
		})
	}()
}

// ApplyAvailableRemoteRules applies the previously detected newer remote rule bag.
func (m *Model) ApplyAvailableRemoteRules() {
	if m.availableRemoteBag == nil {
		return
	}
	m.bag = m.availableRemoteBag
	m.bagSource = fmt.Sprintf("在线更新（%s）", m.remoteRuleSource)
	_ = patcher.SaveCachedBag(m.bag)
	m.addLog(fmt.Sprintf("已应用新规则版本 %d", m.bag.PatchVersion), ToneSuccess)
	m.toast("规则库已更新", fmt.Sprintf("当前规则版本 %d", m.bag.PatchVersion), ui.ToastSuccess)
	m.availableRemoteBag = nil
	m.inspectCurrentApp()
}

func (m *Model) addLog(text string, tone BadgeTone) {
	entry := patchLogEntry{
		Time: time.Now().Format("15:04:05"),
		Text: text,
		Tone: tone,
	}
	m.logs = append([]patchLogEntry{entry}, m.logs...)
	if len(m.logs) > 30 {
		m.logs = m.logs[:30]
	}
}

func (m *Model) refreshProcessesSync() {
	procs, err := multiinstance.ListWeChatProcesses()
	if err != nil {
		m.multiStatus = fmt.Sprintf("读取进程失败: %v", err)
		return
	}
	m.procs = procs
	if len(procs) == 0 {
		m.multiStatus = "当前没有运行中的微信进程"
	} else {
		m.multiStatus = fmt.Sprintf("检测到 %d 个运行中的微信进程", len(procs))
	}
}

func (m *Model) pickFolder(title string, onPicked func(string)) {
	go func() {
		dir, err := winutil.PickFolder(title)
		m.post(func() {
			if err != nil {
				m.toast("选择目录失败", err.Error(), ui.ToastError)
				return
			}
			if dir != "" {
				onPicked(dir)
			}
		})
	}()
}

func (m *Model) startCheckUpdate() {
	if m.updateChecking || m.updateDownloading {
		return
	}
	repo := strings.TrimSpace(m.githubRepo)
	if repo == "" {
		m.updateStatus = "请先填写 GitHub 仓库路径（例如 你的用户名/MsgArk）"
		return
	}
	curVer := m.version
	m.updateChecking = true
	m.updateHasNew = false
	m.updateRelease = nil
	m.updateStatus = "正在查询 GitHub Releases..."
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		rel, hasNew, err := updater.CheckLatest(ctx, repo, curVer)
		m.post(func() {
			m.updateChecking = false
			if err != nil {
				m.updateStatus = err.Error()
				return
			}
			m.updateRelease = rel
			m.updateHasNew = hasNew
			if hasNew {
				m.updateStatus = fmt.Sprintf("发现新版本 %s（当前 %s）", rel.TagName, curVer)
			} else {
				m.updateStatus = fmt.Sprintf("当前已是最新版本（%s）", curVer)
			}
		})
	}()
}

func (m *Model) startDownloadUpdate() {
	if m.updateDownloading || m.updateRelease == nil {
		return
	}
	rel := m.updateRelease
	m.updateDownloading = true
	m.updateDoneBytes = 0
	m.updateTotalBytes = 0
	m.updateStatus = "正在下载新版安装包并校验 SHA-256..."
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		err := updater.DownloadAndApply(ctx, rel, func(done, total int64) {
			m.post(func() {
				m.updateDoneBytes = done
				m.updateTotalBytes = total
			})
		})
		if err != nil {
			m.post(func() {
				m.updateDownloading = false
				m.updateStatus = "更新失败：" + err.Error()
				m.toast("更新失败", err.Error(), ui.ToastError)
			})
			return
		}
		exitFn := m.exitFn
		if exitFn == nil {
			exitFn = os.Exit
		}
		exitFn(0)
	}()
}

// NewConfig builds the Viva app.Config bound to the given Model and Delivery.
func NewConfig(m *Model, delivery *app.Delivery) app.Config {
	m.delivery = delivery
	page := ui.NewPage(ui.PageConfig{
		View:             m.Page,
		Theme:            &m.theme,
		EllipsisTooltips: true,
	})
	return desktop.Configure(page, app.Config{
		Title:     "MsgArk 信舟 — 防撤回 · 多开 · 聊天数据管理",
		Icon:      BuildWindowIcon(256),
		Width:     1080,
		Height:    720,
		MinWidth:  880,
		MinHeight: 580,
		OnResize:  m.onResize,
		Delivery:  delivery,
	})
}

// Page declares the full application screen.
func (m *Model) Page() {
	theme := m.theme
	pad := float32(24)
	if m.winWidth >= 1440 {
		pad = 28
	}
	ui.Row().Fill().Background(theme.Background).Children(func() {
		m.renderSidebar(theme)
		ui.Row().Width(1).FillHeight().Background(theme.Border).Shrink(0)
		ui.Column().Grow(1).FillHeight().Children(func() {
			m.renderPinnedProgress(theme, pad)
			ui.Scroll().Grow(1).FillWidth().Scrollbars().Children(func() {
				ui.Column().FillWidth().Pad(pad).Gap(16).Children(func() {
					if !m.isAdmin && (m.active == PagePatcher || m.active == PageMulti) {
						elevateLabel := "管理员重启"
						if m.elevating {
							elevateLabel = "提权中..."
						}
						NoticeBannerState(
							theme,
							ToneWarning,
							"当前为普通权限：修改 Program Files 下的 DLL 或解除其他进程互斥锁时可能需要管理员权限。",
							elevateLabel,
							m.elevating,
							m.triggerElevation,
						)
					}
					switch m.active {
					case PagePatcher:
						m.renderPatcherPage(theme)
					case PageMulti:
						m.renderMultiPage(theme)
					case PageStorage:
						m.renderStoragePage(theme)
					case PageBackup:
						m.renderBackupPage(theme)
					}
				})
			})
		})
	})

	// Modals declared once at root so Escape/scrim always work cleanly.
	m.renderModals(theme)

	// Toasts painted last over everything.
	ui.Toasts(&m.toaster)
}

func (m *Model) renderPinnedProgress(theme gfx.Theme, pad float32) {
	if !m.cleaning && !m.deletingAccount {
		return
	}
	ui.Column().FillWidth().PadX(pad).PadY(10).Background(theme.Card).Children(func() {
		if m.cleaning {
			phase := m.cleanProgress.Phase
			if phase == "" {
				phase = "正在处理文件..."
			}
			frac := float32(-1)
			detail := "正在准备处理..."
			if m.cleanProgress.Total > 0 {
				frac = float32(m.cleanProgress.Done) / float32(m.cleanProgress.Total)
				if frac > 1 {
					frac = 1
				}
				detail = fmt.Sprintf("%d / %d (%.0f%%) · 已处理 %s",
					m.cleanProgress.Done, m.cleanProgress.Total, frac*100, storage.FormatBytes(m.cleanProgress.Freed))
				if m.cleanProgress.CurrentFile != "" {
					detail += " · " + m.cleanProgress.CurrentFile
				}
			}
			var cancelFn func()
			if m.cleanCancel != nil {
				cancelFn = func() {
					if m.cleanCancel != nil {
						m.cleanCancel()
					}
				}
			}
			ProgressRow(theme, phase, detail, frac, cancelFn)
			return
		}
		ProgressRow(
			theme,
			"正在将账号目录移入回收站...",
			fmt.Sprintf("%s（文件较多时可能需要数十秒，请耐心等待）", m.deleteAccountTarget.DisplayName),
			-1,
			nil,
		)
	})
	ui.Row().FillWidth().Height(1).Background(theme.Border).Shrink(0)
}

func (m *Model) renderSidebar(theme gfx.Theme) {
	scale := m.uiScale
	if scale <= 0 {
		scale = 1.0
	}
	sidebarW := float32(math.Round(float64(220 * scale)))
	badgeSize := float32(math.Round(float64(36 * scale)))
	ui.Column().Width(sidebarW).FillHeight().Shrink(0).Pad(16).Gap(12).
		Background(theme.Card).
		Children(func() {
			// Brand header
			ui.Column().FillWidth().Gap(4).PadX(4).PadY(4).Children(func() {
				ui.Row().Items(ui.Center).Gap(10).Children(func() {
					ui.Image(BrandBitmap()).Size(badgeSize, badgeSize).Radius(8).Shrink(0)
					ui.Column().Gap(1).Children(func() {
						ui.Text("MsgArk").FontSize(theme.Metrics.ScaledText(18)).Weight(gfx.WeightSemibold)
						ui.Text("信舟").Muted().FontSize(theme.Metrics.FontSizeS)
					})
				})
				ui.Text("消息守护与数据方舟").Muted().FontSize(theme.Metrics.FontSizeS)
			})

			ui.Divider()

			// Nav links
			ui.Column().FillWidth().Gap(4).Grow(1).Children(func() {
				if NavItem(theme, "nav_patch", "防撤回补丁", "微信 / QQ / TIM", m.active == PagePatcher).Clicked() {
					m.active = PagePatcher
				}
				if NavItem(theme, "nav_multi", "微信多开", "互斥锁解除与启动", m.active == PageMulti).Clicked() {
					m.active = PageMulti
					m.refreshProcessesSync()
				}
				if NavItem(theme, "nav_storage", "清理与去重", "缓存 / 重复文件", m.active == PageStorage).Clicked() {
					m.active = PageStorage
				}
				if NavItem(theme, "nav_backup", "增量备份", "整库与附件归档", m.active == PageBackup).Clicked() {
					m.active = PageBackup
					m.refreshBackupManifest()
				}
			})

			ui.Divider()

			// Bottom status & theme toggle
			ui.Column().FillWidth().Gap(8).Children(func() {
				ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).PadX(4).Children(func() {
					ui.Text("运行权限").Muted().FontSize(theme.Metrics.FontSizeS)
					if m.isAdmin {
						Badge(theme, ToneSuccess, "管理员")
					} else {
						Badge(theme, ToneWarning, "普通用户")
					}
				})
				ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).PadX(4).Children(func() {
					ui.Text("界面主题").Muted().FontSize(theme.Metrics.FontSizeS)
					toggleLabel := "深色"
					if m.dark {
						toggleLabel = "浅色"
					}
					if ui.Button(toggleLabel).Outline().Shrink(0).Clicked() {
						m.dark = !m.dark
						m.applyTheme()
					}
				})
				ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).PadX(4).Children(func() {
					ui.Text(m.version).Muted().FontSize(theme.Metrics.FontSizeS)
					if ui.Button("检查更新").Ghost().Shrink(0).Clicked() {
						m.updateModalOpen = true
						if m.githubRepo != "" && m.updateRelease == nil && !m.updateChecking {
							m.startCheckUpdate()
						}
					}
				})
				if m.trayAvailable {
					ui.Row().FillWidth().Items(ui.Center).Justify(ui.Between).PadX(4).Children(func() {
						if ui.Checkbox(&m.settings.CloseToTray, "关闭到托盘").Changed() {
							m.saveSettings()
						}
					})
				}
				if m.bag != nil {
					ui.Text(fmt.Sprintf("规则版本 %d", m.bag.PatchVersion)).Muted().FontSize(theme.Metrics.FontSizeS).PadX(4).Ellipsis()
				}
			})
		})
}

func (m *Model) renderModals(theme gfx.Theme) {
	ui.Modal(&m.confirmRestoreApp, "确认还原备份", ui.ModalSpec{
		Description: "将使用 .h.bak 备份文件覆盖当前目标程序文件，请确认目标软件已完全退出。",
		Width:       440,
	}, func() {
		ui.Text(fmt.Sprintf("应用：%s", m.appKey)).Weight(gfx.WeightMedium)
		ui.Paragraph(m.pathInput, 3).Muted().FontSize(theme.Metrics.FontSizeS)
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmRestoreApp = false
		}
		if ui.Button("确认还原").Primary().Clicked() {
			m.confirmRestoreApp = false
			m.startRestoreApp()
		}
	})

	ui.Modal(&m.confirmCleanCache, "确认清理缓存", ui.ModalSpec{
		Description: "缓存文件将被移入 Windows 回收站（不含聊天数据库），可随时从回收站恢复。",
		Width:       440,
	}, func() {
		if m.scanReport != nil {
			ui.Text(fmt.Sprintf("共 %d 个缓存文件，预计释放 %s", len(m.scanReport.CacheFiles), storage.FormatBytes(m.scanReport.CacheBytes))).Weight(gfx.WeightMedium)
		}
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmCleanCache = false
		}
		if ui.Button("移入回收站").Primary().Clicked() {
			m.confirmCleanCache = false
			m.startCleanCache()
		}
	})

	ui.Modal(&m.confirmWhitelist, "白名单管理（扫描时跳过）", ui.ModalSpec{
		Description: "白名单中的文件或目录不会出现在「重复文件去重」与「大文件专清」列表中。",
		Width:       520,
	}, func() {
		if len(m.settings.Whitelist) == 0 {
			EmptyState(theme, "白名单为空", "在重复文件副本行或大文件列表点击「忽略」即可加入白名单。")
			return
		}
		ui.Scroll().FillWidth().Height(220).Scrollbars().Children(func() {
			ui.Column().FillWidth().Gap(6).Children(func() {
				for i, rule := range m.settings.Whitelist {
					ui.Key(fmt.Sprintf("wl_%d", i))
					ui.Row().FillWidth().PadX(8).PadY(6).Gap(8).Items(ui.Center).
						Radius(theme.Metrics.RadiusControl).
						Background(theme.Muted.WithAlpha(0.45)).
						Children(func() {
							ui.Text(rule).Grow(1).Ellipsis().FontSize(theme.Metrics.FontSizeS)
							idx := i
							if ui.Button("移除").Ghost().Shrink(0).Clicked() {
								m.settings.RemoveWhitelist(idx)
								m.saveSettings()
							}
						})
				}
			})
		})
	}, func() {
		if len(m.settings.Whitelist) > 0 {
			if ui.Button("清空全部").Ghost().Clicked() {
				m.settings.Whitelist = nil
				m.saveSettings()
			}
		}
		if ui.Button("完成").Primary().Clicked() {
			m.confirmWhitelist = false
		}
	})

	ui.Modal(&m.confirmCleanMonth, "确认清理该月份文件", ui.ModalSpec{
		Description: "仅将该月份的非数据库文件（图片/视频/文档等）移入 Windows 回收站，聊天数据库始终受保护。",
		Width:       460,
	}, func() {
		ui.Text(fmt.Sprintf("目标月份：%s", m.cleanMonthTarget.Month)).Weight(gfx.WeightMedium)
		ui.Text(fmt.Sprintf("预计处理 %d 个文件，释放 %s", m.cleanMonthTarget.Count, storage.FormatBytes(m.cleanMonthTarget.Bytes))).Muted().FontSize(theme.Metrics.FontSizeS)
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmCleanMonth = false
		}
		if ui.Button("移入回收站").Danger().Clicked() {
			m.confirmCleanMonth = false
			m.startCleanMonth(m.cleanMonthTarget)
		}
	})

	ui.Modal(&m.confirmSafetyGuide, "微信文件清理安全说明", ui.ModalSpec{
		Description: "不同目录的文件对微信影响不同，清理前请参考以下风险分级：",
		Width:       560,
	}, func() {
		ui.Column().FillWidth().Gap(10).Children(func() {
			NoticeBanner(theme, ToneSuccess,
				"【低风险 · 可安全清理】cache / temp / log / apm_record / *.tmp 等缓存与诊断日志。删除后微信在需要时会自动重建，不影响聊天记录。",
				"", nil)
			NoticeBanner(theme, ToneWarning,
				"【中风险 · 推荐硬链接去重】msg\\file（PDF/Office/压缩包/视频）及 msg\\attach\\...\\Img（*.dat 加密图片、*_t.dat 缩略图）。直接删除副本会导致其他会话点击文件失效或图片裂图；使用「硬链接去重」可既释放空间又保留所有聊天引用！",
				"", nil)
			NoticeBanner(theme, ToneDanger,
				"【高风险 · 严禁或谨慎删除】db_storage（聊天数据库，程序已自动隔离保护）、business\\migrate（微信 4.x 迁移中转副本）、config / resource / applet / all_users（内部配置与小程序资源）。误删可能导致聊天记录丢失或微信异常。",
				"", nil)
			ui.Paragraph("小技巧：点击列表中的任意一行可展开全部副本，通过每行勾选框自由决定清理哪些副本（勾选删除、不勾保留），或点击「定位」「预览」查看文件。", 2).Muted().FontSize(theme.Metrics.FontSizeS)
		})
	}, func() {
		if ui.Button("我知道了").Primary().Clicked() {
			m.confirmSafetyGuide = false
		}
	})

	ui.Modal(&m.confirmRecycleRisk, "风险提示：包含需谨慎清理的文件", ui.ModalSpec{
		Description: "您勾选的待清理文件中包含「高风险目录」、「微信加密图片/缩略图 (.dat)」或整组全选，直接移入回收站可能影响微信正常查看。",
		Width:       520,
	}, func() {
		_, _, allCheckedGroups, highCnt, encCnt, _ := m.selectedDupStats()
		ui.Column().FillWidth().Gap(6).Children(func() {
			if allCheckedGroups > 0 {
				ui.Paragraph(fmt.Sprintf("• 有 %d 组勾选了全部副本，删除后将不保留任何副本", allCheckedGroups), 3).FillWidth().Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
			}
			if highCnt > 0 {
				ui.Paragraph(fmt.Sprintf("• 含 %d 个高风险文件（如 business\\migrate 迁移中转目录或内部资源）", highCnt), 3).FillWidth().Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
			}
			if encCnt > 0 {
				ui.Paragraph(fmt.Sprintf("• 含 %d 个微信加密图片/缩略图（.dat / _t.dat），删除副本可能导致对应会话裂图", encCnt), 3).FillWidth().Color(theme.WarningColor()).FontSize(theme.Metrics.FontSizeS)
			}
			ui.Paragraph("强烈建议改用「硬链接去重」（每组至少保留 1 份不勾选）：只占用 1 份物理磁盘空间，同时保留所有路径让微信正常读取。", 3).FillWidth().Muted().FontSize(theme.Metrics.FontSizeS)
		})
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmRecycleRisk = false
		}
		if ui.Button("仍移入回收站").Danger().Clicked() {
			m.confirmRecycleRisk = false
			m.startDupCleanup("recycle")
		}
		if ui.Button("改用硬链接去重（推荐）").Primary().Clicked() {
			m.confirmRecycleRisk = false
			m.startDupCleanup("hardlink")
		}
	})

	ui.Modal(&m.confirmDeleteAccount, "彻底删除该账号全部记录", ui.ModalSpec{
		Description: "该账号目录内的全部聊天数据库、图片、视频和接收文件将被整体移入 Windows 回收站（可从回收站恢复）。",
		Width:       480,
	}, func() {
		ui.Text("目标账号：" + m.deleteAccountTarget.DisplayName).Weight(gfx.WeightMedium)
		ui.Paragraph("目录路径："+m.deleteAccountTarget.Path, 3).Muted().FontSize(theme.Metrics.FontSizeS)
		if m.deleteAccountWXRunning {
			NoticeBanner(theme, ToneDanger, "检测到微信正在运行！请先完全退出微信再删除，否则正在使用的数据库文件会被占用导致删除失败。", "", nil)
		}
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmDeleteAccount = false
		}
		delBtn := ui.Button("确认移入回收站").Danger()
		if m.deletingAccount {
			delBtn = delBtn.Disabled(true)
		}
		if delBtn.Clicked() && !m.deletingAccount {
			m.confirmDeleteAccount = false
			m.startDeleteAccount()
		}
	})

	ui.Modal(&m.confirmHardDelete, "确认彻底删除重复文件", ui.ModalSpec{
		Description: "彻底删除不会经过回收站，仅删除已勾选的文件（未勾选的保留），删除后无法恢复。",
		Width:       460,
	}, func() {
		fileCnt, groupCnt, allCheckedGroups, _, _, bytesSum := m.selectedDupStats()
		ui.Column().FillWidth().Gap(6).Children(func() {
			ui.Paragraph(fmt.Sprintf("即将彻底删除 %d 组中的 %d 个已勾选文件，释放 %s。", groupCnt, fileCnt, storage.FormatBytes(bytesSum)), 3).FillWidth().Weight(gfx.WeightMedium)
			if allCheckedGroups > 0 {
				ui.Paragraph(fmt.Sprintf("警告：有 %d 组勾选了全部副本，删除后将不保留任何副本！", allCheckedGroups), 3).FillWidth().Color(theme.Danger).FontSize(theme.Metrics.FontSizeS)
			}
		})
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmHardDelete = false
		}
		if ui.Button("确认删除").Danger().Clicked() {
			m.confirmHardDelete = false
			m.startDupCleanup("permanent")
		}
	})

	wasShortcutOpen := m.shortcutModalOpen
	ui.Modal(&m.shortcutModalOpen, "创建桌面快捷方式", ui.ModalSpec{
		Description: "首次使用 MsgArk（信舟），是否为您在桌面创建一个快捷方式方便下次打开？（仅提醒这一次）",
		Width:       440,
	}, func() {
		ui.Text("快捷方式名称：MsgArk 信舟").Weight(gfx.WeightMedium)
		ui.Text("位置：当前用户桌面，图标自动使用程序内置图标。").Muted().FontSize(theme.Metrics.FontSizeS)
	}, func() {
		if ui.Button("暂不创建").Outline().Clicked() {
			m.shortcutModalOpen = false
			m.markShortcutPrompted()
		}
		if ui.Button("创建快捷方式").Primary().Clicked() {
			m.confirmCreateShortcut()
		}
	})
	if wasShortcutOpen && !m.shortcutModalOpen && !m.settings.ShortcutPrompted {
		m.markShortcutPrompted()
	}

	ui.Modal(&m.updateModalOpen, "检查软件更新", ui.ModalSpec{
		Description: "从 GitHub Releases 检查最新版本，下载后校验 SHA-256 并自动替换重启。",
		Width:       480,
	}, func() {
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text("当前版本").Muted().FontSize(theme.Metrics.FontSizeS).Shrink(0)
			Badge(theme, ToneAccent, m.version)
		})
		ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.TextField(&m.githubRepo, "GitHub 仓库", "格式：owner/MsgArk").Grow(1)
			chk := ui.Button("检查").Outline().Shrink(0)
			if m.updateChecking {
				chk = ui.Button("检查中...").Outline().Shrink(0).Disabled(true)
			} else if m.updateDownloading {
				chk = chk.Disabled(true)
			}
			if chk.Clicked() && !m.updateChecking && !m.updateDownloading {
				m.startCheckUpdate()
			}
		})
		if m.updateChecking {
			ProgressRow(theme, "正在检查新版本...", "正在连接 GitHub Releases...", -1, nil)
		}
		if m.updateStatus != "" && !m.updateChecking {
			ui.Paragraph(m.updateStatus, 3).FillWidth().FontSize(theme.Metrics.FontSizeS).Muted()
		}
		if m.updateRelease != nil && m.updateRelease.Body != "" {
			ui.Column().FillWidth().Pad(12).Gap(4).Radius(theme.Metrics.RadiusControl).Background(theme.Muted.WithAlpha(0.5)).Children(func() {
				ui.Text("更新说明 (" + m.updateRelease.TagName + ")").Weight(gfx.WeightMedium).FontSize(theme.Metrics.FontSizeS)
				ui.Paragraph(m.updateRelease.Body, 5).FillWidth().FontSize(theme.Metrics.FontSizeS).Muted()
			})
		}
		if m.updateDownloading {
			frac := float32(-1)
			detail := fmt.Sprintf("已下载 %s...", storage.FormatBytes(m.updateDoneBytes))
			if m.updateTotalBytes > 0 {
				frac = float32(m.updateDoneBytes) / float32(m.updateTotalBytes)
				if frac > 1 {
					frac = 1
				}
				detail = fmt.Sprintf("已下载 %s / %s (%.0f%%)",
					storage.FormatBytes(m.updateDoneBytes), storage.FormatBytes(m.updateTotalBytes), frac*100)
			}
			ProgressRow(theme, "正在下载更新...", detail, frac, nil)
		}
	}, func() {
		if m.updateRelease != nil && m.updateRelease.HTMLURL != "" {
			if ui.Button("打开发布页").Ghost().Clicked() {
				_ = winutil.OpenURL(m.updateRelease.HTMLURL)
			}
		}
		if ui.Button("关闭").Outline().Clicked() {
			m.updateModalOpen = false
		}
		if m.updateHasNew && m.updateRelease != nil && m.updateRelease.DownloadURL != "" {
			dl := ui.Button("下载并自动更新").Primary()
			if m.updateDownloading {
				dl = ui.Button("下载中...").Primary().Disabled(true)
			}
			if dl.Clicked() && !m.updateDownloading {
				m.startDownloadUpdate()
			}
		}
	})

	ui.Modal(&m.previewModalOpen, "文件预览", ui.ModalSpec{
		Description: m.previewModalEntry.Name,
		Width:       660,
	}, func() {
		fe := m.previewModalEntry
		exp := m.previewModalExp
		ui.Column().FillWidth().Gap(10).Children(func() {
			ui.Row().FillWidth().Gap(8).Items(ui.Center).Children(func() {
				Badge(theme, riskTone(exp.Risk), exp.Risk.Label())
				Badge(theme, ToneNeutral, exp.TypeLabel)
				ui.Text(storage.FormatBytes(fe.Size)).FontSize(theme.Metrics.FontSizeS).Weight(gfx.WeightMedium).Shrink(0)
				ui.Text("修改时间 " + fe.ModTime.Format("2006-01-02 15:04:05")).Muted().FontSize(theme.Metrics.FontSizeS).Ellipsis()
			})

			ui.Column().FillWidth().Pad(12).Gap(8).Items(ui.Center).
				Radius(theme.Metrics.RadiusControl).
				Background(theme.Muted.WithAlpha(0.35)).
				Border(1, theme.Border).
				Children(func() {
					switch {
					case m.previewModalLoading:
						ui.Row().PadY(40).Gap(8).Items(ui.Center).Children(func() {
							ui.Spinner()
							ui.Text("正在解码预览内容...").Muted().FontSize(theme.Metrics.FontSizeS)
						})
					case m.previewModalHasBmp:
						bw := float32(m.previewModalBmp.Width)
						bh := float32(m.previewModalBmp.Height)
						dispW, dispH := bw, bh
						if dispW <= 0 || dispH <= 0 {
							dispW, dispH = 240, 240
						} else {
							const maxW float32 = 560
							const maxH float32 = 340
							ratio := float32(1.0)
							if dispW > maxW {
								ratio = maxW / dispW
							}
							if dispH*ratio > maxH {
								ratio = maxH / dispH
							}
							dispW = float32(math.Round(float64(dispW * ratio)))
							dispH = float32(math.Round(float64(dispH * ratio)))
							if dispW < 1 {
								dispW = 1
							}
							if dispH < 1 {
								dispH = 1
							}
						}
						ui.Image(m.previewModalBmp).Size(dispW, dispH).Radius(6)
						if m.previewModalNote != "" {
							ui.Paragraph(m.previewModalNote, 2).FillWidth().TextCenter().Muted().FontSize(theme.Metrics.FontSizeS)
						}
					case m.previewModalText != "":
						ui.Scroll().FillWidth().Height(240).Scrollbars().Children(func() {
							ui.Column().FillWidth().Pad(4).Children(func() {
								ui.Paragraph(m.previewModalText, 0).FontSize(theme.Metrics.FontSizeS)
							})
						})
						if m.previewModalNote != "" {
							ui.Paragraph(m.previewModalNote, 2).FillWidth().TextCenter().Muted().FontSize(theme.Metrics.FontSizeS)
						}
					default:
						ui.Column().FillWidth().PadY(28).PadX(12).Children(func() {
							ui.Paragraph(m.previewModalNote, 4).FillWidth().TextCenter().Muted().FontSize(theme.Metrics.FontSizeS)
						})
					}
				})

			ui.Paragraph("影响："+exp.Impact+" 建议："+exp.Advice, 3).FontSize(theme.Metrics.FontSizeS).Muted()
			ui.Paragraph("路径："+fe.Path, 2).FontSize(theme.Metrics.FontSizeS).Muted()
		})
	}, func() {
		if ui.Button("在资源管理器定位").Outline().Clicked() && m.previewModalEntry.Path != "" {
			_ = winutil.RevealInExplorer(m.previewModalEntry.Path)
		}
		isDat := strings.EqualFold(filepath.Ext(m.previewModalEntry.Name), ".dat")
		if isDat && m.previewModalHasBmp {
			if ui.Button("导出原图").Primary().Clicked() {
				m.exportPreviewDatImage()
			}
		} else {
			openBtn := ui.Button("用系统程序打开").Primary()
			if isDat || m.previewModalEntry.Path == "" {
				openBtn = openBtn.Disabled(true)
			}
			if openBtn.Clicked() && !isDat && m.previewModalEntry.Path != "" {
				targetPath := m.previewModalEntry.Path
				go func() {
					opened, err := winutil.OpenFileSafely(targetPath)
					m.post(func() {
						if err != nil {
							m.toast("打开失败", err.Error(), ui.ToastError)
						} else if !opened {
							m.toast("安全提示", "安装包/可执行文件不会直接运行，已在资源管理器中定位", ui.ToastInfo)
						}
					})
				}()
			}
		}
		if ui.Button("关闭").Ghost().Clicked() {
			m.previewModalOpen = false
		}
	})

	ui.Modal(&m.confirmBackupRestore, "确认从备份还原", ui.ModalSpec{
		Description: "请先退出微信后再执行还原，防止数据库文件被占用导致写入失败。",
		Width:       460,
	}, func() {
		ui.Text(fmt.Sprintf("备份源：%s", m.backupDst)).FontSize(theme.Metrics.FontSizeS).Ellipsis()
		ui.Text(fmt.Sprintf("还原至：%s", m.backupSrc)).FontSize(theme.Metrics.FontSizeS).Ellipsis()
		ui.Checkbox(&m.restoreOverwrite, "覆盖目标目录中已存在的同名文件")
	}, func() {
		if ui.Button("取消").Outline().Clicked() {
			m.confirmBackupRestore = false
		}
		if ui.Button("开始还原").Primary().Clicked() {
			m.confirmBackupRestore = false
			m.startBackupRestore()
		}
	})
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func joinOrDash(list []string) string {
	if len(list) == 0 {
		return "无"
	}
	return strings.Join(list, "、")
}
