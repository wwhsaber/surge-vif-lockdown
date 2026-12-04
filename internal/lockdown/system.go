package lockdown

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ErrAuthCanceled is returned when the user dismisses the macOS admin password dialog.
var ErrAuthCanceled = errors.New("用户取消了管理员授权")

// ErrNoActiveVIF is returned when Lock or Rebind is called without --force while no Surge VIF is active.
var ErrNoActiveVIF = errors.New("未检测到 Surge 增强模式虚拟网卡（utun），请先在 Surge 中开启增强模式")

var validUtunName = regexp.MustCompile(`^utun[0-9]+$`)

// LockOptions configures Lock behavior.
type LockOptions struct {
	BlockIPv6 bool
	Force     bool
}

// Service abstracts system route inspection and mutation so UI and CLI stay testable.
type Service interface {
	Inspect(ctx context.Context) Snapshot
	Lock(ctx context.Context, opts LockOptions) error
	Rebind(ctx context.Context) error
	Release(ctx context.Context) error
	InstallHelper(ctx context.Context, execPath string, blockIPv6 bool) error
	UninstallHelper(ctx context.Context) error
}

// SystemService executes real macOS route, netstat, and launchctl operations.
type SystemService struct{}

// NewSystemService creates a SystemService for macOS.
func NewSystemService() *SystemService {
	return &SystemService{}
}

// Inspect reads the live macOS IPv4/IPv6 routing tables and probes 1.1.1.1 without root.
func (s *SystemService) Inspect(ctx context.Context) Snapshot {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
	}

	v4Out, err := runCommand(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet")
	if err != nil {
		return Snapshot{
			CheckedAt: time.Now(),
			State:     StateUnlocked,
			Err:       fmt.Sprintf("读取 IPv4 路由表失败: %v", err),
		}
	}
	v6Out, _ := runCommand(ctx, "/usr/sbin/netstat", "-rn", "-f", "inet6")
	probeOut, _ := runCommand(ctx, "/sbin/route", "-n", "get", "1.1.1.1")

	_, statErr := os.Stat(HelperPlistPath)
	return ParseSnapshot(v4Out, v6Out, probeOut, statErr == nil)
}

// Lock binds the 4 /2 routes to Surge's active utun interface (if present) and installs
// the /1 Reject Routes into the macOS kernel routing table — requiring zero Surge config.
func (s *SystemService) Lock(ctx context.Context, opts LockOptions) error {
	snap := s.Inspect(ctx)
	if !opts.Force && !snap.ReadyToLock() {
		return ErrNoActiveVIF
	}

	var cmds []string

	// 1. Bind /2 routes directly to Surge's utun interface first so traffic stays online.
	// When Surge exits or crashes, macOS kernel automatically purges routes bound to that utun.
	if snap.VIFInterface != "" && validUtunName.MatchString(snap.VIFInterface) {
		for _, net := range v4VIFNets {
			cmds = append(cmds,
				fmt.Sprintf("/sbin/route -n delete -net %s >/dev/null 2>&1 || true", net),
				fmt.Sprintf("/sbin/route -n add -net %s -interface %s", net, snap.VIFInterface),
			)
		}
	}

	// 2. Install kernel-resident /1 Reject Routes as the kill-switch safety net.
	for _, net := range v4RejectNets {
		cmds = append(cmds,
			fmt.Sprintf("/sbin/route -n delete -net %s >/dev/null 2>&1 || true", net),
			fmt.Sprintf("/sbin/route -n add -reject -net %s 127.0.0.1", net),
		)
	}
	if opts.BlockIPv6 {
		for _, net := range v6RejectNets {
			cmds = append(cmds,
				fmt.Sprintf("/sbin/route -n delete -inet6 -net %s >/dev/null 2>&1 || true", net),
				fmt.Sprintf("/sbin/route -n add -inet6 -reject -net %s ::1", net),
			)
		}
	}
	return runPrivilegedShell(ctx, strings.Join(cmds, " && "))
}

// Rebind attaches the 4 /2 routes to the currently active Surge utun interface after Surge recovers.
func (s *SystemService) Rebind(ctx context.Context) error {
	snap := s.Inspect(ctx)
	if snap.VIFInterface == "" || !validUtunName.MatchString(snap.VIFInterface) {
		return ErrNoActiveVIF
	}
	var cmds []string
	for _, net := range v4VIFNets {
		cmds = append(cmds,
			fmt.Sprintf("/sbin/route -n delete -net %s >/dev/null 2>&1 || true", net),
			fmt.Sprintf("/sbin/route -n add -net %s -interface %s", net, snap.VIFInterface),
		)
	}
	return runPrivilegedShell(ctx, strings.Join(cmds, " && "))
}

// Release removes all /1 Reject Routes and /2 VIF routes we installed, restoring default routing.
func (s *SystemService) Release(ctx context.Context) error {
	var cmds []string
	for _, net := range v4RejectNets {
		cmds = append(cmds, fmt.Sprintf("/sbin/route -n delete -net %s >/dev/null 2>&1 || true", net))
	}
	for _, net := range v6RejectNets {
		cmds = append(cmds, fmt.Sprintf("/sbin/route -n delete -inet6 -net %s >/dev/null 2>&1 || true", net))
	}
	for _, net := range v4VIFNets {
		cmds = append(cmds, fmt.Sprintf("/sbin/route -n delete -net %s >/dev/null 2>&1 || true", net))
	}
	return runPrivilegedShell(ctx, strings.Join(cmds, "; "))
}

// InstallHelper installs and starts a root LaunchDaemon running `watch` so Surge restarts
// automatically rebind /2 routes without password prompts, and lockdown persists across reboots.
func (s *SystemService) InstallHelper(ctx context.Context, execPath string, blockIPv6 bool) error {
	absExec, err := filepath.Abs(execPath)
	if err != nil {
		return fmt.Errorf("解析程序路径失败: %w", err)
	}
	tmpFile, err := os.CreateTemp("", "vif-lockdown-helper-*.plist")
	if err != nil {
		return fmt.Errorf("创建临时 plist 失败: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.WriteString(RenderHelperPlist(absExec, blockIPv6)); err != nil {
		tmpFile.Close()
		return fmt.Errorf("写入 plist 失败: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	script := strings.Join([]string{
		fmt.Sprintf("/bin/launchctl bootout system/%s >/dev/null 2>&1 || true", HelperLabel),
		fmt.Sprintf("/bin/cp %s %s", shellQuote(tmpPath), shellQuote(HelperPlistPath)),
		fmt.Sprintf("/usr/sbin/chown root:wheel %s", shellQuote(HelperPlistPath)),
		fmt.Sprintf("/bin/chmod 644 %s", shellQuote(HelperPlistPath)),
		fmt.Sprintf("/bin/launchctl bootstrap system %s", shellQuote(HelperPlistPath)),
	}, " && ")
	return runPrivilegedShell(ctx, script)
}

// UninstallHelper stops and removes the root LaunchDaemon helper.
func (s *SystemService) UninstallHelper(ctx context.Context) error {
	script := strings.Join([]string{
		fmt.Sprintf("/bin/launchctl bootout system/%s >/dev/null 2>&1 || true", HelperLabel),
		fmt.Sprintf("/bin/rm -f %s", shellQuote(HelperPlistPath)),
	}, " && ")
	return runPrivilegedShell(ctx, script)
}

func runCommand(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return stdout.String(), fmt.Errorf("%w: %s", err, msg)
		}
		return stdout.String(), err
	}
	return stdout.String(), nil
}

// runPrivilegedShell executes shellScript directly if already root, otherwise invokes
// the native macOS administrator authorization dialog via osascript.
func runPrivilegedShell(ctx context.Context, shellScript string) error {
	if os.Geteuid() == 0 {
		_, err := runCommand(ctx, "/bin/sh", "-c", shellScript)
		return err
	}

	appleScript := fmt.Sprintf("do shell script %s with administrator privileges", appleScriptString(shellScript))
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", appleScript)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if strings.Contains(errText, "-128") || strings.Contains(strings.ToLower(errText), "canceled") {
			return ErrAuthCanceled
		}
		if errText != "" {
			return errors.New(errText)
		}
		return err
	}
	return nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func appleScriptString(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}
