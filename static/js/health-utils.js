// Health helpers - pure, node-testable (concatenated into app.js)

// Rooms that deserve a warning: stale or never-seen sensors, weather
// station exempt (its feed is an API, not a battery-powered sensor).
function staleRoomNames(roomEntries) {
    return roomEntries
        .filter(({ status, isWeatherStation }) =>
            (status === 'stale' || status === 'never_seen') && !isWeatherStation)
        .map(({ name }) => name);
}

if (typeof module !== 'undefined') {
    module.exports = { staleRoomNames };
}
