//go:build windows

package main

import (
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

const windowsServiceName = "matfix"

type matfixService struct {
	run func(stopCh <-chan struct{}, ready func()) error
	log *eventlog.Log
}

func (s *matfixService) Execute(_ []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const acceptedCmds = svc.AcceptStop | svc.AcceptShutdown

	status := svc.Status{State: svc.StartPending}
	changes <- status

	stopCh := make(chan struct{})
	readyCh := make(chan struct{})
	runDone := make(chan error, 1)

	var readyOnce sync.Once
	ready := func() {
		readyOnce.Do(func() {
			close(readyCh)
		})
	}

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() {
			close(stopCh)
		})
	}

	go func() {
		runDone <- s.run(stopCh, ready)
	}()

	stopping := false
	for {
		select {
		case <-readyCh:
			readyCh = nil
			if !stopping {
				status = svc.Status{State: svc.Running, Accepts: acceptedCmds}
				changes <- status
			}
		case err := <-runDone:
			if err != nil {
				if s.log != nil {
					_ = s.log.Error(1, fmt.Sprintf("matfix service failed: %v", err))
				}
				return false, 1
			}
			return false, 0
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				if !stopping {
					stopping = true
					slog.Info("matfix: shutting down", "signal", "windows_service_stop")
					status = svc.Status{State: svc.StopPending}
					changes <- status
					stop()
				}
			}
		}
	}
}

func runLifecycle(run func(stopCh <-chan struct{}, ready func()) error) error {
	isService, err := svc.IsWindowsService()
	if err == nil && isService {
		elog, _ := eventlog.Open(windowsServiceName)
		if elog != nil {
			defer elog.Close()
		}
		return svc.Run(windowsServiceName, &matfixService{
			run: run,
			log: elog,
		})
	}

	stopCh := make(chan struct{})
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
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
