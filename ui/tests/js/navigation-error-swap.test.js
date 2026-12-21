'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { loadAlpineListeners } = require('./helpers/alpine-listeners');

function beforeSwapEvent(status, headers) {
    return {
        detail: {
            xhr: { status, getResponseHeader: name => headers[name] ?? null },
            shouldSwap: false,
            isError: true,
        },
    };
}

function dispatchBeforeSwap(event) {
    const listeners = loadAlpineListeners();
    for (const listener of listeners['htmx:beforeSwap'] || []) listener(event);
    return event.detail;
}

test.afterEach(() => {
    delete global.window;
    delete global.document;
});

test('swaps an error response the server marked as a page navigation', () => {
    const detail = dispatchBeforeSwap(beforeSwapEvent(404, { 'X-Wander-Navigation-Error': 'true' }));

    assert.equal(detail.shouldSwap, true);
    assert.equal(detail.isError, false);
});

// Tab, table and polling requests are never marked, so their errors must
// leave the page alone rather than replace it with an error page.
for (const [name, headers] of [
    ['no marker', {}],
    ['marker not true', { 'X-Wander-Navigation-Error': 'false' }],
]) {
    test(`leaves an unmarked error response unswapped: ${name}`, () => {
        const detail = dispatchBeforeSwap(beforeSwapEvent(500, headers));

        assert.equal(detail.shouldSwap, false);
        assert.equal(detail.isError, true);
    });
}
