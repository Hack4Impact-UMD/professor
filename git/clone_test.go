package git

import (
	"bytes"
	"context"
	"errors"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
)

func loadTestEnv(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping network test in -short mode")
	}
	if err := godotenv.Load("../.env.test"); err != nil {
		log.Fatal("Could not load test env!")
	}
}

func TestCloneRepo(t *testing.T) {
	loadTestEnv(t)

	repo := "Hack4Impact-UMD/professor"
	dest := t.TempDir()

	if err := CloneRepo(context.Background(), repo, dest, "", slog.Default()); err != nil {
		t.Error("Error when cloning:", err)
		return
	}

	files, err := os.ReadDir(dest)
	if err != nil {
		t.Error("Error when reading dest dir:", err)
	} else if len(files) <= 0 {
		t.Error("Dest dir is empty")
	}
}

func TestCloneRepoPrivateWithPAT(t *testing.T) {
	loadTestEnv(t)

	if os.Getenv("GITHUB_PAT") == "" {
		t.Skip("No GITHUB_PAT found in env")
		return
	}

	repo := "rk234/RamyKaddouri-h4i-assessment-Spring25"
	dest := t.TempDir()

	pat := os.Getenv("GITHUB_PAT")
	if err := CloneRepo(context.Background(), repo, dest, pat, slog.Default()); err != nil {
		t.Error("Error when cloning:", err)
		return
	}

	// The checkout is readable by untrusted code, so the PAT must not be saved in it.
	gitConfig, err := os.ReadFile(filepath.Join(dest, ".git", "config"))
	if err != nil {
		t.Fatal("reading .git/config:", err)
	}
	if strings.Contains(string(gitConfig), pat) {
		t.Error("PAT was persisted to .git/config")
	}

	files, err := os.ReadDir(dest)
	if err != nil {
		t.Error("Error when reading dest dir:", err)
	} else if len(files) <= 0 {
		t.Error("Dest dir is empty")
	}
}

func TestCloneRepoPrivateWithBadPAT(t *testing.T) {
	loadTestEnv(t)

	repo := "rk234/RamyKaddouri-h4i-assessment-Spring25"
	dest := t.TempDir()

	if err := CloneRepo(context.Background(), repo, dest, "abc:abc", slog.Default()); err != nil {
		return
	}

	t.Error("expected error when cloning private repo with bad PAT")
}

func TestCloneRepoBadPath(t *testing.T) {
	loadTestEnv(t)

	dest := t.TempDir()

	if err := CloneRepo(context.Background(), "", dest, "", slog.Default()); err != nil {
		return
	}

	t.Error("expected error when cloning with empty repo path")
}

func TestRepoURLHasNoCredentials(t *testing.T) {
	if got := githubRepoUrl("org/repo"); got != "https://github.com/org/repo.git" {
		t.Errorf("githubRepoUrl = %q", got)
	}
	if env := cloneAuthEnv("secret"); strings.Contains(env["GIT_CONFIG_VALUE_0"], "secret") {
		t.Error("PAT should be base64-encoded in the auth header, not raw")
	}
	if env := cloneAuthEnv(""); env != nil {
		t.Errorf("expected no auth env without a PAT, got %v", env)
	}
}

func fakeGit(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nfor dest; do :; done\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

func TestCloneRetriesIntoSameEmptiedDir(t *testing.T) {
	state := filepath.Join(t.TempDir(), "failed-once")
	fakeGit(t, `[ -e "$dest/partial" ] && exit 9
if [ ! -e "`+state+`" ]; then touch "`+state+`" "$dest/partial"; exit 128; fi
touch "$dest/ok"`)
	dest := t.TempDir()
	before, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}

	if err := CloneRepo(context.Background(), "org/repo", dest, "", slog.Default()); err != nil {
		t.Fatal(err)
	}

	after, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) {
		t.Error("dest was replaced, which would detach sandbox mounts")
	}
	if _, err := os.Stat(filepath.Join(dest, "ok")); err != nil {
		t.Error("second attempt did not run:", err)
	}
}

func TestCloneLogsRedactedTrace(t *testing.T) {
	const pat = "secret-pat"
	for name, exit := range map[string]string{"success": "0", "failure": "128"} {
		t.Run(name, func(t *testing.T) {
			fakeGit(t, `echo "trace-line secret-pat $GIT_CONFIG_VALUE_0" >&2; exit `+exit)
			var logs bytes.Buffer

			err := CloneRepo(context.Background(), "org/repo", t.TempDir(), pat, slog.New(slog.NewJSONHandler(&logs, nil)))

			if (err != nil) != (exit != "0") {
				t.Fatalf("unexpected err: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "trace-line") {
				t.Error("trace leaked into the returned error")
			}
			if !strings.Contains(logs.String(), "trace-line") {
				t.Error("trace was not logged")
			}
			if strings.Contains(logs.String(), pat) || strings.Contains(logs.String(), encodeCreds(pat)) {
				t.Error("credentials were logged")
			}
		})
	}
}

func TestCloneTimeoutKillsChildrenAndKeepsTrace(t *testing.T) {
	old := cloneTimeout
	cloneTimeout = 200 * time.Millisecond
	t.Cleanup(func() { cloneTimeout = old })
	fakeGit(t, `echo stalled >&2; sleep 30 & wait`)
	var logs bytes.Buffer

	start := time.Now()
	err := CloneRepo(context.Background(), "org/repo", t.TempDir(), "", slog.New(slog.NewJSONHandler(&logs, nil)))

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expected a timeout, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Errorf("child processes kept the clone alive for %v", elapsed)
	}
	if got := strings.Count(logs.String(), "stalled"); got != cloneAttempts {
		t.Errorf("logged %d traces, want %d", got, cloneAttempts)
	}
}
