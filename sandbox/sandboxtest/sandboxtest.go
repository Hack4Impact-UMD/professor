package sandboxtest

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Hack4Impact-UMD/professor/sandbox"
)

// Build with `make docker-build`.
const DefaultImage = "h4i-umd/professor:latest"

// REQUIRE_DOCKER_TESTS=true fails instead of skipping, so CI can't silently pass.
func Image(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping Docker integration test in -short mode")
	}

	skip := t.Skipf
	if os.Getenv("REQUIRE_DOCKER_TESTS") == "true" {
		skip = t.Fatalf
	}
	if _, err := exec.LookPath("docker"); err != nil {
		skip("docker not available")
	}
	if out, err := exec.Command("docker", "info").CombinedOutput(); err != nil {
		skip("docker daemon not reachable: %v: %s", err, out)
	}
	image := os.Getenv("PROFESSOR_TEST_IMAGE")
	if image == "" {
		image = DefaultImage
	}
	if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
		skip("sandbox image %s not found; build it with `docker build -t %s .`", image, image)
	}
	return image
}

// Runs as the host user so the container can write to t.TempDir() dirs and the
// host can clean them up. HOME is replaced because util.SandboxedEnv forwards
// the host's HOME, which doesn't exist in the image.
func Docker(t *testing.T, net bool, extraMounts ...sandbox.MountPoint) sandbox.Sandbox {
	t.Helper()
	image := Image(t)

	home := t.TempDir()
	t.Setenv("HOME", home)

	tmp := os.TempDir()
	mounts := append([]sandbox.MountPoint{{SourcePath: tmp, DestPath: tmp}}, extraMounts...)

	sb := sandbox.NewDocker(fmt.Sprintf("professor-test-%d", time.Now().UnixNano()), image, tmp, mounts, net)
	sb.User = fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	sb.Env = map[string]string{"HOME": home}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := sb.Start(ctx); err != nil {
		t.Fatalf("starting sandbox: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := sb.Destroy(ctx); err != nil {
			t.Errorf("destroying sandbox: %v", err)
		}
	})
	return &sb
}

// Servers in a sandbox aren't reachable from the host, so fetch from inside it.
func Get(ctx context.Context, sb sandbox.Sandbox, url string) (status int, body string, err error) {
	script := `fetch(process.argv[1]).then(async r => { process.stdout.write(r.status + "\n" + await r.text()) }, e => { console.error(String(e)); process.exit(1) })`
	out, stderr, err := sb.Exec(ctx, &sandbox.SandboxCommand{Args: []string{"node", "-e", script, url}})
	if err != nil {
		return 0, "", fmt.Errorf("fetching %s in sandbox: %w: %s", url, err, stderr)
	}
	code, rest, _ := strings.Cut(string(out), "\n")
	status, err = strconv.Atoi(code)
	if err != nil {
		return 0, "", fmt.Errorf("unexpected fetch output %q", out)
	}
	return status, rest, nil
}
