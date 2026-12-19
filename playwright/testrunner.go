package playwright

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/Hack4Impact-UMD/professor/sandbox"
	"github.com/Hack4Impact-UMD/professor/util"
)

//go:embed reporter/reporter.ts
var reporterTS []byte

// ndjsonEvent mirrors the union type emitted by reporter.ts.
type ndjsonEvent struct {
	Type       string   `json:"type"`
	Suite      string   `json:"suite"`
	Test       string   `json:"test"`
	Passed     bool     `json:"passed"`
	Stdout     string   `json:"stdout"`
	Stderr     string   `json:"stderr"`
	Errors     []string `json:"errors"`
	DurationMs int64    `json:"durationMs"`
}

func extractTestRepo(ctx context.Context, sb sandbox.Sandbox, testDir string) (TestRepo, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	cmd := sandbox.SandboxCmd("npm", "run", "extract-tests", "--silent")
	cmd.Dir = testDir
	out, stderr, err := sb.Exec(ctx, &cmd)
	if ctx.Err() == context.DeadlineExceeded {
		return TestRepo{}, fmt.Errorf("extract-tests timed out")
	}
	if err != nil {
		return TestRepo{}, fmt.Errorf("extract-tests: %w: %s", err, stderr)
	}
	return ParseTestRepo(out)
}

func RunPlaywrightTests(ctx context.Context, sb sandbox.Sandbox, sandboxDir string, outputDir string, jobId string, testDir string, port int, reporter GradingJobReporter, logger *slog.Logger) error {
	repo, err := extractTestRepo(ctx, sb, testDir)
	if err != nil {
		logger.Error("failed to extract test repo", "jobId", jobId, "err", err)
		reporter.OnTestingStart(jobId, TestRepo{}, err)
		return err
	}

	reporterFile, err := os.CreateTemp(sandboxDir, "pw-reporter-*.ts")
	if err != nil {
		reporter.OnTestingStart(jobId, repo, err)
		return err
	}
	defer os.Remove(reporterFile.Name())

	if _, err := reporterFile.Write(reporterTS); err != nil {
		reporter.OnTestingStart(jobId, repo, err)
		return err
	}
	reporterFile.Close()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	// Playwright deletes --output before running, and a mount point can't be deleted.
	resultsDir := filepath.Join(outputDir, "results")
	cmd := sandbox.SandboxCmd("npx", "playwright", "test", "--reporter="+reporterFile.Name(), "--output="+resultsDir)
	cmd.Dir = testDir
	cmd.Env = util.EnvMap(util.SandboxedCommandEnv())
	cmd.Env["BASE_URL"] = fmt.Sprintf("http://localhost:%v", port)

	stdout, stderr, wait, err := sb.ExecPipe(ctx, &cmd)
	if err != nil {
		reporter.OnTestingStart(jobId, repo, err)
		return err
	}

	go io.Copy(io.Discard, stderr)

	logger.Info("running playwright tests", "jobId", jobId, "testDir", testDir, "port", port)
	reporter.OnTestingStart(jobId, repo, nil)

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 10*1024*1024)
	endReceived := false
	for scanner.Scan() {
		var event ndjsonEvent
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			continue
		}

		switch event.Type {
		case "testBegin":
			logger.Debug("playwright test started",
				"jobId", jobId,
				"suite", event.Suite,
				"test", event.Test,
			)
			reporter.OnTestStart(jobId, event.Suite, event.Test)
		case "testEnd":
			logger.Debug("playwright test finished",
				"jobId", jobId,
				"suite", event.Suite,
				"test", event.Test,
				"passed", event.Passed,
				"durationMs", event.DurationMs,
			)
			reporter.OnTestEnd(
				jobId,
				event.Suite,
				event.Test,
				event.Passed,
				event.Stdout,
				event.Stderr,
				event.Errors,
				event.DurationMs,
				nil,
			)
		case "end":
			{
				endReceived = true
				reporter.OnTestingEnd(jobId, nil)
			}
		}
	}

	if err := scanner.Err(); err != nil {
		logger.Error("scanner error reading playwright output", "jobId", jobId, "err", err)
		reporter.OnTestingEnd(jobId, err)
		return err
	}

	if err := wait(); err != nil {
		if !endReceived {
			reporter.OnTestingEnd(jobId, err)
			return err
		}
	}

	logger.Info("playwright tests complete", "jobId", jobId)
	return nil
}
