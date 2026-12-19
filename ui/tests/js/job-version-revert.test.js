'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');

function loadRevert() {
    const events = [];
    const requests = [];
    const timers = [];
    global.document = { addEventListener: () => {} };
    global.window = {
        location: { reload: () => events.push('reload') },
        wanderScopeURL: value => `${value}?namespace=team-a&region=west`,
        htmx: { ajax: (verb, url, options) => requests.push({ verb, url, options }) },
        dispatchEvent: event => events.push(event),
    };
    global.setTimeout = callback => timers.push(callback);
    global.CustomEvent = class CustomEvent { constructor(type, init) { this.type = type; this.detail = init.detail; } };
    delete require.cache[require.resolve('../../static/js/alpine-patterns.js')];
    require('../../static/js/alpine-patterns.js');

    const component = global.window.alpinePatterns.jobVersionRevert();
    component.$root = { dataset: { revertBase: '/ui/jobs/nightly%2Fperiodic-1/versions/' } };
    return { component, events, requests, timers };
}

const realSetTimeout = global.setTimeout;

test.afterEach(() => {
    delete global.window;
    delete global.document;
    delete global.CustomEvent;
    global.setTimeout = realSetTimeout;
});

test('opens on the chosen version and posts the scoped revert for it', () => {
    const { component, requests } = loadRevert();
    assert.equal(component.revertModalOpen, false);

    component.openRevert(3);
    assert.equal(component.revertModalOpen, true);
    assert.equal(component.revertVersion, 3);

    const button = { id: 'confirm' };
    component.confirmRevert({ currentTarget: button });
    assert.equal(component.revertModalOpen, false);
    assert.deepEqual(requests, [{
        verb: 'POST',
        url: '/ui/jobs/nightly%2Fperiodic-1/versions/3/revert?namespace=team-a&region=west',
        options: { source: button, swap: 'none' },
    }]);
});

test('closes without a request when cancelled', () => {
    const { component, requests } = loadRevert();
    component.openRevert(1);
    component.closeRevert();
    assert.equal(component.revertModalOpen, false);
    assert.equal(requests.length, 0);
});

test('reports the outcome as a toast and reloads only on success', () => {
    const success = loadRevert();
    success.component.openRevert(2);
    success.component.revertFinished({ detail: { successful: true } });
    assert.equal(success.events[0].type, 'show-toast');
    assert.deepEqual(success.events[0].detail, { variant: 'success', message: 'Job reverted to version 2' });
    assert.equal(success.timers.length, 1);
    success.timers[0]();
    assert.equal(success.events.at(-1), 'reload');

    const failure = loadRevert();
    failure.component.revertFinished({ detail: { successful: false } });
    assert.deepEqual(failure.events[0].detail, { variant: 'error', message: 'Failed to revert job' });
    assert.equal(failure.timers.length, 0);
});
