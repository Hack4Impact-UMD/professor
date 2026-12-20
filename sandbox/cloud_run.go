package sandbox

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os/exec"
)

const sandboxBin = "/usr/local/gcp/bin/sandbox"

type CloudRunSandbox struct {
	Name   string
	Dir    string
	Mounts []MountPoint
	Net    bool
	Env    map[string]string
	// Home overrides HOME for every exec. Commands forward the service's own
	// HOME, which the sandbox's user can't access.
	Home string
}

var _ Sandbox = &CloudRunSandbox{}

func buildStartArgs(s *CloudRunSandbox) []string {
	mountArgs := make([]string, 0)

	for _, mount := range s.Mounts {
		mountArgs = append(mountArgs, mount.Arg()...)
	}

	args := []string{
		"run", "--detach", "--stdin=false", "-w", s.Dir,
	}

	args = append(args, mountArgs...)
	for k, v := range s.Env {
		args = append(args, "-e", fmt.Sprintf("%v=%v", k, v))
	}
	if s.Net {
		args = append(args, "--allow-egress")
	}

	args = append(args, s.Name)

	return args
}

func buildExecArgs(s *CloudRunSandbox, cmd *SandboxCommand, execID string) []string {
	args := []string{"exec", "--stdin=false"}
	// Without -w, the CLI runs the command in the host's cwd.
	if cmd.Dir != "" {
		args = append(args, "-w", cmd.Dir)
	}
	if execID != "" {
		args = append(args, "--env", fmt.Sprintf("%v=%v", execIDEnv, execID))
	}
	env := maps.Clone(cmd.Env)
	if s.Home != "" {
		if env == nil {
			env = map[string]string{}
		}
		env["HOME"] = s.Home
	}
	for k, v := range env {
		args = append(args, "--env", fmt.Sprintf("%v=%v", k, v))
	}
	args = append(args, s.Name, "--")
	args = append(args, cmd.Args...)
	return args
}

func NewCloudRun(name string, dir string, mounts []MountPoint, netAccess bool) CloudRunSandbox {
	return CloudRunSandbox{
		Name:   name,
		Dir:    dir,
		Net:    netAccess,
		Mounts: mounts,
	}
}

func (s *CloudRunSandbox) Start(ctx context.Context) error {
	args := buildStartArgs(s)
	out, err := exec.CommandContext(ctx, sandboxBin, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("sandbox start (%s): %w: %s", s.Name, err, out)
	}

	return nil
}

func (s *CloudRunSandbox) execCommand(ctx context.Context, cmd *SandboxCommand) *exec.Cmd {
	execID := newExecID()
	c := exec.CommandContext(ctx, sandboxBin, buildExecArgs(s, cmd, execID)...)
	killTreeOnCancel(c, func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, sandboxBin, buildExecArgs(s, &SandboxCommand{Args: killExecArgs(execID)}, "")...)
	})
	return c
}

func (s *CloudRunSandbox) Exec(ctx context.Context, cmd *SandboxCommand) (stdout []byte, stderr []byte, err error) {
	return run(s.execCommand(ctx, cmd))
}

func (s *CloudRunSandbox) ExecPipe(ctx context.Context, cmd *SandboxCommand) (stdout io.ReadCloser, stderr io.ReadCloser, wait func() error, err error) {
	return startPiped(s.execCommand(ctx, cmd))
}

func (s *CloudRunSandbox) Destroy(ctx context.Context) error {
	out, err := exec.CommandContext(ctx, sandboxBin, "delete", "--force", s.Name).CombinedOutput()

	if err != nil {
		return fmt.Errorf("sandbox destory (%s): %w: %s", s.Name, err, out)
	}

	return nil
}
