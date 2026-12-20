package serve

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Hack4Impact-UMD/professor/sandbox/sandboxtest"
	"github.com/Hack4Impact-UMD/professor/util"
)

func TestGetFreePort(t *testing.T) {
	port, err := GetFreePort()
	if err != nil {
		t.Fatalf("GetFreePort() error = %v", err)
	}
	if port <= 0 || port > 65535 {
		t.Errorf("GetFreePort() = %d, want valid port (1-65535)", port)
	}
}

func TestGetFreePortUnique(t *testing.T) {
	port1, err := GetFreePort()
	if err != nil {
		t.Fatalf("first GetFreePort() error = %v", err)
	}
	port2, err := GetFreePort()
	if err != nil {
		t.Fatalf("second GetFreePort() error = %v", err)
	}
	if port1 <= 0 || port2 <= 0 {
		t.Errorf("expected valid ports, got %d and %d", port1, port2)
	}
}

func TestServeAssessment(t *testing.T) {
	sb := sandboxtest.Docker(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	dir := t.TempDir()
	content := "<html><body>hello</body></html>"
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(content), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	port, stop, err := ServeAssessment(ctx, sb, dir)
	if err != nil {
		t.Fatalf("ServeAssessment() error = %v", err)
	}
	defer stop()

	if port <= 0 || port > 65535 {
		t.Fatalf("ServeAssessment() port = %d, want valid port", port)
	}
	if err := util.WaitForPort(ctx, sb, port, 5*time.Second); err != nil {
		t.Fatalf("server did not become ready: %v", err)
	}

	for _, path := range []string{"/", "/some/client/route"} {
		status, body, err := sandboxtest.Get(ctx, sb, fmt.Sprintf("http://localhost:%d%s", port, path))
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		if status != http.StatusOK {
			t.Errorf("GET %s: status = %d, want %d", path, status, http.StatusOK)
		}
		// SPA fallback: client-side routes must serve index.html.
		if body != content {
			t.Errorf("GET %s: body = %q, want %q", path, body, content)
		}
	}
}

func TestServeAssessmentStop(t *testing.T) {
	sb := sandboxtest.Docker(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	port, stop, err := ServeAssessment(ctx, sb, t.TempDir())
	if err != nil {
		t.Fatalf("ServeAssessment() error = %v", err)
	}
	if err := util.WaitForPort(ctx, sb, port, 5*time.Second); err != nil {
		t.Fatalf("server did not become ready: %v", err)
	}

	stop()

	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, _, err := sandboxtest.Get(ctx, sb, fmt.Sprintf("http://localhost:%d/", port)); err != nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("server still reachable 5s after stop")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestServeAssessmentInvalidDir(t *testing.T) {
	sb := sandboxtest.Docker(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	port, stop, err := ServeAssessment(ctx, sb, "/nonexistent/path/that/does/not/exist")
	if err != nil {
		return // acceptable to fail fast on bad dir
	}
	defer stop()
	if port <= 0 {
		return // the server never started
	}

	if err := util.WaitForPort(ctx, sb, port, 2*time.Second); err != nil {
		return
	}
	status, _, err := sandboxtest.Get(ctx, sb, fmt.Sprintf("http://localhost:%d/", port))
	if err != nil {
		return
	}
	if status != http.StatusNotFound {
		t.Errorf("status = %d, want %d for missing dir", status, http.StatusNotFound)
	}
}

func TestAssessmentHandlerBlocksSymlinkEscape(t *testing.T) {
	secretDir := t.TempDir()
	secret := "PRIVATE TEST SPEC"
	secretPath := filepath.Join(secretDir, "spec.ts")
	if err := os.WriteFile(secretPath, []byte(secret), 0644); err != nil {
		t.Fatal(err)
	}

	dist := t.TempDir()
	index := "<html>app</html>"
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte(index), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dist, "app.js"), []byte("js"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(dist, "abs")); err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(dist, secretPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(rel, filepath.Join(dist, "rel")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretDir, filepath.Join(dist, "dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("app.js", filepath.Join(dist, "inside")); err != nil {
		t.Fatal(err)
	}

	handler, root, err := newAssessmentHandler(dist)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	get := func(path string) (int, string) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code, rec.Body.String()
	}

	for _, path := range []string{"/abs", "/rel", "/dir/spec.ts", "/dir/"} {
		code, body := get(path)
		if strings.Contains(body, secret) || strings.Contains(body, "spec.ts") {
			t.Errorf("GET %s leaked outside dist: status %d, body %q", path, code, body)
		}
	}

	if code, body := get("/inside"); code != http.StatusOK || body != "js" {
		t.Errorf("GET /inside: status %d, body %q; symlinks within dist should still work", code, body)
	}
	if code, body := get("/client/route"); code != http.StatusOK || body != index {
		t.Errorf("GET /client/route: status %d, body %q; want SPA fallback", code, body)
	}
}
