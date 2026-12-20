package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"io"
	"os/exec"
	"strings"
	"time"
)

type SandboxCommand struct {
	Args []string
	Dir  string
	Env  map[string]string
}

func SandboxCmd(cmd string, arg ...string) SandboxCommand {
	args := make([]string, 0)
	args = append(args, cmd)
	args = append(args, arg...)
	return SandboxCommand{
		Args: args,
	}
}

type MountPoint struct {
	SourcePath string
	DestPath   string
	ReadOnly   bool
}

func (p *MountPoint) Arg() []string {
	//type=bind,src=<abs-host-path>,dst=<abs-path>[,readonly]
	fields := []string{"type=bind", "src=" + p.SourcePath, "dst=" + p.DestPath}
	if p.ReadOnly {
		fields = append(fields, "readonly")
	}
	var sb strings.Builder
	w := csv.NewWriter(&sb)
	_ = w.Write(fields)
	w.Flush()
	mountDesc := strings.TrimSuffix(sb.String(), "\n")

	return []string{"--mount", mountDesc}
}

type Sandbox interface {
	Start(ctx context.Context) error
	Exec(ctx context.Context, cmd *SandboxCommand) (stdout []byte, stderr []byte, err error)
	ExecPipe(ctx context.Context, cmd *SandboxCommand) (stdout io.ReadCloser, stderr io.ReadCloser, wait func() error, err error)
	Destroy(ctx context.Context) error
}

func run(c *exec.Cmd) (stdout []byte, stderr []byte, err error) {
	var o, e bytes.Buffer
	c.Stdout, c.Stderr = &o, &e
	err = c.Run()
	return o.Bytes(), e.Bytes(), err
}

func startPiped(c *exec.Cmd) (stdout io.ReadCloser, stderr io.ReadCloser, wait func() error, err error) {
	stdout, err = c.StdoutPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	stderr, err = c.StderrPipe()
	if err != nil {
		return nil, nil, nil, err
	}
	if err := c.Start(); err != nil {
		return nil, nil, nil, err
	}
	return stdout, stderr, c.Wait, nil
}

const execIDEnv = "PROFESSOR_EXEC_ID"

const killExecScript = `for p in /proc/[0-9]*; do
	if tr '\0' '\n' < "$p/environ" 2>/dev/null | grep -qx "` + execIDEnv + `=$1"; then
		kill -KILL "${p#/proc/}" 2>/dev/null
	fi
done
exit 0`

const killExecTimeout = 10 * time.Second

func newExecID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func killExecArgs(execID string) []string {
	return []string{"sh", "-c", killExecScript, "sh", execID}
}

func killTreeOnCancel(c *exec.Cmd, kill func(ctx context.Context) *exec.Cmd) {
	c.Cancel = func() error {
		ctx, cancel := context.WithTimeout(context.Background(), killExecTimeout)
		defer cancel()
		kill(ctx).Run()
		return c.Process.Kill()
	}
}
