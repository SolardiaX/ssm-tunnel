package plugin

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// maxOutput caps the output RunOnce collects, so huge output from an instance cannot exhaust memory.
const maxOutput = 1 << 20

type limitedBuffer struct {
	buf bytes.Buffer
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if room := maxOutput - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// RunOnce starts the plugin for a non-interactive session (such as AWS-StartNonInteractiveCommand),
// waits for it to finish, and returns stdout. When ctx ends, the whole process group is ended. The
// output may be sensitive (callers must keep it out of logs).
func RunOnce(ctx context.Context, spec Spec) (string, error) {
	cmd, input, err := spec.command()
	if err != nil {
		return "", err
	}
	cmd.Env = os.Environ()
	var stdin io.WriteCloser
	if input != nil {
		if stdin, err = cmd.StdinPipe(); err != nil {
			return "", err
		}
	}
	var stdout, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	configureCmd(cmd)
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start %s: %w", Binary, err)
	}
	if stdin != nil {
		if err := feed(stdin, input); err != nil {
			cmd.Process.Kill()
			cmd.Wait()
			return "", err
		}
	}
	group, err := newProcessGroup(cmd)
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return "", err
	}
	defer group.close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		group.terminate()
		select {
		case <-done:
		case <-time.After(StopGrace):
			group.kill()
			<-done
		}
		return stdout.buf.String(), ctx.Err()
	}
	if err != nil {
		return stdout.buf.String(), fmt.Errorf("%s failed: %w (%s)", Binary, err, lastLine(stderr.buf.String()))
	}
	return stdout.buf.String(), nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
