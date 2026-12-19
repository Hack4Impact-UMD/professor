package git

import (
	"context"
	"log"
	"os"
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

	if err := CloneRepo(context.Background(), sb, repo, dest, os.Getenv("GITHUB_PAT")); err != nil {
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
