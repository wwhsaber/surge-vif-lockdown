package lockdown

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"time"
)

// isRelevantRouteEvent filters `/sbin/route -n monitor` lines to real table/interface
// mutations and ignores noisy lookup messages (RTM_GET, RTM_MISS).
func isRelevantRouteEvent(line string) bool {
	for _, prefix := range []string{
		"RTM_ADD:",
		"RTM_DELETE:",
		"RTM_CHANGE:",
		"RTM_IFINFO:",
		"RTM_NEWADDR:",
		"RTM_DELADDR:",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

// WatchRouteEvents streams real-time macOS kernel routing table mutation signals via
// `/sbin/route -n monitor`. It restarts automatically on unexpected exit until ctx is done.
func WatchRouteEvents(ctx context.Context) <-chan struct{} {
	ch := make(chan struct{}, 1)
	go func() {
		defer close(ch)
		for {
			if ctx.Err() != nil {
				return
			}
			runRouteMonitorOnce(ctx, ch)
			select {
			case <-ctx.Done():
				return
			case <-time.After(1 * time.Second):
			}
		}
	}()
	return ch
}

func runRouteMonitorOnce(ctx context.Context, ch chan<- struct{}) {
	cmd := exec.CommandContext(ctx, "/sbin/route", "-n", "monitor")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if isRelevantRouteEvent(strings.TrimSpace(scanner.Text())) {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	_ = cmd.Wait()
}
