'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');

// loadEditor loads the job definition editor with just enough of a browser for
// the plan flow, and a fetch that answers with the given plan response.
function loadEditor(planResponse) {
    const requests = [];
    global.window = {
        location: { href: '' },
        dispatchEvent: () => {},
        wanderScopeURL: value => value,
    };
    // The bundle installs its stylesheet when it loads.
    global.document = {
        addEventListener: () => {},
        createElement: () => ({ textContent: '' }),
        head: { appendChild: () => {} },
    };
    global.CustomEvent = class CustomEvent {
        constructor(type, init) {
            this.type = type;
            this.detail = init && init.detail;
        }
    };
    global.fetch = async (url, options) => {
        requests.push({ url, options });
        return { ok: true, json: async () => planResponse };
    };

    delete require.cache[require.resolve('../../static/js/codemirror-bundle.js')];
    require('../../static/js/codemirror-bundle.js');

    const component = global.window.jobDefinitionEditor('job "a" {}', 'hcl', 'example');
    component.hasChanges = true;
    component.currentValue = 'job "a" { meta { x = "y" } }';
    return { component, requests };
}

// The Definition tab's plan modal reads planResult.admission, so the plan
// response has to reach the component whole.
test('planJob keeps the admission summary on the plan result', async () => {
    const { component, requests } = loadEditor({
        created: 1,
        diff: '+ Meta[owner]',
        admission: {
            controllers: ['labeller'],
            changes: [{ path: '/Meta/owner', kind: 'added', controller: 'labeller', label: 'added by labeller' }],
        },
    });

    await component.planJob();

    assert.equal(requests.length, 1);
    assert.equal(component.showPlanModal, true);
    assert.deepEqual(component.planResult.admission.controllers, ['labeller']);
    assert.equal(component.planResult.admission.changes[0].label, 'added by labeller');
    assert.deepEqual(component.planResult.warnings, []);
});

// A plan with no controller configured carries no summary, and the panel must
// stay out of the way rather than break the modal.
test('planJob tolerates a plan response without an admission summary', async () => {
    const { component } = loadEditor({ created: 1, diff: '+ Meta[owner]' });

    await component.planJob();

    assert.equal(component.showPlanModal, true);
    assert.equal(component.planResult.admission, undefined);
});
