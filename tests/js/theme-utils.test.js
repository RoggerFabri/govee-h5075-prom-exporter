const test = require('node:test');
const assert = require('node:assert');
const { resolveInitialTheme } = require('../../static/js/theme-utils.js');

test('resolveInitialTheme: a stored choice always wins', () => {
    assert.strictEqual(resolveInitialTheme('dark', true), 'dark');
    assert.strictEqual(resolveInitialTheme('light', false), 'light');
});

test('resolveInitialTheme: with nothing stored, follow the system', () => {
    assert.strictEqual(resolveInitialTheme(null, true), 'light');
    assert.strictEqual(resolveInitialTheme(null, false), 'dark');
});
