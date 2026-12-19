package grade

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Hack4Impact-UMD/professor/builder"
	"github.com/Hack4Impact-UMD/professor/git"
	"github.com/Hack4Impact-UMD/professor/playwright"
	"github.com/Hack4Impact-UMD/professor/sandbox"
	"github.com/Hack4Impact-UMD/professor/serve"
	"github.com/Hack4Impact-UMD/professor/util"
	"golang.org/x/sync/errgroup"
)

type cloneResult struct {
	AssessmentDir string
	TestDir       string
}

func (c cloneResult) cleanup() {
	if c.AssessmentDir != "" {
		os.RemoveAll(c.AssessmentDir)
	}
	if c.TestDir != "" {
		os.RemoveAll(c.TestDir)
	}
}

const MAX_REPO_SIZE_MB = 10

const sandboxDestroyTimeout = time.Minute

func cloneWithSizeCheck(ctx context.Context, sb sandbox.Sandbox, path string, dest string, pat string) error {
	size, err := git.GetRepoSizeKB(path)

	if err != nil {
		return fmt.Errorf("failed to get repo details: %w", err)
	}

	if size > MAX_REPO_SIZE_MB*1024 {
		return errors.New("repo too large")
	}

	return git.CloneRepo(ctx, sb, path, dest, pat)
}

func cloneRepos(ctx context.Context, sb sandbox.Sandbox, sandboxDir string, jobId string, assessmentRepoPath string, testRepoPath string, logger *slog.Logger) (cloneResult, error) {
	pat := os.Getenv("GITHUB_PAT")

	result := cloneResult{}
	var err error
	if result.AssessmentDir, err = os.MkdirTemp(sandboxDir, "job-assessment-*"); err != nil {
		return cloneResult{}, err
	}
	if result.TestDir, err = os.MkdirTemp(sandboxDir, "job-tests-*"); err != nil {
		result.cleanup()
		return cloneResult{}, err
	}
	assessmentDir, testDir := result.AssessmentDir, result.TestDir

	wg := errgroup.Group{}

	logger.Info("cloning repos", "jobId", jobId, "assessmentRepo", assessmentRepoPath, "testRepo", testRepoPath, "assessmentDir", assessmentDir, "testDir", testDir)

	wg.Go(func() error {
		if err := cloneWithSizeCheck(ctx, sb, assessmentRepoPath, assessmentDir, pat); err != nil {
			logger.Error("assessment clone failed", "jobId", jobId, "repo", assessmentRepoPath, "err", err)
			return err
		}
		return nil
	})
	wg.Go(func() error {
		if err := cloneWithSizeCheck(ctx, sb, testRepoPath, testDir, pat); err != nil {
			logger.Error("test repo clone failed", "jobId", jobId, "repo", testRepoPath, "err", err)
			return err
		}
		return nil
	})

	if err := wg.Wait(); err != nil {
		result.cleanup()
		return cloneResult{}, err
	}

	logger.Info("repos cloned", "jobId", jobId, "assessmentDir", assessmentDir, "testDir", testDir)

	return result, nil
}

func startSandboxes(ctx context.Context, logger *slog.Logger, sbs ...sandbox.Sandbox) (destroy func(), err error) {
	destroy = func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sandboxDestroyTimeout)
		defer cancel()
		for _, sb := range sbs {
			if err := sb.Destroy(ctx); err != nil {
				logger.Error("sandbox destroy failed", "err", err)
			}
		}
	}

	var wg errgroup.Group
	for _, sb := range sbs {
		wg.Go(func() error { return sb.Start(ctx) })
	}
	if err := wg.Wait(); err != nil {
		destroy()
		return nil, fmt.Errorf("starting sandbox: %w", err)
	}
	return destroy, nil
}

func createSandboxMount() (string, []sandbox.MountPoint, error) {
	sandboxDir, err := os.MkdirTemp("", "sandbox-*")
	if err != nil {
		return "", nil, err
	}
	mount := []sandbox.MountPoint{
		{
			SourcePath: sandboxDir,
			DestPath:   sandboxDir,
			ReadOnly:   false,
		},
	}

	return sandboxDir, mount, nil
}

func createDockerSandboxes(name string, sandboxDir string, mount []sandbox.MountPoint) (sandbox.DockerSandbox, sandbox.DockerSandbox) {
	dockerSandboxEgress := sandbox.NewDocker(name+"-egress", "h4i-umd/professor:latest", sandboxDir, mount, true)
	dockerSandboxNoEgress := sandbox.NewDocker(name+"-no-egress", "h4i-umd/professor:latest", sandboxDir, mount, false)
	// needs to be host user so that we can read/write appropriately
	user := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	dockerSandboxEgress.User = user
	dockerSandboxNoEgress.User = user
	return dockerSandboxEgress, dockerSandboxNoEgress
}

func createCloudRunSandboxes(name string, sandboxDir string, mount []sandbox.MountPoint) (sandbox.CloudRunSandbox, sandbox.CloudRunSandbox) {
	crSandboxEgress := sandbox.NewCloudRun(name+"-egress", sandboxDir, mount, true)
	crSandboxNoEgress := sandbox.NewCloudRun(name+"-no-egress", sandboxDir, mount, false)
	return crSandboxEgress, crSandboxNoEgress
}

func createSandboxes(jobId string, sandboxDir string, mount []sandbox.MountPoint, dev bool) (sandbox.Sandbox, sandbox.Sandbox) {
	var egressSandbox sandbox.Sandbox = nil   // for clone + install
	var noEgressSandbox sandbox.Sandbox = nil // for build + grade
	name := fmt.Sprintf("sandbox-%v", jobId)

	if dev {
		es, nes := createDockerSandboxes(name, sandboxDir, mount)
		egressSandbox = &es
		noEgressSandbox = &nes
	} else {
		es, nes := createCloudRunSandboxes(name, sandboxDir, mount)
		egressSandbox = &es
		noEgressSandbox = &nes
	}

	return egressSandbox, noEgressSandbox
}

func RunGradingJobLocal(ctx context.Context, jobId string, assessmentRepoDir string, testRepoDir string, reporter playwright.GradingJobReporter, logger *slog.Logger) error {
	assessmentRepoDir, err := filepath.Abs(assessmentRepoDir)
	if err != nil {
		return err
	}
	testRepoDir, err = filepath.Abs(testRepoDir)
	if err != nil {
		return err
	}

	sandboxDir, mounts, err := createSandboxMount()
	if err != nil {
		return err
	}

	mounts = append(mounts,
		sandbox.MountPoint{SourcePath: assessmentRepoDir, DestPath: assessmentRepoDir},
		sandbox.MountPoint{SourcePath: testRepoDir, DestPath: testRepoDir},
	)
	egress, noEgress := createDockerSandboxes(fmt.Sprintf("sandbox-%v", jobId), sandboxDir, mounts)

	destroy, err := startSandboxes(ctx, logger, &noEgress)
	if err != nil {
		return err
	}
	defer destroy()
	reporter.OnGradeStart(jobId)

	reporter.OnInstallStart(jobId)

	assessmentInstallOut, testInstallOut, err := installDeps(ctx, &egress, assessmentRepoDir, testRepoDir, logger)
	reporter.OnInstallEnd(jobId, fmt.Sprintf("Assessment:\n%s\nTests:\n%s", assessmentInstallOut, testInstallOut), err)
	if err != nil {
		return err
	}

	return grade(ctx, &noEgress, jobId, assessmentRepoDir, testRepoDir, reporter, logger)
}

func RunGradingJob(ctx context.Context, jobId string, assessmentRepoPath string, testRepoPath string, reporter playwright.GradingJobReporter, logger *slog.Logger) error {
	logger.Info("running grading job", "jobId", jobId)
	reporter.OnGradeStart(jobId)

	sandboxDir, mount, err := createSandboxMount()
	if err != nil {
		return err
	}

	egressSandbox, noEgressSandbox := createSandboxes(jobId, sandboxDir, mount, os.Getenv("DEV") == "true")
	destroy, err := startSandboxes(ctx, logger, egressSandbox, noEgressSandbox)
	if err != nil {
		logger.Error("sandbox start failed", "jobId", jobId, "err", err)
		return err
	}
	defer destroy()

	reporter.OnCloneStart(jobId, assessmentRepoPath, testRepoPath)
	clone, err := cloneRepos(ctx, egressSandbox, sandboxDir, jobId, assessmentRepoPath, testRepoPath, logger)
	reporter.OnCloneEnd(jobId, assessmentRepoPath, testRepoPath, err)
	if err != nil {
		return err
	}
	defer clone.cleanup()

	logger.Info("installing dependencies", "jobId", jobId)
	reporter.OnInstallStart(jobId)

	assessmentInstallOut, testInstallOut, err := installDeps(ctx, egressSandbox, clone.AssessmentDir, clone.TestDir, logger)
	reporter.OnInstallEnd(jobId, fmt.Sprintf("Assessment:\n%s\nTests:\n%s", assessmentInstallOut, testInstallOut), err)
	if err != nil {
		return err
	}
	logger.Info("dependencies installed", "jobId", jobId)

	return grade(ctx, noEgressSandbox, jobId, clone.AssessmentDir, clone.TestDir, reporter, logger)
}

func installDeps(ctx context.Context, sb sandbox.Sandbox, assessmentDir string, testDir string, logger *slog.Logger) (string, string, error) {
	dirs := [2]string{assessmentDir, testDir}
	outs := [2]string{}

	var wg errgroup.Group
	for i, dir := range dirs {
		wg.Go(func() error {
			logger.Info("installing deps", "dir", dir)
			out, err := builder.InstallDeps(ctx, sb, dir)
			outs[i] = out
			if err != nil {
				logger.Error("dep install failed", "dir", dir, "output", out, "err", err)
			}
			return err
		})
	}

	err := wg.Wait()
	return outs[0], outs[1], err
}

func grade(ctx context.Context, sb sandbox.Sandbox, jobId string, assessmentDir string, testDir string, reporter playwright.GradingJobReporter, logger *slog.Logger) error {
	logger.Info("building assessment", "jobId", jobId)
	reporter.OnBuildStart(jobId)
	buildOut, err := builder.BuildAssessment(ctx, sb, assessmentDir, testDir)
	reporter.OnBuildEnd(jobId, buildOut, err)
	if err != nil {
		logger.Error("build failed", "jobId", jobId, "output", buildOut, "err", err)
		return err
	}
	logger.Info("assessment built", "jobId", jobId)

	port, stop, err := serve.ServeAssessment(ctx, sb, filepath.Join(assessmentDir, "dist"))
	if err != nil {
		reporter.OnServe(jobId, err)
		logger.Error("serve failed", "jobId", jobId, "err", err)
		return err
	}
	defer stop()
	logger.Info("serving assessment", "jobId", jobId, "port", port)

	if err := util.WaitForPort(ctx, sb, port, 5*time.Second); err != nil {
		reporter.OnServe(jobId, err)
		logger.Error("file server did not respond within timeout", "jobId", jobId, "port", port)
		return err
	}
	logger.Info("assessment server ready", "jobId", jobId, "port", port)

	reporter.OnServe(jobId, nil)

	if err := playwright.RunPlaywrightTests(ctx, sb, jobId, testDir, port, reporter, logger); err != nil {
		logger.Error("playwright tests failed", "jobId", jobId, "err", err)
		return err
	}

	logger.Info("grading complete", "jobId", jobId)
	return nil
}
