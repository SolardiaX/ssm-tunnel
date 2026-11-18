package plugin

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// maxOutput 是 RunOnce 收集输出的上限，防止实例返回巨量输出把内存撑爆。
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

// RunOnce 启动 plugin 跑一个非交互的会话（比如 AWS-StartNonInteractiveCommand），等它结束并返回 stdout。
// ctx 结束时结束整个进程组。输出可能含敏感内容（调用方负责不写进日志）。
func RunOnce(ctx context.Context, spec Spec) (string, error) {
	cmd := exec.Command(spec.Path, spec.args()...)
	cmd.Env = os.Environ()
	cmd.Stdin = nil
	var stdout, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	configureCmd(cmd)
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("启动 %s：%w", Binary, err)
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
		return stdout.buf.String(), fmt.Errorf("%s 失败：%w（%s）", Binary, err, lastLine(stderr.buf.String()))
	}
	return stdout.buf.String(), nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
