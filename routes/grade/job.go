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

type workspace struct {
	Root          string
	AssessmentDir string
	TestDir       string
	OutputDir     string
	HomeDir       string
	BuildHomeDir  string
}

func newWorkspace(assessmentDir string, testDir string) (workspace, error) {
	root, err := os.MkdirTemp("", "sandbox-*")
	if err != nil {
		return workspace{}, err
	}
	w := workspace{Root: root, AssessmentDir: assessmentDir, TestDir: testDir, OutputDir: filepath.Join(root, "output"), HomeDir: filepath.Join(root, "home"), BuildHomeDir: filepath.Join(root, "build-home")}
	toCreate := []string{w.OutputDir, w.HomeDir, w.BuildHomeDir}
	if w.AssessmentDir == "" {
		w.AssessmentDir = filepath.Join(root, "assessment")
		toCreate = append(toCreate, w.AssessmentDir)
	}
	if w.TestDir == "" {
		w.TestDir = filepath.Join(root, "tests")
		toCreate = append(toCreate, w.TestDir)
	}
	for _, d := range toCreate {
		if err := os.Mkdir(d, 0o755); err != nil {
			os.RemoveAll(root)
			return workspace{}, err
		}
	}
	return w, nil
}

func (w workspace) fetchMounts() []sandbox.MountPoint {
	return []sandbox.MountPoint{
		{SourcePath: w.Root, DestPath: w.Root},
		{SourcePath: w.AssessmentDir, DestPath: w.AssessmentDir},
		{SourcePath: w.TestDir, DestPath: w.TestDir},
	}
}

func (w workspace) buildMounts() []sandbox.MountPoint {
	return []sandbox.MountPoint{
		{SourcePath: w.AssessmentDir, DestPath: buildAssessmentDir},
		{SourcePath: w.BuildHomeDir, DestPath: buildHomeDir},
	}
}

func (w workspace) testMounts() []sandbox.MountPoint {
	return []sandbox.MountPoint{
		{SourcePath: w.Root, DestPath: w.Root, ReadOnly: true},
		{SourcePath: w.TestDir, DestPath: w.TestDir, ReadOnly: true},
		{SourcePath: w.AssessmentDir, DestPath: w.AssessmentDir},
		{SourcePath: w.OutputDir, DestPath: w.OutputDir},
		{SourcePath: w.HomeDir, DestPath: w.HomeDir},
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

func cloneRepos(ctx context.Context, sb sandbox.Sandbox, w workspace, jobId string, assessmentRepoPath string, testRepoPath string, logger *slog.Logger) error {
	pat := os.Getenv("GITHUB_PAT")

	wg := errgroup.Group{}

	logger.Info("cloning repos", "jobId", jobId, "assessmentRepo", assessmentRepoPath, "testRepo", testRepoPath, "assessmentDir", w.AssessmentDir, "testDir", w.TestDir)

	wg.Go(func() error {
		if err := cloneWithSizeCheck(ctx, sb, assessmentRepoPath, w.AssessmentDir, pat); err != nil {
			logger.Error("assessment clone failed", "jobId", jobId, "repo", assessmentRepoPath, "err", err)
			return err
		}
		return nil
	})
	wg.Go(func() error {
		if err := cloneWithSizeCheck(ctx, sb, testRepoPath, w.TestDir, pat); err != nil {
			logger.Error("test repo clone failed", "jobId", jobId, "repo", testRepoPath, "err", err)
			return err
		}
		return nil
	})

	if err := wg.Wait(); err != nil {
		return err
	}

	logger.Info("repos cloned", "jobId", jobId, "assessmentDir", w.AssessmentDir, "testDir", w.TestDir)

	return nil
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

type sandboxes struct {
	Fetch sandbox.Sandbox // clone + install, with egress
	Build sandbox.Sandbox
	Test  sandbox.Sandbox // serve + playwright
}

func (s sandboxes) all() []sandbox.Sandbox {
	return []sandbox.Sandbox{s.Fetch, s.Build, s.Test}
}

func createDockerSandboxes(name string, w workspace) sandboxes {
	const image = "h4i-umd/professor:latest"
	fetch := sandbox.NewDocker(name+"-fetch", image, w.Root, w.fetchMounts(), true)
	build := sandbox.NewDocker(name+"-build", image, buildAssessmentDir, w.buildMounts(), false)
	test := sandbox.NewDocker(name+"-test", image, w.Root, w.testMounts(), false)
	// needs to be host user so that we can read/write appropriately
	user := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	fetch.User = user
	build.User = user
	test.User = user
	return sandboxes{Fetch: &fetch, Build: &build, Test: &test}
}

// use a restricted root fs for the build sandbox so it can't read tests
const buildRootFS = "/opt/build-rootfs"

const (
	buildAssessmentDir = "/workspace/assessment"
	buildHomeDir       = "/workspace/home"
)

func createCloudRunSandboxes(name string, w workspace) sandboxes {
	const sandboxPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

	fetch := sandbox.NewCloudRun(name+"-fetch", w.Root, w.fetchMounts(), true)
	build := sandbox.NewCloudRun(name+"-build", buildAssessmentDir, w.buildMounts(), false)
	test := sandbox.NewCloudRun(name+"-test", w.Root, w.testMounts(), false)

	for _, sb := range []*sandbox.CloudRunSandbox{&fetch, &build, &test} {
		sb.Env = map[string]string{"PATH": sandboxPath}
		sb.Home = w.HomeDir
	}
	build.Home = buildHomeDir
	build.RootFS = buildRootFS

	return sandboxes{Fetch: &fetch, Build: &build, Test: &test}
}

func createSandboxes(jobId string, w workspace, dev bool) sandboxes {
	name := fmt.Sprintf("sandbox-%v", jobId)
	if dev {
		return createDockerSandboxes(name, w)
	}
	return createCloudRunSandboxes(name, w)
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

	w, err := newWorkspace(assessmentRepoDir, testRepoDir)
	if err != nil {
		return err
	}
	defer os.RemoveAll(w.Root)

	sbs := createDockerSandboxes(fmt.Sprintf("sandbox-%v", jobId), w)

	destroy, err := startSandboxes(ctx, logger, sbs.all()...)
	if err != nil {
		return err
	}
	defer destroy()
	reporter.OnGradeStart(jobId)

	reporter.OnInstallStart(jobId)

	assessmentInstallOut, testInstallOut, err := installDeps(ctx, sbs.Fetch, assessmentRepoDir, testRepoDir, logger)
	reporter.OnInstallEnd(jobId, fmt.Sprintf("Assessment:\n%s\nTests:\n%s", assessmentInstallOut, testInstallOut), err)
	if err != nil {
		return err
	}

	return grade(ctx, sbs, jobId, w, reporter, logger)
}

func RunGradingJob(ctx context.Context, jobId string, assessmentRepoPath string, testRepoPath string, reporter playwright.GradingJobReporter, logger *slog.Logger) error {
	logger.Info("running grading job", "jobId", jobId)
	reporter.OnGradeStart(jobId)

	w, err := newWorkspace("", "")
	if err != nil {
		return err
	}
	defer os.RemoveAll(w.Root)

	sbs := createSandboxes(jobId, w, os.Getenv("DEV") == "true")
	destroy, err := startSandboxes(ctx, logger, sbs.all()...)
	if err != nil {
		logger.Error("sandbox start failed", "jobId", jobId, "err", err)
		return err
	}
	defer destroy()

	reporter.OnCloneStart(jobId, assessmentRepoPath, testRepoPath)
	err = cloneRepos(ctx, sbs.Fetch, w, jobId, assessmentRepoPath, testRepoPath, logger)
	reporter.OnCloneEnd(jobId, assessmentRepoPath, testRepoPath, err)
	if err != nil {
		return err
	}

	logger.Info("installing dependencies", "jobId", jobId)
	reporter.OnInstallStart(jobId)

	assessmentInstallOut, testInstallOut, err := installDeps(ctx, sbs.Fetch, w.AssessmentDir, w.TestDir, logger)
	reporter.OnInstallEnd(jobId, fmt.Sprintf("Assessment:\n%s\nTests:\n%s", assessmentInstallOut, testInstallOut), err)
	if err != nil {
		return err
	}
	logger.Info("dependencies installed", "jobId", jobId)

	return grade(ctx, sbs, jobId, w, reporter, logger)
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

func grade(ctx context.Context, sbs sandboxes, jobId string, w workspace, reporter playwright.GradingJobReporter, logger *slog.Logger) error {
	// TEMPORARY
	probeOut, probeErrOut, probeErr := sbs.Build.Exec(ctx, &sandbox.SandboxCommand{
		Args: []string{"sh", "-c", `echo "--- ls -la /tmp"; ls -la /tmp; echo "--- ls -la $1"; ls -la "$1"`, "sh", w.TestDir},
	})
	logger.Info("build sandbox /tmp probe", "jobId", jobId, "testDir", w.TestDir, "stdout", string(probeOut), "stderr", string(probeErrOut), "err", probeErr)

	logger.Info("building assessment", "jobId", jobId)
	reporter.OnBuildStart(jobId)
	buildOut, err := builder.BuildAssessment(ctx, sbs.Build, w.AssessmentDir, buildAssessmentDir, w.TestDir)
	reporter.OnBuildEnd(jobId, buildOut, err)
	if err != nil {
		logger.Error("build failed", "jobId", jobId, "output", buildOut, "err", err)
		return err
	}
	logger.Info("assessment built", "jobId", jobId)

	port, stop, err := serve.ServeAssessment(ctx, sbs.Test, filepath.Join(w.AssessmentDir, "dist"))
	if err != nil {
		reporter.OnServe(jobId, err)
		logger.Error("serve failed", "jobId", jobId, "err", err)
		return err
	}
	defer stop()
	logger.Info("serving assessment", "jobId", jobId, "port", port)

	if err := util.WaitForPort(ctx, sbs.Test, port, 5*time.Second); err != nil {
		reporter.OnServe(jobId, err)
		logger.Error("file server did not respond within timeout", "jobId", jobId, "port", port)
		return err
	}
	logger.Info("assessment server ready", "jobId", jobId, "port", port)

	reporter.OnServe(jobId, nil)

	if err := playwright.RunPlaywrightTests(ctx, sbs.Test, w.Root, w.OutputDir, jobId, w.TestDir, port, reporter, logger); err != nil {
		logger.Error("playwright tests failed", "jobId", jobId, "err", err)
		return err
	}

	logger.Info("grading complete", "jobId", jobId)
	return nil
}
