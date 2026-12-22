package git

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hack4Impact-UMD/professor/sandbox"
	"github.com/Hack4Impact-UMD/professor/sandbox/sandboxtest"
	"github.com/joho/godotenv"
)

func loadTestEnv(t *testing.T) {
	t.Helper()
	if err := godotenv.Load("../.env.test"); err != nil {
		log.Fatal("Could not load test env!")
	}
}

func cloneSandbox(t *testing.T) sandbox.Sandbox {
	t.Helper()
	return sandboxtest.Docker(t, true)
}

func TestCloneRepo(t *testing.T) {
	loadTestEnv(t)
	sb := cloneSandbox(t)

	repo := "Hack4Impact-UMD/professor"
	dest := t.TempDir()

	if err := CloneRepo(context.Background(), sb, repo, dest, ""); err != nil {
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
	sb := cloneSandbox(t)

	repo := "rk234/RamyKaddouri-h4i-assessment-Spring25"
	dest := t.TempDir()

	pat := os.Getenv("GITHUB_PAT")
	if err := CloneRepo(context.Background(), sb, repo, dest, pat); err != nil {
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
	sb := cloneSandbox(t)

	repo := "rk234/RamyKaddouri-h4i-assessment-Spring25"
	dest := t.TempDir()

	if err := CloneRepo(context.Background(), sb, repo, dest, "abc:abc"); err != nil {
		return
	}

	t.Error("expected error when cloning private repo with bad PAT")
}

func TestCloneRepoBadPath(t *testing.T) {
	loadTestEnv(t)
	sb := cloneSandbox(t)

	dest := t.TempDir()

	if err := CloneRepo(context.Background(), sb, "", dest, ""); err != nil {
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

type failingSandbox struct {
	sandbox.Sandbox
	stderr string
}

func (s failingSandbox) Exec(context.Context, *sandbox.SandboxCommand) ([]byte, []byte, error) {
	return nil, []byte(s.stderr), errors.New("exit status 1")
}

func TestCloneErrorKeepsRedactedStderrOutOfMessage(t *testing.T) {
	const pat = "secret-pat"
	sb := failingSandbox{stderr: "connect timed out " + pat + " " + encodeCreds(pat)}

	err := CloneRepo(context.Background(), sb, "org/repo", "/dest", pat)

	var cloneErr *CloneError
	if !errors.As(err, &cloneErr) {
		t.Fatalf("expected a CloneError, got %v", err)
	}
	if err.Error() != "exit status 1" {
		t.Errorf("stderr leaked into the error message: %q", err)
	}
	if want := "connect timed out <redacted> <redacted>"; cloneErr.Stderr != want {
		t.Errorf("Stderr = %q, want %q", cloneErr.Stderr, want)
	}
}
