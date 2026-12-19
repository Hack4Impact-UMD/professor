package builder

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hack4Impact-UMD/professor/sandbox/sandboxtest"
)

// A hanging build step (e.g. a malicious postinstall) must be killed by the
// context deadline rather than running until Cloud Run's request timeout.
func TestRunBuildCommand_Timeout(t *testing.T) {
	sb := sandboxtest.Docker(t, false)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := runBuildCommand(ctx, sb, "", nil, "sleep", "30")
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected a timeout error, got nil")
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expected a timeout error, got: %v", err)
	}
	if elapsed > 5*time.Second {
		t.Errorf("command was not killed promptly; ran for %s", elapsed)
	}
}

func TestRunBuildCommand_Success(t *testing.T) {
	sb := sandboxtest.Docker(t, false)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	out, err := runBuildCommand(ctx, sb, "", nil, "echo", "hello")
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
	if !strings.Contains(out, "hello") {
		t.Errorf("expected output to contain %q, got: %q", "hello", out)
	}
}

// InstallDeps must not run the submission's postinstall script (the primary
// Node-side RCE vector). A postinstall that writes a marker file must not run.
func TestInstallDeps_IgnoresScripts(t *testing.T) {
	// Needs egress: InstallDeps fetches tailwind.
	sb := sandboxtest.Docker(t, true)

	dir := t.TempDir()
	pkg := `{
  "name": "malicious-submission",
  "version": "1.0.0",
  "scripts": {
    "postinstall": "node -e \"require('fs').writeFileSync('PWNED','1')\""
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(pkg), 0644); err != nil {
		t.Fatalf("failed to write package.json: %v", err)
	}

	out, err := InstallDeps(context.Background(), sb, dir)
	if err != nil {
		t.Fatalf("InstallDeps failed: %v\noutput:\n%s", err, out)
	}

	if _, err := os.Stat(filepath.Join(dir, "PWNED")); err == nil {
		t.Fatal("postinstall script executed despite --ignore-scripts (PWNED marker was created)")
	} else if !os.IsNotExist(err) {
		t.Fatalf("unexpected error checking marker: %v", err)
	}
}
