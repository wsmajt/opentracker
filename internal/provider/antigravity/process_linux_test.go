package antigravity

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRunStopsChildOnExitOverflowAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		name, afterSpawn string
		wantError        error
	}{
		{"normal exit", "printf 'ok'", nil},
		{"output overflow", "printf 'too much output'; wait", errOutputLimit},
		{"deadline", "wait", context.DeadlineExceeded},
		{"cancellation", "wait", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := stubAGY(t, `/bin/sleep 8 &
printf '%s\n' "$!" > child.pid
`+tc.afterSpawn+"\n")
			duration := 3 * time.Second
			if tc.wantError == context.DeadlineExceeded {
				duration = 500 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(t.Context(), duration)
			defer cancel()
			pidPath := filepath.Join(dir, "child.pid")
			if tc.wantError == context.Canceled {
				go func() {
					ticker := time.NewTicker(5 * time.Millisecond)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							if b, _ := os.ReadFile(pidPath); strings.HasSuffix(string(b), "\n") {
								cancel()
								return
							}
						}
					}
				}()
			}
			got, err := run(ctx, filepath.Join(dir, "agy"), dir, []string{}, 8)
			if !errors.Is(err, tc.wantError) || (err == nil && got != "ok") {
				t.Errorf("run() = %q, %v; want error %v", got, err, tc.wantError)
			}
			b, err := os.ReadFile(pidPath)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
			if err != nil || pid <= 1 {
				t.Fatalf("invalid child PID: %q", b)
			}
			statPath := filepath.Join("/proc", strconv.Itoa(pid), "stat")
			deadline := time.Now().Add(time.Second)
			for {
				stat, err := os.ReadFile(statPath)
				_, state, _ := strings.Cut(string(stat), ") ")
				if errors.Is(err, os.ErrNotExist) || strings.HasPrefix(state, "Z ") || strings.HasPrefix(state, "X ") {
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("child %d is still running after cleanup", pid)
				}
				time.Sleep(5 * time.Millisecond)
			}
		})
	}
}
