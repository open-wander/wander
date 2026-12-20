'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');

function loadListeners() {
    const listeners = {};
    global.document = {
        addEventListener: (type, listener) => { (listeners[type] ||= []).push(listener); },
        querySelectorAll: () => [],
    };
    global.window = {};
    delete require.cache[require.resolve('../../static/js/alpine-patterns.js')];
    require('../../static/js/alpine-patterns.js');
    return listeners;
}

function fakeRow() {
    const attributes = {};
    return {
        attributes,
        dataset: {},
        setAttribute: (name, value) => { attributes[name] = value; },
        hasAttribute: name => name in attributes,
        closest: selector => (selector === '.file-tree-node' ? {} : null),
        addEventListener: () => {},
    };
}

function fakeRoot(rows) {
    return { querySelectorAll: () => rows };
}

test.afterEach(() => {
    delete global.window;
    delete global.document;
});

test('enhances the file tree that an outerHTML swap put in the document', () => {
    const listeners = loadListeners();
    const newRow = fakeRow();
    const replacedRow = fakeRow();
    const event = {
        target: fakeRoot([newRow]),
        // After an outerHTML swap htmx reports the replaced element here.
        detail: { target: fakeRoot([replacedRow]) },
    };

    for (const listener of listeners['htmx:afterSettle']) listener(event);

    assert.equal(newRow.attributes.role, 'button');
    assert.equal(newRow.attributes['aria-expanded'], 'false');
    assert.deepEqual(replacedRow.attributes, {});
});
