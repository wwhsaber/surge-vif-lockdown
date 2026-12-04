package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sfsymbols"
	"github.com/egoist/mygo/ui"
	"github.com/wwhsaber/surge-vif-lockdown/internal/lockdown"
)

// Apple macOS system palette colors for Control Center / Popover styling.
var (
	appleGreen  = ui.RGB(48, 209, 88)
	appleRed    = ui.RGB(255, 69, 58)
	appleOrange = ui.RGB(255, 159, 10)
	appleBlue   = ui.RGB(10, 132, 255)
	appleWhite  = ui.RGB(255, 255, 255)
)

type applePalette struct {
	cardBg      ui.Color
	cardBorder  ui.Color
	hairline    ui.Color
	iconIdleBg  ui.Color
	frameBorder ui.Color
}

func paletteFor(t *ui.Theme, vibrant bool) applePalette {
	if t.Dark {
		bg := ui.RGBA(255, 255, 255, 0.065)
		if !vibrant {
			bg = ui.RGBA(255, 255, 255, 0.05)
		}
		return applePalette{
			cardBg:      bg,
			cardBorder:  ui.RGBA(255, 255, 255, 0.09),
			hairline:    ui.RGBA(255, 255, 255, 0.08),
			iconIdleBg:  ui.RGBA(255, 255, 255, 0.14),
			frameBorder: ui.RGBA(255, 255, 255, 0.14),
		}
	}
	bg := ui.RGBA(255, 255, 255, 0.62)
	if !vibrant {
		bg = t.Surface
	}
	return applePalette{
		cardBg:      bg,
		cardBorder:  ui.RGBA(0, 0, 0, 0.07),
		hairline:    ui.RGBA(0, 0, 0, 0.07),
		iconIdleBg:  ui.RGBA(0, 0, 0, 0.09),
		frameBorder: ui.RGBA(0, 0, 0, 0.10),
	}
}

func (a *lockdownApp) view(c *ui.Context) {
	if a.win != nil {
		if c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd, ui.KeyW) {
			a.win.Hide()
		}
		c.OnShortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
		c.OnShortcut(ui.Cmd, ui.KeyR, a.refreshAsync)
	}

	vibrant := c.Vibrancy()
	if vibrant {
		c.Root().Background(ui.Transparent)
	}

	t := c.Theme()
	pal := paletteFor(t, vibrant)
	snap := a.snap

	root := ui.Column(c).Fill().Padding(14).Gap(10)
	if vibrant {
		root.Radius(14).Border(1, pal.frameBorder)
	}
	root.Children(func() {
		a.renderHeader(c, t)
		a.renderHeroCard(c, t, pal, snap)
		a.renderDiagnosticsCard(c, t, pal, snap)
		a.renderHelperCard(c, t, pal, snap)
		ui.Spacer(c)
		a.renderFooter(c, t, pal)
	})
}

func (a *lockdownApp) renderHeader(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingX(2).Children(func() {
		ui.Text(c, "Surge VIF Lockdown").FontSize(14).Bold()
		ui.Spacer(c)
		refreshBtn := ui.Button(c.Key("refresh"), "").
			Label("刷新").Tooltip("刷新路由状态 (⌘R)").
			Radius(7).PaddingX(8).PaddingY(4).Disabled(a.busy).
			Children(func() {
				if sfsymbols.Available() {
					sfsymbols.Symbol(c, "arrow.clockwise").Size(12).Weight(sfsymbols.Medium).Color(t.TextMuted)
				} else {
					ui.Text(c, "刷新").FontSize(11).TextColor(t.TextMuted)
				}
			})
		if refreshBtn.Clicked() {
			a.refreshAsync()
		}
	})
}

func (a *lockdownApp) renderHeroCard(c *ui.Context, t *ui.Theme, pal applePalette, snap lockdown.Snapshot) {
	title, subtitle, iconName, circleBg := heroVisual(pal, snap)

	ui.Column(c).Padding(12).Gap(10).Radius(12).
		Background(pal.cardBg).Border(1, pal.cardBorder).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			// Apple Control Center 34x34 circular SF Symbol emblem
			ui.Column(c).Width(34).Height(34).Radius(17).Center().
				Background(circleBg).Children(func() {
				if sfsymbols.Available() {
					iconCol := appleWhite
					if snap.State == lockdown.StateUnlocked && !t.Dark {
						iconCol = t.Text
					}
					sfsymbols.Symbol(c, iconName).Size(16).Weight(sfsymbols.Semibold).Fill().Color(iconCol)
				}
			})

			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(14).Bold()
				ui.Text(c, subtitle).FontSize(11).TextColor(t.TextMuted)
			})

			// Primary Control Center switch when in clean Unlocked / Protected states
			if snap.State == lockdown.StateUnlocked || snap.State == lockdown.StateProtected {
				canToggle := snap.Locked() || snap.ReadyToLock() || a.allowForceLock
				sw := ui.Switch(c.Key("lock-switch"), &a.lockToggle).
					Label("Lockdown 开关").
					Disabled(a.busy || !canToggle)
				if sw.Changed() {
					if a.lockToggle {
						a.lockAsync()
					} else {
						a.releaseAsync()
					}
				}
			}
		})

		// Action buttons for alert / recovery states
		switch snap.State {
		case lockdown.StateBlocked:
			hairline(c, pal)
			if ui.PrimaryButton(c.Key("release"), "Release 解除阻断").
				Grow(1).Radius(8).Background(appleRed).TextColor(appleWhite).
				Disabled(a.busy).Clicked() {
				a.releaseAsync()
			}
		case lockdown.StateRecoverable:
			hairline(c, pal)
			ui.Row(c).Gap(8).Children(func() {
				if ui.PrimaryButton(c.Key("rebind"), "重新绑定 "+snap.VIFInterface).
					Grow(1).Radius(8).Disabled(a.busy).Clicked() {
					a.rebindAsync()
				}
				if ui.Button(c.Key("release"), "Release").Radius(8).Disabled(a.busy).Clicked() {
					a.releaseAsync()
				}
			})
		case lockdown.StatePartial:
			hairline(c, pal)
			if ui.PrimaryButton(c.Key("release"), "Release 清理并重置").
				Grow(1).Radius(8).Background(appleOrange).TextColor(appleWhite).
				Disabled(a.busy).Clicked() {
				a.releaseAsync()
			}
		case lockdown.StateUnlocked:
			hairline(c, pal)
			ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
				ui.Checkbox(c.Key("opt-ipv6"), &a.blockIPv6, "同步封堵 IPv6")
				if !snap.ReadyToLock() {
					ui.Checkbox(c.Key("opt-force"), &a.allowForceLock, "强制锁定")
				}
			})
		case lockdown.StateProtected:
			if !snap.HelperInstalled {
				hairline(c, pal)
				ui.Text(c, "提示：安装下方 Helper 后，Surge 重启将自动恢复联网").
					FontSize(11).TextColor(t.TextMuted)
			}
		}
	})
}

func (a *lockdownApp) renderDiagnosticsCard(c *ui.Context, t *ui.Theme, pal applePalette, snap lockdown.Snapshot) {
	ui.Column(c).PaddingX(12).PaddingY(8).Gap(6).Radius(12).
		Background(pal.cardBg).Border(1, pal.cardBorder).Children(func() {
		vifText := "未检测到"
		vifColor := t.TextMuted
		if snap.VIFInterface != "" {
			if snap.VIFRouteCount == 4 {
				vifText = fmt.Sprintf("%s · /2 (4/4)", snap.VIFInterface)
				vifColor = appleGreen
			} else {
				vifText = fmt.Sprintf("%s · 运行中", snap.VIFInterface)
				vifColor = appleBlue
			}
		}
		diagRow(c, t, "network", "虚拟网卡", vifText, vifColor)
		hairline(c, pal)

		rejectText := fmt.Sprintf("IPv4 %d/2 · IPv6 %d/2", snap.RejectV4Count, snap.RejectV6Count)
		rejectColor := t.TextMuted
		if snap.RejectV4Count == 2 {
			rejectColor = appleGreen
		} else if snap.RejectV4Count > 0 {
			rejectColor = appleOrange
		}
		diagRow(c, t, "hand.raised", "内核拦截", rejectText, rejectColor)
		hairline(c, pal)

		probeText, probeColor := formatProbe(t, snap)
		diagRow(c, t, "globe", "出口探测", probeText, probeColor)
		hairline(c, pal)

		physText := "未检测到"
		if snap.PhysicalInterface != "" {
			physText = snap.PhysicalInterface
			if snap.PhysicalGateway != "" {
				physText += " · " + snap.PhysicalGateway
			}
		}
		diagRow(c, t, "wifi", "物理网卡", physText, t.TextMuted)
		hairline(c, pal)

		diagRow(c, t, "house", "豁免网段", formatExemptRoutes(snap.ExemptRoutes), t.TextMuted)
	})
}

func (a *lockdownApp) renderHelperCard(c *ui.Context, t *ui.Theme, pal applePalette, snap lockdown.Snapshot) {
	iconBg := pal.iconIdleBg
	iconCol := t.TextMuted
	subtitle := "开机自启 · Surge 重启自动恢复联网"
	if snap.HelperInstalled {
		iconBg = appleBlue
		iconCol = appleWhite
		subtitle = "运行中 · Surge 重启 1 秒自动恢复"
	}

	ui.Column(c).Padding(12).Radius(12).
		Background(pal.cardBg).Border(1, pal.cardBorder).Children(func() {
		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Width(28).Height(28).Radius(14).Center().
				Background(iconBg).Children(func() {
				if sfsymbols.Available() {
					sfsymbols.Symbol(c, "gearshape.2").Size(13).Weight(sfsymbols.Semibold).Fill().Color(iconCol)
				}
			})

			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, "后台守护 Helper").FontSize(13).Bold()
				ui.Text(c, subtitle).FontSize(11).TextColor(t.TextMuted)
			})

			sw := ui.Switch(c.Key("helper-switch"), &a.helperToggle).
				Label("后台守护 Helper 开关").
				Disabled(a.busy)
			if sw.Changed() {
				if a.helperToggle {
					a.installHelperAsync()
				} else {
					a.uninstallHelperAsync()
				}
			}
		})
	})
}

func (a *lockdownApp) renderFooter(c *ui.Context, t *ui.Theme, pal applePalette) {
	ui.Column(c).Gap(8).Children(func() {
		hairline(c, pal)
		ui.Row(c).Gap(8).AlignItems(ui.Center).PaddingX(2).Children(func() {
			msg := a.notice
			msgColor := t.TextMuted
			if a.noticeIsErr {
				msgColor = appleRed
			}
			if msg == "" {
				if !a.snap.CheckedAt.IsZero() {
					msg = "已同步 " + a.snap.CheckedAt.Format("15:04:05")
				} else {
					msg = "准备就绪"
				}
			}
			ui.Text(c, msg).Grow(1).FontSize(11).TextColor(msgColor).SingleLine()
			if a.availableUpdate != "" {
				if ui.PrimaryButton(c.Key("update-avail"), "更新 v"+a.availableUpdate).
					Radius(7).PaddingX(9).PaddingY(4).Background(appleBlue).TextColor(appleWhite).Clicked() {
					if a.win != nil {
						a.win.Hide()
					}
					if a.onCheckUpdate != nil {
						a.onCheckUpdate()
					}
				}
			} else {
				if ui.Button(c.Key("check-update"), "检查更新").
					Radius(7).PaddingX(8).PaddingY(4).Clicked() {
					if a.win != nil {
						a.win.Hide()
					}
					if a.onCheckUpdate != nil {
						a.onCheckUpdate()
					}
				}
			}
			if ui.Button(c.Key("quit"), "退出").Radius(7).PaddingX(10).PaddingY(4).Clicked() {
				if a.onQuit != nil {
					a.onQuit()
				}
			}
		})
	})
}

func hairline(c *ui.Context, pal applePalette) {
	ui.Box(c).FillWidth().Height(1).Background(pal.hairline)
}

func diagRow(c *ui.Context, t *ui.Theme, symbol, label, value string, valColor ui.Color) {
	ui.Row(c).Gap(7).AlignItems(ui.Center).PaddingY(2).Children(func() {
		if sfsymbols.Available() {
			sfsymbols.Symbol(c, symbol).Size(12).Weight(sfsymbols.Medium).Color(t.TextMuted)
		}
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).SingleLine()
		ui.Spacer(c)
		ui.Text(c, value).FontSize(12).TextColor(valColor).SingleLine()
	})
}

func heroVisual(pal applePalette, snap lockdown.Snapshot) (title, subtitle, iconName string, circleBg ui.Color) {
	switch snap.State {
	case lockdown.StateProtected:
		return "断路保护已开启",
			fmt.Sprintf("已绑定 %s · 退出 Surge 将 0ms 断网", snap.VIFInterface),
			"lock.shield",
			appleGreen
	case lockdown.StateBlocked:
		return "外网已阻断",
			"Surge 已断开 · 非豁免流量已被内核拦截",
			"exclamationmark.shield",
			appleRed
	case lockdown.StateRecoverable:
		return "Surge 已恢复",
			fmt.Sprintf("检测到 %s · 点击下方重新绑定恢复联网", snap.VIFInterface),
			"bolt.shield",
			appleOrange
	case lockdown.StatePartial:
		return "路由状态异常",
			"请点击下方 Release 清理后重新开启",
			"exclamationmark.shield",
			appleOrange
	default:
		if snap.ReadyToLock() {
			return "断路保护未开启",
				fmt.Sprintf("已检测到 Surge (%s) · 拨动开关即可开启", snap.VIFInterface),
				"shield",
				pal.iconIdleBg
		}
		return "未检测到 Surge",
			"请先在 Surge 中开启增强模式 (VIF)",
			"shield.slash",
			pal.iconIdleBg
	}
}

func formatProbe(t *ui.Theme, snap lockdown.Snapshot) (string, ui.Color) {
	p := snap.Probe
	if p.Interface == "" {
		return "未知", t.TextMuted
	}
	if p.Rejected {
		return fmt.Sprintf("%s · REJECT 拦截", p.Interface), appleRed
	}
	if strings.HasPrefix(p.Interface, "utun") {
		if p.Mask == "192.0.0.0" {
			return fmt.Sprintf("%s · /2 代理", p.Interface), appleGreen
		}
		return fmt.Sprintf("%s · %s", p.Interface, p.Mask), t.Text
	}
	return fmt.Sprintf("%s · 直连", p.Interface), appleOrange
}

// formatExemptRoutes picks the most relevant exempt subnet (Tailscale / LAN first)
// so the row stays crisp on a single line without wrapping the label.
func formatExemptRoutes(routes []lockdown.LocalRoute) string {
	if len(routes) == 0 {
		return "本机回环 (127/8)"
	}
	// Prioritize Tailscale and LAN over VM/Container bridges for display.
	var primary []lockdown.LocalRoute
	var rest []lockdown.LocalRoute
	for _, r := range routes {
		if r.Kind == "Tailscale" || r.Kind == "LAN" {
			primary = append(primary, r)
		} else {
			rest = append(rest, r)
		}
	}
	ordered := append(primary, rest...)

	first := fmt.Sprintf("%s %s", ordered[0].Kind, ordered[0].Destination)
	if len(ordered) == 1 {
		return first
	}
	return fmt.Sprintf("%s · +%d 项", first, len(ordered)-1)
}
