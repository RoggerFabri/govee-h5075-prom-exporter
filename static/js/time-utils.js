// Time formatting helpers - pure, node-testable (concatenated into app.js)

// Human age of a duration: 'now' under 5s, seconds under a minute,
// minutes under an hour, null past that so callers show an absolute clock.
function formatRelativeAge(ageMs) {
    if (ageMs < 5000) return 'now';
    const totalSeconds = Math.floor(ageMs / 1000);
    if (totalSeconds < 60) return `${totalSeconds}s ago`;
    const totalMinutes = Math.floor(totalSeconds / 60);
    if (totalMinutes < 60) return `${totalMinutes}m ago`;
    return null;
}

if (typeof module !== 'undefined') {
    module.exports = { formatRelativeAge };
}
