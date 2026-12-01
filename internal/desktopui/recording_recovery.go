package desktopui

import (
	"context"
	"errors"

	"ssh-guard/internal/sshproxy"
)

type recordingMaintenanceResult struct {
	pending bool
	err     error
}

func (a *App) startRecordingRecovery() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	signal := make(chan struct{}, 1)
	results := make(chan recordingMaintenanceResult, 32)
	a.recoveryCancel, a.recoveryDone = cancel, done
	a.recordingSweepSignal = signal
	a.recordingMaintenance = results
	win := a.win
	report := func(result recordingMaintenanceResult) {
		select {
		case results <- result:
			if win != nil {
				win.Update(func() {})
			}
		case <-ctx.Done():
		}
	}
	signal <- struct{}{}
	go func() {
		defer close(done)
		err := sshproxy.RecoverRecordings(ctx, a.store, a.vault, a.recordingsDir)
		if err != nil && !errors.Is(err, context.Canceled) {
			report(recordingMaintenanceResult{err: err})
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-signal:
				pending, err := sshproxy.SweepRecordings(ctx, a.store, a.vault, a.recordingsDir)
				if ctx.Err() != nil {
					return
				}
				report(recordingMaintenanceResult{pending: pending, err: err})
			}
		}
	}()
}

func (a *App) drainRecordingMaintenance() {
	for a.recordingMaintenance != nil {
		select {
		case result := <-a.recordingMaintenance:
			a.recordingSweepPending = result.pending
			if a.recordingsOpen {
				if recs, err := a.store.ListRecordings(100); err == nil {
					a.recordings = recs
				}
			}
			if result.err != nil {
				a.pushToast("录像维护失败", result.err.Error(), "error")
			}
		default:
			return
		}
	}
}

func signalRecordingSweep(signal chan struct{}) {
	if signal != nil {
		select {
		case signal <- struct{}{}:
		default:
		}
	}
}

func (a *App) stopRecordingRecovery() {
	if a.recoveryCancel == nil {
		return
	}
	a.recoveryCancel()
	<-a.recoveryDone
	a.recoveryCancel, a.recoveryDone = nil, nil
	a.recordingSweepSignal = nil
	a.recordingMaintenance = nil
	a.recordingSweepPending = false
}
