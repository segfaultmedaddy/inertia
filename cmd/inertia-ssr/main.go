// Command inertia-ssr starts, checks, or stops an Inertia SSR server.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"go.segfaultmedaddy.com/inertia"
)

const usage = "usage: inertia-ssr start <runtime> <bundle> [args...] | check [url] | stop [url]"

func main() {
	os.Exit(exitCode(os.Args[1:]))
}

func exitCode(args []string) int {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if err := run(ctx, args); err != nil && ctx.Err() == nil {
		_, _ = fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}

	switch args[0] {
	case "start":
		if len(args) < 3 {
			return errors.New(usage)
		}

		// #nosec G204 G702 -- the operator supplies the executable and bundle.
		cmd := exec.CommandContext(ctx, args[1], args[2:]...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr

		if err := cmd.Run(); err != nil {
			return fmt.Errorf("inertia-ssr: start: %w", err)
		}

		return nil
	case "check", "stop":
		return control(ctx, args[0], args[1:])
	default:
		return errors.New(usage)
	}
}

func control(ctx context.Context, action string, args []string) error {
	baseURL := "http://127.0.0.1:13714"

	switch len(args) {
	case 0:
	case 1:
		baseURL = args[0]
	default:
		return errors.New(usage)
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if action == "check" {
		return inertia.CheckSSR(ctx, baseURL, http.DefaultClient) //nolint:wrapcheck
	}

	return inertia.StopSSR(ctx, baseURL, http.DefaultClient) //nolint:wrapcheck
}
