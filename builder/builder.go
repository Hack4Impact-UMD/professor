package builder

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Hack4Impact-UMD/professor/sandbox"
	"github.com/Hack4Impact-UMD/professor/util"
)

const buildConfigDirName = "build_config"

const (
	installTimeout = 5 * time.Minute
	buildTimeout   = 5 * time.Minute
)

func runBuildCommand(ctx context.Context, sb sandbox.Sandbox, dir string, env []string, name string, args ...string) (string, error) {
	ar := make([]string, 0)
	ar = append(ar, name)
	ar = append(ar, args...)
	stdout, stderr, err := sb.Exec(ctx, &sandbox.SandboxCommand{
		Args: ar,
		Dir:  dir,
		Env:  util.EnvMap(env),
	})
	out := string(stdout) + string(stderr)

	if ctx.Err() == context.DeadlineExceeded {
		return out, fmt.Errorf("%s timed out after %s", name, deadlineFor(ctx))
	}

	return out, err
}

func deadlineFor(ctx context.Context) time.Duration {
	if dl, ok := ctx.Deadline(); ok {
		return time.Until(dl).Round(time.Second)
	}
	return 0
}

func InstallDeps(ctx context.Context, sb sandbox.Sandbox, repoDir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()

	out, err := runBuildCommand(ctx, sb, repoDir, util.SandboxedCommandEnv(), "pnpm", "install", "--ignore-scripts")
	if err != nil {
		return out, err
	}

	return out, err
}

func BuildAssessment(ctx context.Context, sb sandbox.Sandbox, assessmentDir string, testDir string) (string, error) {

	binDir := filepath.Join(assessmentDir, "node_modules", ".bin")

	ctx, cancel := context.WithTimeout(ctx, buildTimeout)
	defer cancel()

	tscOut, err := runBuildCommand(ctx, sb, assessmentDir, util.SandboxedEnv(), filepath.Join(binDir, "tsc"), "-b")
	if err != nil {
		return tscOut, err
	}

	viteOut, err := runBuildCommand(ctx, sb, assessmentDir, util.SandboxedEnv(), filepath.Join(binDir, "vite"), "build")

	out := tscOut + viteOut

	if err != nil {
		return out, err
	}

	return out, nil
}
