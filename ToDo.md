# Todo / Known Issues

## Design Gap: Bluetooth timing and stale-metrics config not hot-reloaded

**File:** `main.go` — BLE scanner goroutine and stale metrics checker goroutine

Both goroutines capture the initial `*Config` at startup and never receive updates:

- `startBLEScanner` uses `config.Bluetooth.ScanInterval` and `config.Bluetooth.ScanDuration` from the original config.
- The stale metrics ticker uses `config.Metrics.RefreshInterval` and `checkForStaleMetrics` uses `config.Metrics.StaleThreshold` from the original config.

Changes to these values in `config.yaml` still need a restart, but hot-reload now logs a warning naming the changed fields (`restartRequiredChanges`), so the limitation is no longer silent.

**Remaining fix:** Share the config via a protected pointer (like `currentConfig`/`currentConfigMu`) and have the goroutines re-read it on each iteration.
