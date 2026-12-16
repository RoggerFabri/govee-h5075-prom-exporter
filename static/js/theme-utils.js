// Theme helpers - pure, node-testable (concatenated into app.js)

// First-visit theme: the user's stored choice always wins; with nothing
// stored, follow the OS until they pick one.
function resolveInitialTheme(storedTheme, systemPrefersLight) {
    if (storedTheme === 'light' || storedTheme === 'dark') return storedTheme;
    return systemPrefersLight ? 'light' : 'dark';
}

if (typeof module !== 'undefined') {
    module.exports = { resolveInitialTheme };
}
