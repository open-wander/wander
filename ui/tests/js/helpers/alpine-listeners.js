'use strict';

// loadAlpineListeners loads alpine-patterns.js against a fake document and
// returns the document-level listeners it registered, keyed by event type.
function loadAlpineListeners() {
    const listeners = {};
    global.document = {
        addEventListener: (type, listener) => { (listeners[type] ||= []).push(listener); },
        querySelectorAll: () => [],
    };
    global.window = {};
    delete require.cache[require.resolve('../../../static/js/alpine-patterns.js')];
    require('../../../static/js/alpine-patterns.js');
    return listeners;
}

module.exports = { loadAlpineListeners };
