package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"tinygo.org/x/bluetooth"
)

var (
	temperatureGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "govee_h5075_temperature",
			Help: "Temperature readings from Govee H5075 sensors",
		},
		[]string{"name"},
	)

	humidityGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "govee_h5075_humidity",
			Help: "Humidity readings from Govee H5075 sensors",
		},
		[]string{"name"},
	)

	batteryGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "govee_h5075_battery",
			Help: "Battery levels of Govee H5075 sensors",
		},
		[]string{"name"},
	)

	openMeteoTemperatureGauge = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "openmeteo_temperature",
			Help: "Temperature from OpenMeteo API",
		},
	)

	openMeteoHumidityGauge = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "openmeteo_humidity",
			Help: "Humidity from OpenMeteo API",
		},
	)
)

type KnownGovee struct {
	Name           string
	DisplayName    string
	Group          string
	TempOffset     float64
	HumidityOffset float64
}

type lastLoggedValues struct {
	Temperature float64
	Humidity    float64
	Battery     int
}

var (
	adapter              = bluetooth.DefaultAdapter
	knownGovees          = make(map[string]KnownGovee)
	lastUpdateTime       = make(map[string]time.Time)
	deviceFirstSeen      = make(map[string]time.Time)
	deviceLastLoggedVals = make(map[string]lastLoggedValues)
	mutex                = &sync.Mutex{}
	currentConfig        *Config
	currentConfigMu      = &sync.RWMutex{}
	openMeteoConfig      *Config
	openMeteoConfigMu    = &sync.RWMutex{}
	lastOpenMeteoValues  *lastLoggedValues
	scanTriggerCh        = make(chan struct{}, 1)
	deviceStatusGauge    = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "govee_device_status",
			Help: "Status of configured Govee devices (active, stale, never_seen)",
		},
		[]string{"name", "status"},
	)
	deviceLastSeenGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "govee_device_last_seen_seconds",
			Help: "Unix time of the last BLE advertisement per device; survives a stale reset so the UI can report how long ago a sensor went quiet",
		},
		[]string{"name"},
	)
)

// Application constants
const (
	goveeManufacturerID = uint16(0xEC88)
	shutdownTimeout     = 8 * time.Second
)

var statusLabels = []string{"active", "stale", "never_seen"}

func init() {
	// Register Prometheus metrics
	prometheus.MustRegister(temperatureGauge)
	prometheus.MustRegister(humidityGauge)
	prometheus.MustRegister(batteryGauge)
	prometheus.MustRegister(openMeteoTemperatureGauge)
	prometheus.MustRegister(openMeteoHumidityGauge)
	prometheus.MustRegister(deviceStatusGauge)
	prometheus.MustRegister(deviceLastSeenGauge)
}

// loadKnownGovees loads device configuration from config into the knownGovees map
func loadKnownGovees(config *Config) {
	if config == nil {
		log.Println("Warning: No configuration provided. No devices will be monitored.")
		return
	}

	newMap := make(map[string]KnownGovee)

	for _, device := range config.Devices {
		if device.MAC == "" || device.Name == "" {
			log.Printf("Skipping device with missing MAC or name: %+v", device)
			continue
		}

		displayName := device.Name
		if device.DisplayName != "" {
			displayName = device.DisplayName
		}

		mac := strings.ToUpper(device.MAC)
		newMap[mac] = KnownGovee{
			Name:           device.Name,
			DisplayName:    displayName,
			Group:          device.Group,
			TempOffset:     device.Offsets.Temperature,
			HumidityOffset: device.Offsets.Humidity,
		}
	}

	mutex.Lock()
	// Clean up state for devices that were removed from config
	existingNames := make(map[string]struct{})
	for _, device := range newMap {
		existingNames[device.Name] = struct{}{}
	}
	// Iterate the old device map, not lastUpdateTime: a reset device keeps its
	// status and last-seen labels but no lastUpdateTime entry, and would leak.
	for _, old := range knownGovees {
		name := old.Name
		if _, ok := existingNames[name]; !ok {
			delete(lastUpdateTime, name)
			delete(deviceFirstSeen, name)
			for _, status := range statusLabels {
				deviceStatusGauge.DeleteLabelValues(name, status)
			}
			deviceLastSeenGauge.DeleteLabelValues(name)
		}
	}

	knownGovees = newMap
	mutex.Unlock()

	// Format and log the known devices
	if len(knownGovees) == 0 {
		log.Println("Warning: No devices configured. Add devices to config.yaml to start monitoring.")
	} else {
		log.Println("Loaded known Govee H5075 devices:")
		for mac, device := range knownGovees {
			groupInfo := strings.Repeat(" ", 13) // keep the column width stable even when group is empty
			if device.Group != "" {
				groupInfo = fmt.Sprintf(" [%-10s]", device.Group)
			}

			displayInfo := fmt.Sprintf(" %-25s", "")
			if device.DisplayName != "" && device.DisplayName != device.Name {
				displayInfo = fmt.Sprintf(" Display: %-15s", device.DisplayName)
			}

			log.Printf("  %-17s -> Name: %-15s%s%s  TempOffset: %6.1f°C  HumidityOffset: %6.1f%%",
				mac,
				device.Name,
				groupInfo,
				displayInfo,
				device.TempOffset,
				device.HumidityOffset)
		}
	}

	// Initialize status metrics for configured devices
	updateAllDeviceStatuses(parseDuration(config.Metrics.StaleThreshold))
}

// dbusBus is the subset of *dbus.Conn that BLE recovery needs. It exists as an
// interface so stopStaleBlueZDiscovery can be unit-tested with a fake bus —
// asserting in particular that the shared connection is never closed — without a
// live system bus. Close() is included so a reintroduced bus.Close() call still
// compiles and is caught by the test rather than slipping through.
type dbusBus interface {
	Object(dest string, path dbus.ObjectPath) dbus.BusObject
	Close() error
}

// systemBusProvider returns the shared system bus connection. It is a package
// variable so tests can substitute a fake. In production it returns the godbus
// process-wide singleton (the same one the tinygo bluetooth library uses).
var systemBusProvider = func() (dbusBus, error) {
	bus, err := dbus.SystemBus()
	if err != nil {
		return nil, err
	}
	return bus, nil
}

// stopStaleBlueZDiscovery calls StopDiscovery directly on BlueZ to clear a
// discovery session left dangling by a previous Scan() on this process. Without
// this, the next StartDiscovery call returns "Operation already in progress".
// A 5 s timeout prevents this from blocking shutdown or startup if the HCI adapter is stuck.
//
// IMPORTANT: dbus.SystemBus() returns a process-wide *shared* singleton connection
// that the tinygo bluetooth library also uses (adapter_linux.go calls SystemBus()
// too). We MUST NOT Close() it — doing so tears the connection out from under the
// BLE library ("dbus: connection closed by user") and bricks scanning. Reusing the
// same connection is also what makes StopDiscovery effective: BlueZ tracks discovery
// per D-Bus sender, so the StopDiscovery only clears the library's session when it
// runs on the library's own connection.
func stopStaleBlueZDiscovery() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	bus, err := systemBusProvider()
	if err != nil {
		log.Printf("BLE recovery: D-Bus connect failed: %v", err)
		return
	}
	obj := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/hci0"))
	if call := obj.CallWithContext(ctx, "org.bluez.Adapter1.StopDiscovery", 0); call.Err != nil {
		log.Printf("BLE recovery: StopDiscovery: %v", call.Err)
	} else {
		log.Printf("BLE recovery: cleared stale BlueZ discovery session")
	}
}

// ensureAdapterPowered sets org.bluez.Adapter1.Powered = true so the container can
// recover when the HCI adapter comes back un-powered — e.g. after the host's
// bluetooth service is restarted, or when BlueZ's [Policy] AutoEnable is off (common
// on DietPi). tinygo's adapter.Enable() only reads the adapter's address; it never
// powers the controller on, so without this a powered-off adapter loops forever on
// "bluetooth: adaptor is not powered". Setting Powered=true is idempotent in BlueZ.
// Uses the shared system bus (see stopStaleBlueZDiscovery) and never closes it.
func ensureAdapterPowered() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	bus, err := systemBusProvider()
	if err != nil {
		log.Printf("BLE recovery: D-Bus connect failed: %v", err)
		return
	}
	obj := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/hci0"))
	call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0,
		"org.bluez.Adapter1", "Powered", dbus.MakeVariant(true))
	if call.Err != nil {
		log.Printf("BLE recovery: powering on adapter failed: %v", call.Err)
	} else {
		log.Printf("BLE recovery: ensured Bluetooth adapter is powered on")
	}
}

// powerCycleDelay is how long the adapter stays off during a power cycle. A
// package variable so tests don't have to wait out the real delay.
var powerCycleDelay = 2 * time.Second

// powerCycleAdapter turns the adapter off and back on (Powered=false, then true).
// This is the last-resort recovery for a wedged bluetoothd discovery state machine:
// when the process is killed mid-discovery, BlueZ (observed on 5.66) can be left
// reporting Discovering=true with no owning client — it then defers every
// StartDiscovery reply forever and answers StopDiscovery with "No discovery
// started", so neither stopStaleBlueZDiscovery nor ensureAdapterPowered can help.
// Powering the adapter off forces bluetoothd to run its discovery cleanup and
// resync with the controller. Uses the shared system bus and never closes it
// (see stopStaleBlueZDiscovery).
func powerCycleAdapter() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	bus, err := systemBusProvider()
	if err != nil {
		log.Printf("BLE recovery: D-Bus connect failed: %v", err)
		return
	}
	obj := bus.Object("org.bluez", dbus.ObjectPath("/org/bluez/hci0"))
	if call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0,
		"org.bluez.Adapter1", "Powered", dbus.MakeVariant(false)); call.Err != nil {
		log.Printf("BLE recovery: powering off adapter failed: %v", call.Err)
		return
	}
	time.Sleep(powerCycleDelay)
	if call := obj.CallWithContext(ctx, "org.freedesktop.DBus.Properties.Set", 0,
		"org.bluez.Adapter1", "Powered", dbus.MakeVariant(true)); call.Err != nil {
		log.Printf("BLE recovery: powering adapter back on failed: %v", call.Err)
		return
	}
	log.Printf("BLE recovery: power-cycled the Bluetooth adapter to reset BlueZ discovery state")
}

// scanFailuresBeforePowerCycle is the number of consecutive Scan() failures after
// which recovery escalates from StopDiscovery/power-on to a full adapter power
// cycle (and again every multiple thereafter).
const scanFailuresBeforePowerCycle = 3

func startBLEScanner(ctx context.Context, config *Config) {
	// Add retry logic for enabling the adapter
	maxRetries := 3
	for i := 0; i < maxRetries; i++ {
		if err := adapter.Enable(); err != nil {
			if i == maxRetries-1 {
				log.Fatalf("Failed to enable Bluetooth adapter after %d attempts: %v", maxRetries, err)
			}
			log.Printf("Failed to enable Bluetooth adapter (attempt %d/%d): %v", i+1, maxRetries, err)
			time.Sleep(2 * time.Second)
			continue
		}
		break
	}

	// Power on the adapter (it may be un-powered after a host bluetooth restart) and
	// clear any stale BlueZ discovery session from a previous run before starting.
	ensureAdapterPowered()
	stopStaleBlueZDiscovery()

	log.Println("Scanning for Govee H5075 devices...")

	consecutiveFailures := 0

	for {
		select {
		case <-ctx.Done():
			adapter.StopScan()
			return
		default:
			scanCtx, cancel := context.WithTimeout(ctx, parseDuration(config.Bluetooth.ScanDuration))

			// Stop the scan when duration expires even if no BLE packets arrive.
			// adapter.Scan() blocks on a channel loop; without this goroutine it
			// can hang forever if StartDiscovery stalls (the library calls it async
			// precisely because it can block when the adapter was recently stopped).
			go func() {
				<-scanCtx.Done()
				adapter.StopScan()
			}()

			err := adapter.Scan(func(_ *bluetooth.Adapter, device bluetooth.ScanResult) {
				scanCallback(device)
			})

			cancel()

			if err != nil {
				consecutiveFailures++
				log.Printf("Scanning failed (%d consecutive), retrying in 5 seconds: %v", consecutiveFailures, err)
				ensureAdapterPowered()
				stopStaleBlueZDiscovery()
				if consecutiveFailures%scanFailuresBeforePowerCycle == 0 {
					powerCycleAdapter()
				}
				if enableErr := adapter.Enable(); enableErr != nil {
					log.Printf("Failed to re-enable Bluetooth adapter: %v", enableErr)
				}
				time.Sleep(5 * time.Second)
				continue
			}

			consecutiveFailures = 0

			// Log completion of scan and upcoming sleep period
			scanInterval := parseDuration(config.Bluetooth.ScanInterval)
			log.Printf("Scan completed. Sleeping for %v until next scan...", scanInterval)

			// Rest period between scans (interruptible by manual trigger)
			select {
			case <-ctx.Done():
				return
			case <-time.After(scanInterval):
			case <-scanTriggerCh:
				log.Println("Manual scan triggered, skipping sleep interval")
			}
		}
	}
}

func scanCallback(device bluetooth.ScanResult) {
	macAddr := strings.ToUpper(device.Address.String())

	mutex.Lock()
	govee, exists := knownGovees[macAddr]
	mutex.Unlock()

	if !exists {
		return
	}

	// Get Manufacturer Data
	manufacturerDataElements := device.ManufacturerData()
	if len(manufacturerDataElements) == 0 {
		return // No manufacturer data, ignore
	}

	// Extract manufacturer data payload
	for _, element := range manufacturerDataElements {
		if element.CompanyID == goveeManufacturerID {
			parseGoveeData(govee, element.Data)
		}
	}
}

func parseGoveeData(govee KnownGovee, data []byte) {
	if len(data) < 5 {
		log.Printf("[%s] Ignoring invalid data (length: %d): %v", govee.Name, len(data), data)
		return
	}

	// Validate data[1:4] contains valid temperature/humidity encoding
	if data[1] == 0 && data[2] == 0 && data[3] == 0 {
		log.Printf("[%s] Ignoring invalid zero readings", govee.Name)
		return
	}

	// Add reasonable bounds checking
	const (
		minTemp     = -40.0
		maxTemp     = 60.0
		minHumidity = 0.0
		maxHumidity = 100.0
	)

	// Extract the 3-byte temperature/humidity raw value (Big Endian)
	raw := uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3])

	// Handle negative temperatures (if the highest bit is set)
	var isNegative bool
	if raw&0x800000 != 0 {
		isNegative = true
		raw ^= 0x800000
	}

	// Extract temperature & humidity
	temperature := float64(int(raw/1000)) / 10.0
	if isNegative {
		temperature = -temperature
	}
	humidity := float64(raw%1000) / 10.0

	// Validate temperature and humidity before applying offsets
	if temperature < minTemp || temperature > maxTemp {
		log.Printf("[%s] WARNING: Invalid Temperature Value %.2f°C (Ignoring)", govee.Name, temperature)
		return
	}

	if humidity < minHumidity || humidity > maxHumidity {
		log.Printf("[%s] WARNING: Invalid Humidity Value %.2f%% (Ignoring)", govee.Name, humidity)
		return
	}

	// Extract battery level (last byte)
	batteryLevel := int(data[4])

	// Apply calibration offsets from configuration
	temperature += govee.TempOffset
	humidity += govee.HumidityOffset

	// Check if values have changed from last logged values
	// Use epsilon comparison for floating point values to handle precision issues
	const epsilon = 0.01 // 0.01°C for temperature, 0.01% for humidity

	// One critical section for all shared state: between separate locks a
	// concurrent hot-reload (loadKnownGovees) could swap knownGovees mid-way,
	// leaving the log padding inconsistent with the values just logged.
	mutex.Lock()
	lastValues, exists := deviceLastLoggedVals[govee.Name]
	valuesChanged := !exists ||
		lastValues.Battery != batteryLevel ||
		math.Abs(lastValues.Temperature-temperature) >= epsilon ||
		math.Abs(lastValues.Humidity-humidity) >= epsilon

	if valuesChanged {
		// Update last logged values
		deviceLastLoggedVals[govee.Name] = lastLoggedValues{
			Temperature: temperature,
			Humidity:    humidity,
			Battery:     batteryLevel,
		}
	}

	// Find the longest name in knownGovees for consistent log padding
	maxNameLength := 0
	for _, g := range knownGovees {
		if len(g.Name) > maxNameLength {
			maxNameLength = len(g.Name)
		}
	}

	if _, seen := deviceFirstSeen[govee.Name]; !seen {
		deviceFirstSeen[govee.Name] = time.Now()
	}
	lastUpdateTime[govee.Name] = time.Now()
	deviceLastSeenGauge.WithLabelValues(govee.Name).Set(float64(lastUpdateTime[govee.Name].Unix()))
	setDeviceStatusLocked(govee.Name, "active")
	mutex.Unlock()

	// Only log if values have changed
	if valuesChanged {
		// Format the log message with padding
		logMsg := fmt.Sprintf("%-*s | Temp: %5.2f°C | Humidity: %5.2f%% | Battery: %3d%%",
			maxNameLength,
			govee.Name,
			temperature,
			humidity,
			batteryLevel)

		log.Println(logMsg)
	}

	// Update Prometheus metrics (client_golang gauges are internally synchronized)
	temperatureGauge.WithLabelValues(govee.Name).Set(temperature)
	humidityGauge.WithLabelValues(govee.Name).Set(humidity)
	batteryGauge.WithLabelValues(govee.Name).Set(float64(batteryLevel))
}

// restartRequiredChanges lists the config fields that goroutines capture at
// startup and that therefore only take effect after a restart: the BLE scan
// timings and the stale-metrics refresh interval / threshold. Hot-reload
// updates everything else; for these the operator needs to be told.
func restartRequiredChanges(oldCfg, newCfg *Config) []string {
	if oldCfg == nil {
		return nil
	}
	var changed []string
	check := func(key, oldVal, newVal string) {
		if oldVal != newVal {
			changed = append(changed, key)
		}
	}
	check("bluetooth.scanInterval", oldCfg.Bluetooth.ScanInterval, newCfg.Bluetooth.ScanInterval)
	check("bluetooth.scanDuration", oldCfg.Bluetooth.ScanDuration, newCfg.Bluetooth.ScanDuration)
	check("metrics.refreshInterval", oldCfg.Metrics.RefreshInterval, newCfg.Metrics.RefreshInterval)
	check("metrics.staleThreshold", oldCfg.Metrics.StaleThreshold, newCfg.Metrics.StaleThreshold)
	return changed
}

func checkForStaleMetrics(config *Config) {
	mutex.Lock()
	defer mutex.Unlock()

	now := time.Now()
	staleThreshold := parseDuration(config.Metrics.StaleThreshold)
	for device, lastSeen := range lastUpdateTime {
		if now.Sub(lastSeen) > staleThreshold {
			temperatureGauge.DeleteLabelValues(device)
			humidityGauge.DeleteLabelValues(device)
			batteryGauge.DeleteLabelValues(device)
			// Drop the entry too: keeping it re-logs (and re-deletes) the reset
			// on every tick forever. The device returns to tracking when its
			// next advertisement lands in parseGoveeData.
			delete(lastUpdateTime, device)

			var macAddr string
			for mac, govee := range knownGovees {
				if govee.Name == device {
					macAddr = mac
					break
				}
			}

			if macAddr != "" {
				log.Printf("Metrics for device '%s' (MAC: %s) reset due to inactivity (last seen at %s)", device, macAddr, lastSeen)
			} else {
				log.Printf("Metrics for device '%s' reset due to inactivity (last seen at %s)", device, lastSeen)
			}
		}
	}

	updateAllDeviceStatusesLocked(staleThreshold, now)
}

// fetchOpenMeteoData fetches weather data from OpenMeteo API and updates Prometheus metrics
func fetchOpenMeteoData(ctx context.Context) {
	openMeteoConfigMu.RLock()
	config := openMeteoConfig
	openMeteoConfigMu.RUnlock()

	if config == nil || !config.OpenMeteo.Enabled {
		return
	}

	client := NewOpenMeteoClient(config.OpenMeteo.Latitude, config.OpenMeteo.Longitude)

	// Create a context with timeout for the API call
	apiCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	temp, humidity, err := client.GetTemperatureAndHumidity(apiCtx)
	if err != nil {
		log.Printf("Failed to fetch OpenMeteo data: %v", err)
		return
	}

	// Update Prometheus metrics
	openMeteoTemperatureGauge.Set(temp)
	openMeteoHumidityGauge.Set(float64(humidity))

	// Check if values have changed from last logged values
	// Use epsilon comparison for floating point values to handle precision issues
	const epsilon = 0.01 // 0.01°C for temperature, 0.01% for humidity
	openMeteoConfigMu.Lock()
	valuesChanged := lastOpenMeteoValues == nil ||
		math.Abs(lastOpenMeteoValues.Temperature-temp) >= epsilon ||
		math.Abs(lastOpenMeteoValues.Humidity-float64(humidity)) >= epsilon

	if valuesChanged {
		// Update last logged values
		lastOpenMeteoValues = &lastLoggedValues{
			Temperature: temp,
			Humidity:    float64(humidity),
			Battery:     0, // Not applicable for OpenMeteo
		}
	}
	openMeteoConfigMu.Unlock()

	// Only log if values have changed
	if valuesChanged {
		// Find the longest name in knownGovees for consistent padding
		maxNameLength := 0
		mutex.Lock()
		for _, g := range knownGovees {
			if len(g.Name) > maxNameLength {
				maxNameLength = len(g.Name)
			}
		}
		mutex.Unlock()

		// Format the log message with padding to match sensor logs
		logMsg := fmt.Sprintf("%-*s | Temp: %5.2f°C | Humidity: %5.2f%%",
			maxNameLength,
			"OpenMeteo",
			temp,
			float64(humidity))

		log.Println(logMsg)
	}
}

// updateOpenMeteoConfig safely updates the OpenMeteo configuration
func updateOpenMeteoConfig(newConfig *Config) {
	openMeteoConfigMu.Lock()
	oldEnabled := openMeteoConfig != nil && openMeteoConfig.OpenMeteo.Enabled
	oldInterval := ""
	oldLat := 0.0
	oldLon := 0.0
	if openMeteoConfig != nil {
		oldInterval = openMeteoConfig.OpenMeteo.Interval
		oldLat = openMeteoConfig.OpenMeteo.Latitude
		oldLon = openMeteoConfig.OpenMeteo.Longitude
	}

	openMeteoConfig = newConfig
	newEnabled := newConfig.OpenMeteo.Enabled
	openMeteoConfigMu.Unlock()

	// Log configuration changes
	if oldEnabled != newEnabled {
		if newEnabled {
			log.Printf("OpenMeteo: Enabled (interval: %s, location: %.4f, %.4f)",
				newConfig.OpenMeteo.Interval,
				newConfig.OpenMeteo.Latitude,
				newConfig.OpenMeteo.Longitude)
		} else {
			log.Println("OpenMeteo: Disabled")
		}
	} else if newEnabled {
		// Check if other settings changed
		if oldInterval != newConfig.OpenMeteo.Interval ||
			oldLat != newConfig.OpenMeteo.Latitude ||
			oldLon != newConfig.OpenMeteo.Longitude {
			log.Printf("OpenMeteo: Configuration updated (interval: %s, location: %.4f, %.4f)",
				newConfig.OpenMeteo.Interval,
				newConfig.OpenMeteo.Latitude,
				newConfig.OpenMeteo.Longitude)
		}
	}
}

// startOpenMeteoPoller starts a goroutine that periodically fetches OpenMeteo data
// with support for dynamic configuration updates
func startOpenMeteoPoller(ctx context.Context, config *Config) {
	// Initialize the shared config
	updateOpenMeteoConfig(config)

	if !config.OpenMeteo.Enabled {
		log.Println("OpenMeteo API integration is disabled (will start if enabled via config reload)")
	} else {
		log.Printf("Starting OpenMeteo API poller (interval: %s, location: %.4f, %.4f)",
			config.OpenMeteo.Interval,
			config.OpenMeteo.Latitude,
			config.OpenMeteo.Longitude)
	}

	// Fetch immediately on startup if enabled
	if config.OpenMeteo.Enabled {
		fetchOpenMeteoData(ctx)
	}

	// Dynamic ticker that respects configuration changes
	var ticker *time.Ticker
	var tickerC <-chan time.Time

	// Initialize ticker with current interval
	openMeteoConfigMu.RLock()
	currentInterval := parseDuration(openMeteoConfig.OpenMeteo.Interval)
	openMeteoConfigMu.RUnlock()
	ticker = time.NewTicker(currentInterval)
	tickerC = ticker.C
	defer ticker.Stop()

	// Track last interval to detect changes
	lastInterval := currentInterval

	for {
		select {
		case <-ctx.Done():
			return
		case <-tickerC:
			// Check if interval changed and recreate ticker if needed
			openMeteoConfigMu.RLock()
			cfg := openMeteoConfig
			newInterval := parseDuration(cfg.OpenMeteo.Interval)
			openMeteoConfigMu.RUnlock()

			if newInterval != lastInterval {
				ticker.Stop()
				ticker = time.NewTicker(newInterval)
				tickerC = ticker.C
				lastInterval = newInterval
				log.Printf("OpenMeteo: Polling interval updated to %s", cfg.OpenMeteo.Interval)
			}

			// Fetch data if enabled
			fetchOpenMeteoData(ctx)
		}
	}
}

func main() {
	// Initialize configuration
	config, sources, err := initConfig()
	if err != nil {
		log.Fatalf("Failed to initialize configuration: %v", err)
	}

	// Display configuration sources
	log.Println("Configuration loaded from:")
	log.Println("===========================")
	for _, source := range sources {
		log.Printf("  %-35s = %-20v [%s]", source.Key, source.Value, source.Source)
	}
	log.Println("===========================")

	// Load devices from configuration
	loadKnownGovees(config)

	// Create a context that will be canceled on shutdown
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Create a WaitGroup to track all goroutines
	var wg sync.WaitGroup

	// Store initial config in shared variable
	currentConfigMu.Lock()
	currentConfig = config
	currentConfigMu.Unlock()

	// Start configuration file watcher for hot-reload
	wg.Add(1)
	go func() {
		defer wg.Done()
		watchConfigFile(ctx, func(newConfig *Config) {
			currentConfigMu.RLock()
			oldConfig := currentConfig
			currentConfigMu.RUnlock()
			if changed := restartRequiredChanges(oldConfig, newConfig); len(changed) > 0 {
				log.Printf("Warning: %s changed but require a restart to take effect", strings.Join(changed, ", "))
			}
			loadKnownGovees(newConfig)
			updateOpenMeteoConfig(newConfig)
			// Update shared config for /config.js handler
			currentConfigMu.Lock()
			currentConfig = newConfig
			currentConfigMu.Unlock()
		})
	}()

	// Start the BLE scanner
	wg.Add(1)
	go func() {
		defer wg.Done()
		startBLEScanner(ctx, config)
	}()

	// Start the stale metrics checker with proper ticker
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(parseDuration(config.Metrics.RefreshInterval))
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				checkForStaleMetrics(config)
			}
		}
	}()

	// Start OpenMeteo API poller (always start so it can be dynamically enabled)
	wg.Add(1)
	go func() {
		defer wg.Done()
		startOpenMeteoPoller(ctx, config)
	}()

	// Serve static files with correct MIME types
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})
	mux.HandleFunc("/scan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		select {
		case scanTriggerCh <- struct{}{}:
			log.Println("Manual scan triggered via API")
		default:
			// Trigger already pending, no-op
		}
		w.WriteHeader(http.StatusAccepted)
	})

	// Serve threshold configuration as JavaScript
	mux.HandleFunc("/config.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-cache")

		// Get current config (supports hot-reload)
		currentConfigMu.RLock()
		cfg := currentConfig
		currentConfigMu.RUnlock()

		// Build device groups map
		mutex.Lock()
		deviceGroups := make(map[string]string)
		deviceDisplayNames := make(map[string]string)
		for _, device := range knownGovees {
			deviceGroups[device.Name] = device.Group
			if device.DisplayName != "" && device.DisplayName != device.Name {
				deviceDisplayNames[device.Name] = device.DisplayName
			}
		}
		mutex.Unlock()

		// Convert to JSON securely using encoding/json
		deviceGroupsJSON, err := json.Marshal(deviceGroups)
		if err != nil {
			log.Printf("Error marshaling device groups: %v", err)
			deviceGroupsJSON = []byte("{}")
		}

		deviceDisplayNamesJSON, err := json.Marshal(deviceDisplayNames)
		if err != nil {
			log.Printf("Error marshaling device display names: %v", err)
			deviceDisplayNamesJSON = []byte("{}")
		}

		configJS := fmt.Sprintf(`// Dashboard configuration from environment variables
window.DASHBOARD_CONFIG = {
    TEMPERATURE_MIN: %v,
    TEMPERATURE_MAX: %v,
    TEMPERATURE_LOW_THRESHOLD: %v,
    TEMPERATURE_HIGH_THRESHOLD: %v,
    HUMIDITY_LOW_THRESHOLD: %v,
    HUMIDITY_HIGH_THRESHOLD: %v,
    BATTERY_LOW_THRESHOLD: %v,
    SCAN_DURATION_MS: %v,
    DEVICE_GROUPS: %s,
    DEVICE_DISPLAY_NAMES: %s
};`,
			cfg.Thresholds.Temperature.Min,
			cfg.Thresholds.Temperature.Max,
			cfg.Thresholds.Temperature.Low,
			cfg.Thresholds.Temperature.High,
			cfg.Thresholds.Humidity.Low,
			cfg.Thresholds.Humidity.High,
			cfg.Thresholds.Battery.Low,
			parseDuration(cfg.Bluetooth.ScanDuration).Milliseconds(),
			string(deviceGroupsJSON),
			string(deviceDisplayNamesJSON),
		)
		w.Write([]byte(configJS))
	})

	// Middleware to add no-cache headers for all responses
	noCacheHandler := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Set cache control headers to prevent caching
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
			h.ServeHTTP(w, r)
		})
	}

	// Create FileServer with no-cache headers
	fs := http.FileServer(http.Dir("static"))
	mux.Handle("/static/", noCacheHandler(http.StripPrefix("/static/", fs)))
	mux.Handle("/", noCacheHandler(fs))

	server := &http.Server{
		Addr:    ":" + config.Server.Port,
		Handler: mux,
	}

	// Set up signal handling for graceful shutdown
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	// Start server in a goroutine
	go func() {
		log.Printf(`Starting metrics server with configuration:
    Port:             %s
    Scan Duration:    %v
    Scan Interval:    %v
    Refresh Interval: %v
    Stale Threshold:  %v`,
			config.Server.Port,
			config.Bluetooth.ScanDuration,
			config.Bluetooth.ScanInterval,
			config.Metrics.RefreshInterval,
			config.Metrics.StaleThreshold)
		if err := server.ListenAndServe(); err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
			cancel() // Cancel context on server error
		}
	}()

	// Wait for shutdown signal
	<-stop
	log.Println("Shutting down...")

	// Cancel context to stop all goroutines
	cancel()

	// Create shutdown context with timeout
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer shutdownCancel()

	// Shutdown HTTP server
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("Error during server shutdown: %v", err)
	}

	// Wait for goroutines, but don't block past the shutdown deadline.
	// The BLE goroutine can hang in StopDiscovery if the HCI adapter is stuck;
	// exiting on time lets the D-Bus connection close cleanly so BlueZ can
	// release the discovery session rather than leaving it stranded.
	wgDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(wgDone)
	}()
	select {
	case <-wgDone:
		log.Println("Shutdown complete")
	case <-shutdownCtx.Done():
		log.Println("Shutdown timed out waiting for goroutines — forcing exit")
	}
}

// setDeviceStatusLocked sets status metrics for a device, ensuring only one status is 1.
// Caller must hold mutex.
func setDeviceStatusLocked(name, status string) {
	for _, s := range statusLabels {
		val := 0.0
		if s == status {
			val = 1.0
		}
		deviceStatusGauge.WithLabelValues(name, s).Set(val)
	}
}

// updateAllDeviceStatusesLocked recalculates statuses for all known devices.
// Caller must hold mutex.
func updateAllDeviceStatusesLocked(staleThreshold time.Duration, now time.Time) {
	for _, g := range knownGovees {
		name := g.Name
		lastSeen, ok := lastUpdateTime[name]
		if !ok {
			setDeviceStatusLocked(name, "never_seen")
			continue
		}

		if now.Sub(lastSeen) > staleThreshold {
			setDeviceStatusLocked(name, "stale")
		} else {
			setDeviceStatusLocked(name, "active")
		}
	}
}

// updateAllDeviceStatuses is a thread-safe wrapper for updating all device statuses.
func updateAllDeviceStatuses(staleThreshold time.Duration) {
	mutex.Lock()
	now := time.Now()
	updateAllDeviceStatusesLocked(staleThreshold, now)
	mutex.Unlock()
}
