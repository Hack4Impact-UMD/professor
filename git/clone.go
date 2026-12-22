package git

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Hack4Impact-UMD/professor/util"
)

func githubRepoUrl(repoPath string) string {
	return "https://github.com/" + repoPath + ".git"
}

func encodeCreds(pat string) string {
	return base64.StdEncoding.EncodeToString([]byte("x-access-token:" + pat))
}

func redactPAT(s string, pat string) string {
	if pat == "" {
		return s
	}
	return strings.NewReplacer(encodeCreds(pat), "<redacted>", pat, "<redacted>").Replace(s)
}

func cloneAuthEnv(pat string) map[string]string {
	if pat == "" {
		return nil
	}
	return map[string]string{
		"GIT_CONFIG_COUNT":   "1",
		"GIT_CONFIG_KEY_0":   "http.https://github.com/.extraHeader",
		"GIT_CONFIG_VALUE_0": "Authorization: Basic " + encodeCreds(pat),
	}
}

const cloneAttempts = 3

var cloneTimeout = 20 * time.Second

func cloneEnv(pat string) []string {
	env := map[string]string{
		"GIT_CONFIG_NOSYSTEM":    "1",
		"GIT_CONFIG_GLOBAL":      os.DevNull,
		"GIT_TERMINAL_PROMPT":    "0",
		"GIT_ALLOW_PROTOCOL":     "https",
		"GIT_TRACE_CURL":         "1",
		"GIT_TRACE_CURL_NO_DATA": "1",
		"GIT_TRACE_REDACT":       "1",
	}
	maps.Copy(env, cloneAuthEnv(pat))

	out := util.SandboxedEnv()
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// dest itself must survive: it is already bind-mounted into running sandboxes.
func clearDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func runClone(ctx context.Context, repo string, dest string, pat string) (stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()

	// The repo is untrusted and this runs outside the sandbox, so hooks,
	// templates and submodules are disabled.
	c := exec.CommandContext(ctx, "git", "-c", "core.hooksPath="+os.DevNull,
		"clone", "--template=", "--no-recurse-submodules", "--depth", "1", "--", repo, dest)
	c.Env = cloneEnv(pat)
	// Kill the whole group: git's HTTP helper would otherwise outlive it.
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
	c.WaitDelay = 5 * time.Second

	var buf bytes.Buffer
	c.Stderr = &buf
	err = c.Run()
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("git clone timed out: %w", ctx.Err())
	}
	return redactPAT(buf.String(), pat), err
}

// CloneRepo runs git in the service container because connections to GitHub from
// Cloud Run sandboxes can stall, and the sandbox CLI logs its arguments, which
// would include the PAT.
//
// The git trace is only logged, never returned: errors reach the public job doc.
func CloneRepo(ctx context.Context, repoPath string, dest string, pat string, logger *slog.Logger) error {
	repo := githubRepoUrl(repoPath)

	url, err := url.Parse(repo)

	if err != nil {
		return err
	}

	if url.Host != "github.com" {
		return errors.New("repo URL host name must be github.com")
	}

	for attempt := 1; ; attempt++ {
		start := time.Now()
		stderr, err := runClone(ctx, repo, dest, pat)
		attrs := []any{"repo", repoPath, "attempt", attempt, "durationMs", time.Since(start).Milliseconds(), "stderr", stderr}
		if err == nil {
			logger.Info("git clone succeeded", attrs...)
			return nil
		}
		logger.Warn("git clone attempt failed", append(attrs, "err", err)...)

		if attempt == cloneAttempts || ctx.Err() != nil {
			return err
		}
		if err := clearDir(dest); err != nil {
			return fmt.Errorf("clearing clone destination: %w", err)
		}
	}
}
