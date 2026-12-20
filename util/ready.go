package util

import (
	"context"
	"fmt"
	"time"

	"github.com/Hack4Impact-UMD/professor/sandbox"
)

func WaitForPort(ctx context.Context, sb sandbox.Sandbox, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	url := fmt.Sprintf("localhost:%d", port)

	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		cmd := sandbox.SandboxCmd("curl", url)
		ctx, cancel := context.WithTimeout(ctx, 1000*time.Millisecond)
		_, _, err := sb.Exec(ctx, &cmd)
		cancel()
		if err == nil {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}

	return fmt.Errorf("port %d did not respond in %v", port, timeout)
}
