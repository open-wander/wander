(function (root, factory) {
    'use strict';

    const api = factory();
    if (typeof module === 'object' && module.exports) {
        module.exports = api;
    }
    if (root && root.addEventListener && root.location) {
        api.install(root);
    }
}(typeof window !== 'undefined' ? window : globalThis, function () {
    'use strict';

    // The standalone error pages carry no htmx, so a Back step to an entry that
    // htmx pushed fires popstate with nothing listening and the error stays on
    // screen. The traversal has already moved location to the target entry, so
    // a reload renders the page the URL names. Only popstate is handled: a
    // reload fires none, so there is no loop.
    function install(win) {
        win.addEventListener('popstate', function () {
            win.location.reload();
        });
    }

    return { install };
}));
