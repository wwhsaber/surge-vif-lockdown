package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/wwhsaber/surge-vif-lockdown/internal/lockdown"
)

func (a *lockdownApp) view(c *ui.Context) {
	if a.win != nil {
		if c.Shortcut(0, ui.KeyEscape) || c.Shortcut(ui.Cmd, ui.KeyW) {
			a.win.Hide()
		}
		c.OnShortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
		c.OnShortcut(ui.Cmd, ui.KeyR, a.refreshAsync)
	}

	t := c.Theme()
	snap := a.snap

	ui.Column(c).Fill().Padding(16).Gap(12).Children(func() {
		a.renderHeader(c, t, snap)
		a.renderStatusCard(c, t, snap)

		ui.Scroll(c.Key("body-scroll")).Grow(1).Children(func() {
			ui.Column(c).Gap(10).Children(func() {
				a.renderDiagnosticsCard(c, t, snap)
				a.renderHelperCard(c, t, snap)
			})
		})

		ui.Divider(c)
		a.renderFooter(c, t)
	})
}

func (a *lockdownApp) renderHeader(c *ui.Context, t *ui.Theme, snap lockdown.Snapshot) {
	badgeText, badgeBg, badgeFg := statusBadgeStyle(t, snap.State)

	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Gap(2).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Surge VIF Lockdown").FontSize(17).Bold()
				ui.Badge(c, badgeText).Background(badgeBg).TextColor(badgeFg)
			})
			ui.Text(c, "macOS 内核级断路保护 · 无需修改 Surge 配置").FontSize(11).TextColor(t.TextMuted)
		})

		if ui.Button(c.Key("refresh"), "刷新").Disabled(a.busy).Clicked() {
			a.refreshAsync()
		}
	})
}

func (a *lockdownApp) renderStatusCard(c *ui.Context, t *ui.Theme, snap lockdown.Snapshot) {
	title, desc, accent := statusSummary(t, snap)
	borderColor := t.Border
	switch snap.State {
	case lockdown.StateBlocked:
		borderColor = t.Danger
	case lockdown.StateProtected:
		borderColor = t.Success
	case lockdown.StateRecoverable:
		borderColor = t.Warning
	}

	ui.Column(c).Padding(14).Gap(10).Radius(10).
		Background(t.Surface).Border(1, borderColor).Children(func() {
		ui.Column(c).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(14).Bold().TextColor(accent)
			ui.Text(c, desc).FontSize(12).TextColor(t.TextMuted)
		})

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			switch {
			case snap.State == lockdown.StateRecoverable:
				if ui.PrimaryButton(c.Key("rebind"), "重新绑定 "+snap.VIFInterface).
					Grow(1).Disabled(a.busy).Clicked() {
					a.rebindAsync()
				}
				if ui.Button(c.Key("release"), "Release").Disabled(a.busy).Clicked() {
					a.releaseAsync()
				}
			case snap.Locked():
				releaseBtn := ui.PrimaryButton(c.Key("release"), "Release 解除锁定").
					Grow(1).Disabled(a.busy)
				if snap.State == lockdown.StateBlocked {
					releaseBtn.Background(t.Danger).TextColor(t.AccentText)
				}
				if releaseBtn.Clicked() {
					a.releaseAsync()
				}
			default:
				canLock := snap.ReadyToLock() || a.allowForceLock
				lockLabel := "开启 Lockdown"
				if a.busy {
					lockLabel = "正在执行…"
				}
				if ui.PrimaryButton(c.Key("lock"), lockLabel).
					Grow(1).Disabled(a.busy || !canLock).Clicked() {
					a.lockAsync()
				}
			}
		})

		if !snap.Locked() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Checkbox(c.Key("opt-ipv6"), &a.blockIPv6, "同步封堵 IPv6")
				if !snap.ReadyToLock() {
					ui.Checkbox(c.Key("opt-force"), &a.allowForceLock, "强制锁定")
				}
			})
		}
	})
}

func (a *lockdownApp) renderDiagnosticsCard(c *ui.Context, t *ui.Theme, snap lockdown.Snapshot) {
	ui.Column(c).Padding(12).Gap(8).Radius(10).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Text(c, "实时路由诊断").FontSize(12).Bold().TextColor(t.TextMuted)

		vifText := "未检测到"
		vifColor := t.TextMuted
		if snap.VIFInterface != "" {
			if snap.VIFRouteCount == 4 {
				vifText = fmt.Sprintf("%s · /2 已绑定 (4/4)", snap.VIFInterface)
				vifColor = t.Success
			} else {
				vifText = fmt.Sprintf("%s · 运行中 (待锁定)", snap.VIFInterface)
				vifColor = t.Accent
			}
		}
		diagRow(c, t, "Surge 虚拟网卡", vifText, vifColor)

		rejectText := fmt.Sprintf("IPv4 %d/2 · IPv6 %d/2", snap.RejectV4Count, snap.RejectV6Count)
		rejectColor := t.TextMuted
		if snap.RejectV4Count == 2 {
			rejectColor = t.Success
		} else if snap.RejectV4Count > 0 {
			rejectColor = t.Warning
		}
		diagRow(c, t, "内核 /1 Reject 路由", rejectText, rejectColor)

		probeText, probeColor := formatProbe(t, snap)
		diagRow(c, t, "公网出口探测 (1.1.1.1)", probeText, probeColor)

		physText := "未检测到"
		if snap.PhysicalInterface != "" {
			physText = snap.PhysicalInterface
			if snap.PhysicalGateway != "" {
				physText += " · " + snap.PhysicalGateway
			}
			if snap.PhysicalScoped {
				physText += " (scoped)"
			}
		}
		diagRow(c, t, "物理网卡", physText, t.TextMuted)

		exemptText := formatExemptRoutes(snap.ExemptRoutes)
		diagRow(c, t, "天然豁免网段", exemptText, t.TextMuted)
	})
}

func (a *lockdownApp) renderHelperCard(c *ui.Context, t *ui.Theme, snap lockdown.Snapshot) {
	ui.Column(c).Padding(12).Gap(8).Radius(10).
		Background(t.Surface).Border(1, t.Border).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				title := "后台守护 Helper（未安装）"
				if snap.HelperInstalled {
					title = "后台守护 Helper（运行中）"
				}
				ui.Text(c, title).FontSize(12).Bold()
				ui.Text(c, "开机自动锁定；Surge 崩溃重启换新网卡时自动无感恢复联网，无需再次输入密码。").
					FontSize(11).TextColor(t.TextMuted)
			})
			btnLabel := "安装 Helper"
			if snap.HelperInstalled {
				btnLabel = "卸载 Helper"
			}
			if ui.Button(c.Key("toggle-helper"), btnLabel).Disabled(a.busy).Clicked() {
				if snap.HelperInstalled {
					a.uninstallHelperAsync()
				} else {
					a.installHelperAsync()
				}
			}
		})
	})
}

func (a *lockdownApp) renderFooter(c *ui.Context, t *ui.Theme) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		msg := a.notice
		msgColor := t.TextMuted
		if a.noticeIsErr {
			msgColor = t.Danger
		}
		if msg == "" {
			if !a.snap.CheckedAt.IsZero() {
				msg = "更新于 " + a.snap.CheckedAt.Format("15:04:05")
			} else {
				msg = "准备就绪"
			}
		}
		ui.Text(c, msg).Grow(1).FontSize(11).TextColor(msgColor)
		if ui.Button(c.Key("quit"), "退出").Clicked() {
			if a.onQuit != nil {
				a.onQuit()
			}
		}
	})
}

func diagRow(c *ui.Context, t *ui.Theme, label, value string, valColor ui.Color) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(t.TextMuted)
		ui.Spacer(c)
		ui.Text(c, value).FontSize(12).TextColor(valColor)
	})
}

func statusBadgeStyle(t *ui.Theme, state lockdown.State) (string, ui.Color, ui.Color) {
	switch state {
	case lockdown.StateProtected:
		return "已保护", t.Success, t.AccentText
	case lockdown.StateBlocked:
		return "已阻断", t.Danger, t.AccentText
	case lockdown.StateRecoverable:
		return "待重绑", t.Warning, t.AccentText
	case lockdown.StatePartial:
		return "部分生效", t.Warning, t.AccentText
	default:
		return "未锁定", t.Border, t.Text
	}
}

func statusSummary(t *ui.Theme, snap lockdown.Snapshot) (string, string, ui.Color) {
	switch snap.State {
	case lockdown.StateProtected:
		desc := fmt.Sprintf("已将 /2 路由绑定至 %s 并写入内核 /1 Reject 路由；Surge 退出或崩溃时将零延迟断网。", snap.VIFInterface)
		if !snap.HelperInstalled {
			desc += "（未安装 Helper 时，Surge 重启后需手动点「重新绑定」恢复）"
		}
		return "已保护 · 正常联网", desc, t.Success
	case lockdown.StateBlocked:
		return "断路保护已触发 · 外网已阻断",
			"Surge 虚拟网卡已断开，所有非豁免公网流量均被内核拦截。恢复 Surge 增强模式或点击下方 Release。",
			t.Danger
	case lockdown.StateRecoverable:
		return fmt.Sprintf("Surge 已恢复 (%s) · 等待重新绑定", snap.VIFInterface),
			"Surge 已重建虚拟网卡。点击下方立即恢复联网（安装后台 Helper 后此过程将全自动完成）。",
			t.Warning
	case lockdown.StatePartial:
		return "Reject 路由不完整",
			"仅检测到部分拒绝路由，建议先点击 Release 清理，再重新开启 Lockdown。",
			t.Warning
	default:
		if snap.ReadyToLock() {
			return fmt.Sprintf("已检测到 Surge VIF (%s) · 可直接开启", snap.VIFInterface),
				"点击下方按钮将自动绑定 /2 路由并写入内核 /1 Reject 保护，无需修改任何 Surge 配置。",
				t.Text
		}
		return "未检测到 Surge 增强模式",
			"请先打开 Surge 并启用增强模式（VIF），本软件会自动识别虚拟网卡。",
			t.Warning
	}
}

func formatProbe(t *ui.Theme, snap lockdown.Snapshot) (string, ui.Color) {
	p := snap.Probe
	if p.Interface == "" {
		return "未知", t.TextMuted
	}
	if p.Rejected {
		return fmt.Sprintf("%s [REJECT 拦截]", p.Interface), t.Danger
	}
	if strings.HasPrefix(p.Interface, "utun") {
		if p.Mask == "192.0.0.0" {
			return fmt.Sprintf("%s (/2 代理)", p.Interface), t.Success
		}
		return fmt.Sprintf("%s (%s)", p.Interface, p.Mask), t.Text
	}
	return fmt.Sprintf("%s [直连]", p.Interface), t.Warning
}

func formatExemptRoutes(routes []lockdown.LocalRoute) string {
	if len(routes) == 0 {
		return "仅本机回环 (127/8)"
	}
	var parts []string
	for i, r := range routes {
		if i >= 3 {
			parts = append(parts, fmt.Sprintf("+%d", len(routes)-3))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %s", r.Kind, r.Destination))
	}
	return strings.Join(parts, " · ")
}
