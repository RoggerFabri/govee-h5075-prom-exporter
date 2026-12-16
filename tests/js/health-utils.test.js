const test = require('node:test');
const assert = require('node:assert');
const { staleRoomNames } = require('../../static/js/health-utils.js');

test('staleRoomNames: nothing stale is an empty list', () => {
    assert.deepStrictEqual(staleRoomNames([]), []);
    assert.deepStrictEqual(staleRoomNames([{ name: 'Hall', status: 'active' }]), []);
});

test('staleRoomNames: stale and never-seen sensors count', () => {
    assert.deepStrictEqual(staleRoomNames([{ name: 'Utility', status: 'stale' }]), ['Utility']);
    assert.deepStrictEqual(staleRoomNames([{ name: 'Attic', status: 'never_seen' }]), ['Attic']);
});

test('staleRoomNames: the weather station is exempt even when stale', () => {
    assert.deepStrictEqual(
        staleRoomNames([{ name: 'Outdoor', status: 'stale', isWeatherStation: true }]),
        []
    );
});

test('staleRoomNames: input order is preserved', () => {
    const rooms = [
        { name: 'Greenhouse', status: 'active' },
        { name: 'Garage', status: 'never_seen' },
        { name: 'Utility', status: 'stale' },
    ];
    assert.deepStrictEqual(staleRoomNames(rooms), ['Garage', 'Utility']);
});
