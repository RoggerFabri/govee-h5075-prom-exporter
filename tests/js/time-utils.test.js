const test = require('node:test');
const assert = require('node:assert');
const { formatRelativeAge } = require('../../static/js/time-utils.js');

test('formatRelativeAge: under five seconds reads as now', () => {
    assert.strictEqual(formatRelativeAge(0), 'now');
    assert.strictEqual(formatRelativeAge(4999), 'now');
});

test('formatRelativeAge: whole seconds below a minute', () => {
    assert.strictEqual(formatRelativeAge(5000), '5s ago');
    assert.strictEqual(formatRelativeAge(59999), '59s ago');
});

test('formatRelativeAge: whole minutes below an hour', () => {
    assert.strictEqual(formatRelativeAge(60000), '1m ago');
    assert.strictEqual(formatRelativeAge(3599000), '59m ago');
});

test('formatRelativeAge: an hour or older hands back to the absolute clock', () => {
    assert.strictEqual(formatRelativeAge(3600000), null);
});
