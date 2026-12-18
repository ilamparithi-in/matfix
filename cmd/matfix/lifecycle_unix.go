//go:build !windows

package main

import (
	"log/slog"
	"os"
	"os/signal"
	"syscall"
)

func runLifecycle(run func(stopCh <-chan struct{}, ready func()) error) error {
	stopCh := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	go func() {
		sig, ok := <-sigCh
		if !ok {
			return
		}
		slog.Info("matfix: shutting down", "signal", sig.String())
		close(stopCh)
	}()

	return run(stopCh, func() {})
}
