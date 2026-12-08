package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/ui"
	"github.com/wwhsaber/surge-vif-lockdown/internal/lockdown"
)

const appVersion = "0.1.3"

// transientGraceDelay suppresses false-positive red alerts/notifications when Surge
// momentarily reloads its VIF (e.g., when toggling System Proxy while Enhanced Mode stays on).
// Kernel-level /1 Reject Routes still block leaked packets with 0ms delay during this window.
const transientGraceDelay = 1500 * time.Millisecond

type lockdownApp struct {
	svc               lockdown.Service
	win               *mygo.Window
	tray              *mygo.Tray
	snap              lockdown.Snapshot
	lastState         lockdown.State
	hasLastState      bool
	busy              bool
	lockToggle        bool
	helperToggle      bool
	blockIPv6         bool
	allowForceLock    bool
	notice            string
	noticeIsErr       bool
	availableUpdate   string
	quitting          bool
	stopPoll          context.CancelFunc
	pendingAlertTimer *time.Timer
	blockedNotified   bool

	onQuit        func()
	onCheckUpdate func()
}

func newLockdownApp(svc lockdown.Service) *lockdownApp {
	return &lockdownApp{
		svc:           svc,
		onQuit:        mygo.App.Quit,
		onCheckUpdate: updater.CheckForUpdates,
	}
}

func (a *lockdownApp) setNotice(msg string, isErr bool) {
	a.notice = msg
	a.noticeIsErr = isErr
}

func (a *lockdownApp) cancelPendingAlert() {
	if a.pendingAlertTimer != nil {
		a.pendingAlertTimer.Stop()
		a.pendingAlertTimer = nil
	}
}

func (a *lockdownApp) applySnapshot(snap lockdown.Snapshot) {
	prev := a.lastState
	hadPrev := a.hasLastState
	a.snap = snap
	a.lastState = snap.State
	a.hasLastState = true

	if !a.busy {
		a.lockToggle = snap.Locked()
		a.helperToggle = snap.HelperInstalled
	}

	if snap.Err != "" {
		a.setNotice(snap.Err, true)
	}

	// If Surge briefly bounces its VIF (e.g., when toggling System Proxy while Enhanced Mode
	// remains enabled), wait transientGraceDelay before flashing the tray red or sending a
	// system notification. Helper rebinds /2 routes in <50ms via route monitor.
	isTransientBounce := hadPrev &&
		prev == lockdown.StateProtected &&
		(snap.State == lockdown.StateBlocked || snap.State == lockdown.StateRecoverable)

	if isTransientBounce {
		a.scheduleDisruptionAlert()
		return
	}

	// While a grace timer is already running and state stays disrupted, keep waiting for it.
	if a.pendingAlertTimer != nil && (snap.State == lockdown.StateBlocked || snap.State == lockdown.StateRecoverable) {
		return
	}

	// Recovered or unlocked cleanly: cancel any pending disruption alert.
	a.cancelPendingAlert()
	a.syncTray()

	if snap.State == lockdown.StateUnlocked {
		a.blockedNotified = false
		return
	}

	if snap.State == lockdown.StateProtected && a.blockedNotified {
		a.blockedNotified = false
		a.notifyRecovered()
		return
	}

	if hadPrev && prev != snap.State && (snap.State == lockdown.StateBlocked || (snap.State == lockdown.StateRecoverable && !snap.HelperInstalled)) {
		a.blockedNotified = true
		a.notifyDisrupted(snap)
	}
}

func (a *lockdownApp) scheduleDisruptionAlert() {
	a.cancelPendingAlert()
	a.pendingAlertTimer = time.AfterFunc(transientGraceDelay, func() {
		if a.svc == nil {
			return
		}
		snap := a.svc.Inspect(context.Background())
		mygo.RunOnMain(func() {
			a.pendingAlertTimer = nil
			a.snap = snap
			a.lastState = snap.State
			if !a.busy {
				a.lockToggle = snap.Locked()
				a.helperToggle = snap.HelperInstalled
			}
			a.syncTray()
			if a.win != nil && a.win.IsVisible() {
				a.win.Invalidate()
			}
			if snap.State == lockdown.StateBlocked || (snap.State == lockdown.StateRecoverable && !snap.HelperInstalled) {
				if !a.blockedNotified {
					a.blockedNotified = true
					a.notifyDisrupted(snap)
				}
			}
		})
	})
}

func (a *lockdownApp) syncTray() {
	if a.tray == nil {
		return
	}
	icon, template := trayIconForState(a.snap.State)
	_ = a.tray.SetIcon(icon, template)

	switch a.snap.State {
	case lockdown.StateBlocked:
		a.tray.SetTitle(" BLOCKED")
		a.tray.SetToolTip("Surge VIF Lockdown — 外网已阻断（Surge 增强模式已断开），点击打开面板或 Release")
	case lockdown.StateRecoverable:
		a.tray.SetTitle(" REBIND")
		a.tray.SetToolTip("Surge VIF Lockdown — Surge 已恢复，点击重新绑定路由")
	case lockdown.StateProtected:
		a.tray.SetTitle("")
		a.tray.SetToolTip("Surge VIF Lockdown — 已保护（Surge 增强模式正常）")
	case lockdown.StatePartial:
		a.tray.SetTitle(" !")
		a.tray.SetToolTip("Surge VIF Lockdown — Reject 路由不完整")
	default:
		a.tray.SetTitle("")
		a.tray.SetToolTip("Surge VIF Lockdown — 未开启锁定")
	}
}

func (a *lockdownApp) notifyDisrupted(snap lockdown.Snapshot) {
	if !mygo.NotificationsSupported() {
		return
	}
	switch snap.State {
	case lockdown.StateBlocked:
		mygo.NewNotification(mygo.NotificationOptions{
			ID:       "vif-lockdown-state",
			Title:    "Surge VIF Lockdown 已触发断路保护",
			Subtitle: "Surge 增强模式（虚拟网卡）已断开",
			Body:     "公网流量已被内核 Reject 路由拦截。恢复 Surge 增强模式即可联网，或在菜单栏点击 Release。",
		}).Show()
	case lockdown.StateRecoverable:
		mygo.NewNotification(mygo.NotificationOptions{
			ID:       "vif-lockdown-state",
			Title:    "Surge 虚拟网卡已恢复",
			Subtitle: fmt.Sprintf("检测到新网卡 %s", snap.VIFInterface),
			Body:     "点击菜单栏「重新绑定」即可恢复联网，或开启后台 Helper 自动恢复。",
		}).Show()
	}
}

func (a *lockdownApp) notifyRecovered() {
	if !mygo.NotificationsSupported() {
		return
	}
	mygo.NewNotification(mygo.NotificationOptions{
		ID:       "vif-lockdown-state",
		Title:    "Surge VIF Lockdown 网络已恢复",
		Subtitle: fmt.Sprintf("已绑定 %s", a.snap.VIFInterface),
		Body:     "增强模式代理已恢复正常，断路保护继续生效中。",
		Silent:   true,
	}).Show()
}

func (a *lockdownApp) refreshAsync() {
	if a.svc == nil {
		return
	}
	go func() {
		snap := a.svc.Inspect(context.Background())
		a.updateMain(func() {
			a.applySnapshot(snap)
		})
	}()
}

func (a *lockdownApp) lockAsync() {
	if a.busy || a.svc == nil {
		return
	}
	opts := lockdown.LockOptions{
		BlockIPv6: a.blockIPv6,
		Force:     a.allowForceLock,
	}
	a.busy = true
	a.setNotice("正在请求管理员权限绑定路由并开启 Lockdown…", false)

	go func() {
		err := a.svc.Lock(context.Background(), opts)
		snap := a.svc.Inspect(context.Background())
		a.updateMain(func() {
			a.busy = false
			a.applySnapshot(snap)
			if err != nil {
				if errors.Is(err, lockdown.ErrAuthCanceled) {
					a.setNotice("已取消管理员授权", false)
				} else {
					a.setNotice(err.Error(), true)
				}
			} else {
				a.setNotice("已开启 Lockdown 保护", false)
			}
		})
	}()
}

func (a *lockdownApp) rebindAsync() {
	if a.busy || a.svc == nil {
		return
	}
	a.busy = true
	a.setNotice("正在重新绑定 Surge 虚拟网卡路由…", false)

	go func() {
		err := a.svc.Rebind(context.Background())
		snap := a.svc.Inspect(context.Background())
		a.updateMain(func() {
			a.busy = false
			a.applySnapshot(snap)
			if err != nil {
				if errors.Is(err, lockdown.ErrAuthCanceled) {
					a.setNotice("已取消管理员授权", false)
				} else {
					a.setNotice(err.Error(), true)
				}
			} else {
				a.setNotice("已重新绑定至 "+snap.VIFInterface+"，网络已恢复", false)
			}
		})
	}()
}

func (a *lockdownApp) releaseAsync() {
	if a.busy || a.svc == nil {
		return
	}
	a.busy = true
	a.setNotice("正在解除 Reject 路由…", false)

	go func() {
		err := a.svc.Release(context.Background())
		snap := a.svc.Inspect(context.Background())
		a.updateMain(func() {
			a.busy = false
			a.applySnapshot(snap)
			if err != nil {
				if errors.Is(err, lockdown.ErrAuthCanceled) {
					a.setNotice("已取消管理员授权", false)
				} else {
					a.setNotice(err.Error(), true)
				}
			} else {
				a.setNotice("已解除 Lockdown，路由已还原", false)
			}
		})
	}()
}

func (a *lockdownApp) installHelperAsync() {
	if a.busy || a.svc == nil {
		return
	}
	execPath, err := os.Executable()
	if err != nil {
		a.setNotice("无法获取程序路径: "+err.Error(), true)
		return
	}
	blockV6 := a.blockIPv6
	a.busy = true
	a.setNotice("正在安装后台守护 Helper…", false)

	go func() {
		installErr := a.svc.InstallHelper(context.Background(), execPath, blockV6)
		snap := a.svc.Inspect(context.Background())
		a.updateMain(func() {
			a.busy = false
			a.applySnapshot(snap)
			if installErr != nil {
				if errors.Is(installErr, lockdown.ErrAuthCanceled) {
					a.setNotice("已取消管理员授权", false)
				} else {
					a.setNotice("安装失败: "+installErr.Error(), true)
				}
			} else {
				a.setNotice("后台 Helper 已安装并启动", false)
			}
		})
	}()
}

func (a *lockdownApp) uninstallHelperAsync() {
	if a.busy || a.svc == nil {
		return
	}
	a.busy = true
	a.setNotice("正在卸载后台守护 Helper…", false)

	go func() {
		err := a.svc.UninstallHelper(context.Background())
		snap := a.svc.Inspect(context.Background())
		a.updateMain(func() {
			a.busy = false
			a.applySnapshot(snap)
			if err != nil {
				if errors.Is(err, lockdown.ErrAuthCanceled) {
					a.setNotice("已取消管理员授权", false)
				} else {
					a.setNotice("卸载失败: "+err.Error(), true)
				}
			} else {
				a.setNotice("已卸载后台守护 Helper", false)
			}
		})
	}()
}

func (a *lockdownApp) updateMain(fn func()) {
	if a.win != nil {
		a.win.Update(fn)
	} else {
		fn()
	}
}

func (a *lockdownApp) showPanel() {
	if a.win == nil {
		return
	}
	if a.tray != nil {
		anchor := a.tray.Bounds()
		if anchor.Width == 0 || anchor.Height == 0 {
			a.win.Center()
		} else {
			area := mygo.Screen.DisplayNearestPoint(mygo.Point{
				X: anchor.X + anchor.Width/2,
				Y: anchor.Y + anchor.Height/2,
			}).WorkArea
			b := a.win.Bounds()
			x := anchor.X + (anchor.Width-b.Width)/2
			y := anchor.Y + anchor.Height + 6
			if y+b.Height > area.Y+area.Height {
				y = anchor.Y - b.Height - 6
			}
			x = max(area.X, min(x, area.X+max(0, area.Width-b.Width)))
			y = max(area.Y, min(y, area.Y+max(0, area.Height-b.Height)))
			a.win.SetPosition(x, y)
		}
	}
	a.win.Show()
	a.refreshAsync()
}

func (a *lockdownApp) togglePanel() {
	if a.win.IsVisible() {
		a.win.Hide()
	} else {
		a.showPanel()
	}
}

func (a *lockdownApp) buildTrayMenu() *mygo.Menu {
	statusLabel := "状态：未开启锁定"
	switch a.snap.State {
	case lockdown.StateProtected:
		statusLabel = fmt.Sprintf("状态：已保护 (%s)", a.snap.VIFInterface)
	case lockdown.StateBlocked:
		statusLabel = "状态：已阻断（Surge VIF 断开）"
	case lockdown.StateRecoverable:
		statusLabel = fmt.Sprintf("状态：Surge 已恢复 (%s 待重绑)", a.snap.VIFInterface)
	case lockdown.StatePartial:
		statusLabel = "状态：部分生效"
	}

	items := []*mygo.MenuItem{
		{Label: statusLabel, Disabled: true},
		mygo.Separator(),
		{Label: "打开控制面板", Click: func(*mygo.MenuItem, *mygo.Window) { a.showPanel() }},
	}

	switch {
	case a.snap.State == lockdown.StateRecoverable:
		items = append(items,
			&mygo.MenuItem{
				Label: "重新绑定 " + a.snap.VIFInterface,
				Click: func(*mygo.MenuItem, *mygo.Window) { a.rebindAsync() },
			},
			&mygo.MenuItem{
				Label: "Release 解除锁定",
				Click: func(*mygo.MenuItem, *mygo.Window) { a.releaseAsync() },
			},
		)
	case a.snap.Locked():
		items = append(items, &mygo.MenuItem{
			Label: "Release 解除锁定",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.releaseAsync() },
		})
	default:
		items = append(items, &mygo.MenuItem{
			Label:    "开启 Lockdown",
			Disabled: !a.snap.ReadyToLock(),
			Click:    func(*mygo.MenuItem, *mygo.Window) { a.lockAsync() },
		})
	}

	items = append(items,
		&mygo.MenuItem{
			Label: "刷新路由状态",
			Click: func(*mygo.MenuItem, *mygo.Window) { a.refreshAsync() },
		},
		updater.MenuItem(),
		mygo.Separator(),
		&mygo.MenuItem{Label: "退出 Surge VIF Lockdown", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
	)
	return mygo.NewMenu(items)
}

func (a *lockdownApp) startPoller() {
	ctx, cancel := context.WithCancel(context.Background())
	a.stopPoll = cancel
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				snap := a.svc.Inspect(ctx)
				mygo.RunOnMain(func() {
					changed := !a.snap.Equal(snap)
					a.applySnapshot(snap)
					if changed && a.win != nil && a.win.IsVisible() {
						a.win.Invalidate()
					}
				})
			}
		}
	}()
}

func (a *lockdownApp) ready() {
	a.snap = a.svc.Inspect(context.Background())
	a.lastState = a.snap.State
	a.hasLastState = true
	a.lockToggle = a.snap.Locked()
	a.helperToggle = a.snap.HelperInstalled

	icon, template := trayIconForState(a.snap.State)
	var err error
	a.tray, err = mygo.NewTray(mygo.TrayOptions{
		Icon:           icon,
		IconIsTemplate: template,
		ToolTip:        "Surge VIF Lockdown",
	})
	if err != nil {
		log.Fatal("tray: ", err)
	}
	a.syncTray()

	a.win = mygo.NewWindow(mygo.WindowOptions{
		Title:             "Surge VIF Lockdown",
		Width:             364,
		Height:            446,
		Hidden:            true,
		Frameless:         true,
		Transparent:       true,
		Vibrancy:          mygo.VibrancyPopover,
		CornerRadius:      14,
		DisableResize:     true,
		DisableMinimize:   true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		AlwaysOnTop:       true,
		SkipTaskbar:       true,
		Content:           ui.View(a.view),
	})
	a.win.OnBlur(func() {
		if !a.busy {
			a.win.Hide()
		}
	})
	a.win.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting {
			e.PreventDefault()
			a.win.Hide()
		}
	})

	a.tray.OnClick(a.togglePanel)
	a.tray.OnRightClick(func() {
		a.win.Hide()
		menu := a.buildTrayMenu()
		a.tray.SetMenu(menu)
		defer a.tray.SetMenu(nil)
		a.tray.PopUpMenu()
	})

	mygo.Network.OnChanged(func(mygo.NetworkStatus) {
		a.refreshAsync()
	})

	a.availableUpdate = updater.AvailableVersion()
	updater.OnChange(func() {
		a.availableUpdate = updater.AvailableVersion()
		if a.win != nil && a.win.IsVisible() {
			a.win.Invalidate()
		}
	})

	mygo.App.OnSecondInstance(func([]string, string) {
		a.showPanel()
	})

	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		a.cancelPendingAlert()
		if a.stopPoll != nil {
			a.stopPoll()
		}
		if a.tray != nil {
			a.tray.Destroy()
		}
	})

	a.startPoller()
}

// runWatchDaemon runs as root via LaunchDaemon:
//  1. Installs /1 Reject Routes once at startup (binding /2 immediately if Surge is already up).
//  2. Watches real-time macOS kernel routing events via `route -n monitor` (plus a 3s fallback
//     ticker): whenever Reject Routes are active and Surge reloads/rebuilds its VIF (such as when
//     toggling System Proxy or restarting Surge), it rebinds /2 routes within ~50ms seamlessly.
//  3. If the user explicitly calls Release (RejectV4Count == 0), it stays quiet and never re-locks.
func runWatchDaemon(svc lockdown.Service, blockIPv6 bool) int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	log.Printf("[helper] Surge VIF Lockdown watch daemon started (v%s, blockIPv6=%v)", appVersion, blockIPv6)
	if err := svc.Lock(ctx, lockdown.LockOptions{BlockIPv6: blockIPv6, Force: true}); err != nil {
		log.Printf("[helper] initial lock error: %v", err)
	}

	routeEvents := lockdown.WatchRouteEvents(ctx)
	fallbackTicker := time.NewTicker(3 * time.Second)
	defer fallbackTicker.Stop()

	var (
		coalesceTimer *time.Timer
		coalesceCh    <-chan time.Time
		lastRebindAt  time.Time
	)

	checkAndRebind := func() {
		if time.Since(lastRebindAt) < 150*time.Millisecond {
			return
		}
		snap := svc.Inspect(ctx)
		if snap.State == lockdown.StateRecoverable {
			log.Printf("[helper] detected Surge VIF (%s) needing /2 rebind...", snap.VIFInterface)
			if err := svc.Rebind(ctx); err != nil {
				log.Printf("[helper] rebind error: %v", err)
			} else {
				lastRebindAt = time.Now()
				log.Printf("[helper] rebound /2 routes to %s successfully", snap.VIFInterface)
			}
		}
	}

	for {
		select {
		case <-ctx.Done():
			if coalesceTimer != nil {
				coalesceTimer.Stop()
			}
			log.Printf("[helper] shutting down")
			return 0
		case _, ok := <-routeEvents:
			if !ok {
				routeEvents = nil
				continue
			}
			// Coalesce rapid bursts of route mutations (e.g., 4 route deletes in a row)
			// and rebind within ~40ms instead of waiting for a 1s poll tick.
			if coalesceTimer == nil {
				coalesceTimer = time.NewTimer(40 * time.Millisecond)
				coalesceCh = coalesceTimer.C
			} else {
				if !coalesceTimer.Stop() {
					select {
					case <-coalesceTimer.C:
					default:
					}
				}
				coalesceTimer.Reset(40 * time.Millisecond)
			}
		case <-coalesceCh:
			coalesceCh = nil
			coalesceTimer = nil
			checkAndRebind()
		case <-fallbackTicker.C:
			checkAndRebind()
		}
	}
}

// runCLI handles headless subcommands (`status`, `lock`, `rebind`, `release`, `watch`, `version`).
func runCLI(args []string, svc lockdown.Service) (handled bool, exitCode int) {
	if len(args) == 0 {
		return false, 0
	}
	cmd := args[0]
	if strings.HasPrefix(cmd, "-psn_") {
		return false, 0
	}

	ctx := context.Background()
	switch cmd {
	case "status":
		snap := svc.Inspect(ctx)
		fmt.Printf("状态: %s\n", snap.State)
		fmt.Printf("Surge 虚拟网卡: %s (default=%v, /2路由=%d/4)\n",
			snap.VIFInterface, snap.VIFDefaultActive, snap.VIFRouteCount)
		fmt.Printf("IPv4 /1 Reject 路由: %d/2\n", snap.RejectV4Count)
		fmt.Printf("IPv6 /1 Reject 路由: %d/2\n", snap.RejectV6Count)
		fmt.Printf("公网探测 (1.1.1.1): interface=%s mask=%s rejected=%v\n",
			snap.Probe.Interface, snap.Probe.Mask, snap.Probe.Rejected)
		fmt.Printf("后台守护 Helper: %v\n", snap.HelperInstalled)
		if snap.Err != "" {
			fmt.Fprintln(os.Stderr, snap.Err)
			return true, 1
		}
		return true, 0

	case "lock":
		var opts lockdown.LockOptions
		for _, flag := range args[1:] {
			switch flag {
			case "--force":
				opts.Force = true
			case "--ipv6":
				opts.BlockIPv6 = true
			default:
				fmt.Fprintf(os.Stderr, "未知参数: %s\n", flag)
				return true, 2
			}
		}
		if err := svc.Lock(ctx, opts); err != nil {
			fmt.Fprintln(os.Stderr, "锁定失败:", err)
			return true, 1
		}
		fmt.Println("已开启 VIF Lockdown（已自动绑定 /2 路由并写入 /1 Reject Routes）。")
		return true, 0

	case "rebind":
		if err := svc.Rebind(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "重新绑定失败:", err)
			return true, 1
		}
		fmt.Println("已重新绑定 /2 路由至当前 Surge 虚拟网卡。")
		return true, 0

	case "release":
		if err := svc.Release(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "解除失败:", err)
			return true, 1
		}
		fmt.Println("已解除 VIF Lockdown（所有 Reject 与 /2 路由已清理）。")
		return true, 0

	case "watch":
		blockIPv6 := false
		for _, flag := range args[1:] {
			if flag == "--ipv6" {
				blockIPv6 = true
			}
		}
		return true, runWatchDaemon(svc, blockIPv6)

	case "version", "--version", "-v":
		fmt.Printf("Surge VIF Lockdown v%s\n", appVersion)
		return true, 0

	case "help", "--help", "-h":
		fmt.Println("Surge VIF Lockdown — macOS 内核级断路保护工具（无需修改 Surge 配置）")
		fmt.Println("")
		fmt.Println("用法:")
		fmt.Println("  直接运行（无参数）                         启动菜单栏常驻应用")
		fmt.Println("  surge-vif-lockdown status                  查看当前路由与锁定状态")
		fmt.Println("  surge-vif-lockdown lock [--ipv6] [--force] 绑定 Surge utun 并写入 /1 Reject 路由")
		fmt.Println("  surge-vif-lockdown rebind                  Surge 重启后重新绑定 /2 路由")
		fmt.Println("  surge-vif-lockdown release                 解除所有 Reject 路由并还原")
		fmt.Println("  surge-vif-lockdown watch [--ipv6]          后台守护模式（供 LaunchDaemon 使用）")
		fmt.Println("  surge-vif-lockdown version                 显示版本号")
		return true, 0
	default:
		return false, 0
	}
}

func main() {
	svc := lockdown.NewSystemService()
	if handled, code := runCLI(os.Args[1:], svc); handled {
		os.Exit(code)
	}

	if !mygo.App.RequestSingleInstanceLock() {
		os.Exit(0)
	}

	a := newLockdownApp(svc)
	mygo.Use(updater.Plugin)
	mygo.App.SetName("Surge VIF Lockdown")
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) { a.quitting = true })
	mygo.App.WhenReady(a.ready)
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
