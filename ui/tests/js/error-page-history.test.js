'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');

function fakeWindow() {
    const listeners = {};
    const win = {
        reloads: 0,
        location: { reload() { win.reloads += 1; } },
        addEventListener(name, listener) { (listeners[name] ||= []).push(listener); },
        fire(name) { (listeners[name] || []).forEach((listener) => listener({ type: name })); },
        listenerNames() { return Object.keys(listeners); },
    };
    return win;
}

test('error page reloads when history traversal fires popstate', () => {
    const { install } = require('../../static/js/error-page-history.js');
    const win = fakeWindow();
    install(win);
    assert.equal(win.reloads, 0, 'installing must not reload');
    win.fire('popstate');
    assert.equal(win.reloads, 1);
});

test('error page listens to popstate only', () => {
    const { install } = require('../../static/js/error-page-history.js');
    const win = fakeWindow();
    install(win);
    assert.deepEqual(win.listenerNames(), ['popstate']);
});
