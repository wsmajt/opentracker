//go:build darwin || dragonfly || freebsd || linux || netbsd || openbsd

package antigravity

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const supportsProcessGroups = true

func run(ctx context.Context, binary, dir string, env []string, limit int, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	read, write, err := os.Pipe()
	if err != nil {
		return "", errors.New("could not capture agy output")
	}
	defer func() { _ = read.Close() }()
	cmd := exec.Command(binary, args...)
	cmd.Dir, cmd.Env, cmd.Stdout = dir, env, write
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = cmd.Start()
	_ = write.Close()
	if err != nil {
		return "", ErrUnresolvable
	}
	pid := cmd.Process.Pid
	stopGroup := func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	type result struct {
		data []byte
		err  error
	}
	output := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(read, int64(limit)+1))
		if len(data) > limit {
			err = errOutputLimit
		}
		output <- result{data, err}
	}()
	stopAndWait := func() {
		stopGroup()
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-waited: //nolint:errcheck // Exit status after forced cancellation cannot change the original failure.
		case <-timer.C:
		}
	}
	var captured result
	for {
		select {
		case <-ctx.Done():
			stopAndWait()
			return "", ctx.Err()
		case captured = <-output:
			if captured.err != nil {
				stopAndWait()
				return "", safeReadError(captured.err)
			}
			output = nil
		case err := <-waited:
			stopGroup()
			if output != nil {
				timer := time.NewTimer(time.Second)
				defer timer.Stop()
				select {
				case captured = <-output:
				case <-ctx.Done():
					return "", ctx.Err()
				case <-timer.C:
					return "", errors.New("agy output did not close")
				}
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if captured.err != nil {
				return "", safeReadError(captured.err)
			}
			if err != nil {
				return "", errors.New("agy did not complete successfully; check that you can run agy and are signed in")
			}
			return string(captured.data), nil
		}
	}
}

func safeReadError(err error) error {
	if errors.Is(err, errOutputLimit) {
		return errOutputLimit
	}
	return errors.New("could not read agy output")
}
