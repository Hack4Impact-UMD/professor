package serve

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"

	"github.com/Hack4Impact-UMD/professor/sandbox"
)

type spaFS struct {
	fs http.FileSystem
}

func (s spaFS) Open(name string) (http.File, error) {
	f, err := s.fs.Open(name)

	if errors.Is(err, fs.ErrNotExist) {
		return s.fs.Open("index.html")
	}

	return f, err
}

// get an available port
func GetFreePort() (int, error) {
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		return -1, err
	}
	defer listener.Close()

	port := listener.Addr().(*net.TCPAddr).Port

	return port, nil
}

func ServeAssessment(ctx context.Context, sb sandbox.Sandbox, distDir string) (int, func(), error) {
	ctx, cancel := context.WithCancel(ctx)
	out, stderr, wait, err := sb.ExecPipe(ctx, &sandbox.SandboxCommand{
		Args: []string{
			"/app/professor", "serve-static",
		},
		Dir: distDir,
	})

	if err != nil {
		cancel()
		return -1, func() {}, err
	}

	// need to drain so it doesn't block
	go io.Copy(io.Discard, stderr)
	go func() {
		wait()
	}()

	scanner := bufio.NewScanner(out)
	for scanner.Scan() {
		port, err := strconv.Atoi(scanner.Text())
		if err == nil {
			return port, cancel, nil
		}
	}

	cancel()
	if err := scanner.Err(); err != nil {
		return -1, func() {}, fmt.Errorf("reading serve-static output: %w", err)
	}
	return -1, func() {}, errors.New("serve-static exited without reporting a port")
}

func newAssessmentHandler(distDir string) (http.Handler, *os.Root, error) {
	root, err := os.OpenRoot(distDir)
	if err != nil {
		return nil, nil, err
	}
	return http.FileServer(spaFS{http.FS(root.FS())}), root, nil
}

func ServeAssessmentBlocking(port int, distDir string) error {
	handler, root, err := newAssessmentHandler(distDir)
	if err != nil {
		return err
	}
	defer root.Close()

	server := &http.Server{
		Addr:    fmt.Sprintf(":%d", port),
		Handler: handler,
	}
	return server.ListenAndServe()
}
