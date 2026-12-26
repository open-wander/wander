/**
 * Alpine.js Component Patterns for Wander UI
 *
 * This file provides reusable Alpine.js data patterns for common UI components.
 * Alpine.js is used for client-side UI state management, while HTMX handles
 * server interactions and content updates.
 *
 * WHEN TO USE ALPINE vs HTMX:
 *
 * Use Alpine.js for:
 * - UI state (open/close dropdowns, modals, toggles)
 * - Active tab/selection tracking
 * - Client-side form validation before submission
 * - Animations and transitions
 * - Keyboard navigation handling
 * - Showing/hiding elements based on local state
 *
 * Use HTMX for:
 * - Fetching data from server
 * - Submitting forms
 * - Updating page content
 * - Server-side validation
 * - Navigation and routing
 *
 * HTMX + ALPINE INTEGRATION:
 * - Use x-init to reinitialize Alpine components after HTMX swaps
 * - HTMX can trigger Alpine methods via events
 * - Alpine can control when HTMX requests are sent
 */

/**
 * DROPDOWN PATTERN
 *
 * Features:
 * - Toggle open/close state
 * - Click outside to close
 * - Keyboard navigation (Escape to close, Arrow keys for items)
 * - Accessibility (ARIA attributes)
 *
 * Usage in Templ:
 * ```html
 * <div x-data="dropdown()">
 *   <button @click="toggle"
 *           @keydown.escape="close"
 *           :aria-expanded="open">
 *     Select Option
 *   </button>
 *
 *   <div x-show="open"
 *        x-cloak
 *        @click.away="close"
 *        role="menu">
 *     <a href="#" @click="selectItem('option1')" role="menuitem">Option 1</a>
 *     <a href="#" @click="selectItem('option2')" role="menuitem">Option 2</a>
 *   </div>
 * </div>
 * ```
 *
 * With HTMX (load options from server):
 * ```html
 * <div x-data="dropdown()" x-init="$watch('open', value => {
 *   if (value && !loaded) {
 *     htmx.ajax('GET', '/api/options', {target: '#dropdown-content'});
 *     loaded = true;
 *   }
 * })">
 *   <button @click="toggle">Select</button>
 *   <div x-show="open" @click.away="close" id="dropdown-content">
 *     <!-- HTMX will populate this -->
 *   </div>
 * </div>
 * ```
 */
function dropdown(initialOpen = false) {
    return {
        open: initialOpen,
        loaded: false,
        selectedValue: null,
        root: null,
        trigger: null,

        initialize(root) {
            this.root = root;
            this.trigger = root.querySelector('.dropdown-trigger button');
            if (this.trigger) this.trigger.setAttribute('aria-haspopup', 'menu');
            this.syncTrigger();
        },

        syncTrigger() {
            if (this.trigger) this.trigger.setAttribute('aria-expanded', String(this.open));
        },

        menuItems() {
            if (!this.root) return [];
            return Array.from(this.root.querySelectorAll('[role^="menuitem"]:not([aria-disabled="true"])'));
        },

        focusItem(index) {
            const items = this.menuItems();
            if (items.length === 0) return;
            items[(index + items.length) % items.length].focus();
        },

        openAndFocus(index) {
            this.open = true;
            this.$nextTick(() => this.focusItem(index));
        },

        toggle() {
            this.open = !this.open;
        },

        close(returnFocus = false) {
            if (returnFocus) this.trigger?.focus();
            this.open = false;
        },

        selectItem(value) {
            this.selectedValue = value;
            this.close();
            // Optionally dispatch event for HTMX to listen to
            this.$dispatch('dropdown-selected', { value });
        },

        // Keyboard navigation helper
        handleKeydown(event) {
            if (event.key === 'Escape') {
                event.preventDefault();
                this.close(true);
                return;
            }

            const items = this.menuItems();
            const currentIndex = items.indexOf(event.target);
            if (currentIndex === -1) {
                if (event.key === 'ArrowDown') {
                    event.preventDefault();
                    this.openAndFocus(0);
                } else if (event.key === 'ArrowUp') {
                    event.preventDefault();
                    this.openAndFocus(-1);
                }
                return;
            }

            if (event.key === 'ArrowDown') {
                event.preventDefault();
                this.focusItem(currentIndex + 1);
            } else if (event.key === 'ArrowUp') {
                event.preventDefault();
                this.focusItem(currentIndex - 1);
            } else if (event.key === 'Home') {
                event.preventDefault();
                this.focusItem(0);
            } else if (event.key === 'End') {
                event.preventDefault();
                this.focusItem(-1);
            } else if (event.key === 'Tab') {
                this.close();
            }
        }
    };
}

/**
 * MODAL PATTERN
 *
 * Features:
 * - Open/close state management
 * - Escape key to close
 * - Focus trap concept (keep focus within modal)
 * - Prevent body scroll when open
 * - Backdrop click to close
 *
 * Usage in Templ:
 * ```html
 * <div x-data="modal()">
 *   <button @click="open">Open Modal</button>
 *
 *   <div x-show="isOpen"
 *        x-cloak
 *        @keydown.escape.window="close"
 *        class="fixed inset-0 z-50"
 *        x-transition>
 *     <!-- Backdrop -->
 *     <div @click="close" class="fixed inset-0 bg-black/50"></div>
 *
 *     <!-- Modal content -->
 *     <div class="relative bg-white rounded-lg p-6"
 *          @click.stop
 *          x-trap="isOpen">
 *       <button @click="close" aria-label="Close">X</button>
 *       <h2>Modal Title</h2>
 *       <div>Modal content here</div>
 *     </div>
 *   </div>
 * </div>
 * ```
 *
 * With HTMX (load modal content from server):
 * ```html
 * <div x-data="modal()">
 *   <button hx-get="/modal-content"
 *           hx-target="#modal-body"
 *           @click="open">Load Modal</button>
 *
 *   <div x-show="isOpen" @keydown.escape.window="close">
 *     <div @click="close" class="backdrop"></div>
 *     <div id="modal-body" @click.stop>
 *       <!-- HTMX loads content here -->
 *     </div>
 *   </div>
 * </div>
 * ```
 */
function modal(initialOpen = false) {
    return {
        isOpen: initialOpen,

        open() {
            this.isOpen = true;
            // Prevent body scroll
            document.body.style.overflow = 'hidden';
            // Optionally set focus to first focusable element
            this.$nextTick(() => {
                const firstInput = this.$root.querySelector('input, button, textarea, select');
                if (firstInput) firstInput.focus();
            });
        },

        close() {
            this.isOpen = false;
            // Restore body scroll
            document.body.style.overflow = '';
        },

        trapFocus(event) {
            trapModalFocus(this.$root, event);
        },

        // Call this when modal content changes (e.g., after HTMX swap)
        reinit() {
            if (this.isOpen) {
                this.$nextTick(() => {
                    const firstInput = this.$root.querySelector('input, button, textarea, select');
                    if (firstInput) firstInput.focus();
                });
            }
        }
    };
}

/**
 * TABS PATTERN
 *
 * Features:
 * - Track active tab state
 * - Switch between tabs
 * - Keyboard navigation (Arrow keys)
 * - HTMX integration for lazy-loading tab content
 * - URL hash sync (optional)
 *
 * Usage in Templ (Static tabs):
 * ```html
 * <div x-data="tabs(['overview', 'details', 'settings'])">
 *   <div role="tablist">
 *     <button @click="setActive('overview')"
 *             :class="{ 'active': activeTab === 'overview' }"
 *             role="tab"
 *             :aria-selected="activeTab === 'overview'">
 *       Overview
 *     </button>
 *     <button @click="setActive('details')"
 *             :class="{ 'active': activeTab === 'details' }"
 *             role="tab">
 *       Details
 *     </button>
 *     <button @click="setActive('settings')"
 *             :class="{ 'active': activeTab === 'settings' }"
 *             role="tab">
 *       Settings
 *     </button>
 *   </div>
 *
 *   <div role="tabpanel" x-show="activeTab === 'overview'">
 *     Overview content
 *   </div>
 *   <div role="tabpanel" x-show="activeTab === 'details'">
 *     Details content
 *   </div>
 *   <div role="tabpanel" x-show="activeTab === 'settings'">
 *     Settings content
 *   </div>
 * </div>
 * ```
 *
 * With HTMX (Lazy-load tab content):
 * ```html
 * <div x-data="tabs(['overview', 'details', 'settings'], { lazyLoad: true })">
 *   <div role="tablist">
 *     <button @click="loadTab('overview', '/tabs/overview')"
 *             :class="{ 'active': activeTab === 'overview' }">
 *       Overview
 *     </button>
 *     <button @click="loadTab('details', '/tabs/details')"
 *             :class="{ 'active': activeTab === 'details' }">
 *       Details
 *     </button>
 *   </div>
 *
 *   <div id="tab-content" role="tabpanel">
 *     <!-- HTMX loads content here -->
 *   </div>
 * </div>
 * ```
 */
function tabs(tabList = [], options = {}) {
    const defaults = {
        defaultTab: tabList[0] || null,
        lazyLoad: false,
        syncWithHash: false,
        contentTarget: '#tab-content'
    };

    const config = { ...defaults, ...options };

    return {
        activeTab: config.defaultTab,
        loadedTabs: new Set([config.defaultTab]),
        tabList: tabList,

        init() {
            // Sync with URL hash if enabled
            if (config.syncWithHash && window.location.hash) {
                const hashTab = window.location.hash.substring(1);
                if (this.tabList.includes(hashTab)) {
                    this.activeTab = hashTab;
                }
            }

            // Listen for hash changes
            if (config.syncWithHash) {
                window.addEventListener('hashchange', () => {
                    const hashTab = window.location.hash.substring(1);
                    if (this.tabList.includes(hashTab)) {
                        this.setActive(hashTab);
                    }
                });
            }
        },

        setActive(tab) {
            if (!this.tabList.includes(tab)) return;

            this.activeTab = tab;
            this.loadedTabs.add(tab);

            // Update URL hash if enabled
            if (config.syncWithHash) {
                window.location.hash = tab;
            }

            // Dispatch event for external listeners
            this.$dispatch('tab-changed', { tab });
        },

        // For HTMX integration: load tab content from server
        loadTab(tab, url) {
            this.setActive(tab);

            // Only fetch if lazy loading and not already loaded
            if (config.lazyLoad && !this.loadedTabs.has(tab)) {
                htmx.ajax('GET', url, {
                    target: config.contentTarget,
                    swap: 'innerHTML'
                });
                this.loadedTabs.add(tab);
            }
        },

        isActive(tab) {
            return this.activeTab === tab;
        }
    };
}

function enhanceFileTree(root = document) {
    root.querySelectorAll('.file-tree-node > [hx-get*="/files/list"], [data-file-name]').forEach(row => {
        row.setAttribute('role', 'button');
        row.setAttribute('tabindex', '0');
        if (row.closest('.file-tree-node') && !row.hasAttribute('data-file-name')) {
            row.setAttribute('aria-expanded', 'false');
            if (!row.dataset.expandedListener) {
                row.dataset.expandedListener = 'true';
                row.addEventListener('click', () => {
                    row.setAttribute('aria-expanded', String(row.getAttribute('aria-expanded') !== 'true'));
                });
            }
        }
    });
}

document.addEventListener('DOMContentLoaded', () => enhanceFileTree());
// Enhance after settle, once htmx has attached its handlers to the new rows, so a
// row is never announced as a button before it can load its contents. The event
// fires on the swapped-in content: after an outerHTML swap detail.target is the
// element that was replaced and is no longer in the document.
document.addEventListener('htmx:afterSettle', event => enhanceFileTree(event.target));
document.addEventListener('keydown', event => {
    const fileRow = event.target instanceof Element ? event.target.closest('[data-file-name], .file-tree-node > [role="button"]') : null;
    if (fileRow && (event.key === 'Enter' || event.key === ' ')) {
        event.preventDefault();
        fileRow.click();
        return;
    }
    if (!['ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp'].includes(event.key)) return;
    const tab = event.target instanceof Element ? event.target.closest('[role="tab"]') : null;
    const tabList = tab?.closest('[role="tablist"]');
    if (!tab || !tabList) return;
    const tabButtons = Array.from(tabList.querySelectorAll('[role="tab"]'));
    const currentIndex = tabButtons.indexOf(tab);
    const offset = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : -1;
    const nextTab = tabButtons[(currentIndex + offset + tabButtons.length) % tabButtons.length];
    event.preventDefault();
    nextTab.click();
    nextTab.focus();
});

/**
 * TOGGLE PATTERN
 *
 * Simple boolean toggle for switches, checkboxes, show/hide elements.
 *
 * Usage:
 * ```html
 * <div x-data="toggle(false)">
 *   <button @click="toggleState" :aria-pressed="state">
 *     <span x-show="state">ON</span>
 *     <span x-show="!state">OFF</span>
 *   </button>
 * </div>
 * ```
 */
function toggle(initialState = false) {
    return {
        state: initialState,

        toggleState() {
            this.state = !this.state;
            this.$dispatch('toggle-changed', { state: this.state });
        },

        setState(value) {
            this.state = Boolean(value);
        }
    };
}

/**
 * ACCORDION PATTERN
 *
 * For expandable/collapsible sections.
 *
 * Usage:
 * ```html
 * <div x-data="accordion(['section1', 'section2', 'section3'], { multiple: false })">
 *   <div>
 *     <button @click="toggleSection('section1')"
 *             :aria-expanded="isExpanded('section1')">
 *       Section 1
 *     </button>
 *     <div x-show="isExpanded('section1')" x-collapse>
 *       Section 1 content
 *     </div>
 *   </div>
 *
 *   <div>
 *     <button @click="toggleSection('section2')">Section 2</button>
 *     <div x-show="isExpanded('section2')" x-collapse>
 *       Section 2 content
 *     </div>
 *   </div>
 * </div>
 * ```
 */
function accordion(sections = [], options = {}) {
    const defaults = {
        multiple: false,  // Allow multiple sections open at once
        defaultOpen: []   // Array of initially open sections
    };

    const config = { ...defaults, ...options };

    return {
        expanded: new Set(config.defaultOpen),

        toggleSection(section) {
            if (this.expanded.has(section)) {
                this.expanded.delete(section);
            } else {
                if (!config.multiple) {
                    this.expanded.clear();
                }
                this.expanded.add(section);
            }

            // Force reactivity
            this.expanded = new Set(this.expanded);
        },

        isExpanded(section) {
            return this.expanded.has(section);
        },

        expandAll() {
            if (config.multiple) {
                this.expanded = new Set(sections);
            }
        },

        collapseAll() {
            this.expanded = new Set();
        }
    };
}

/**
 * FORM VALIDATION PATTERN
 *
 * Client-side validation before HTMX submission.
 *
 * Usage:
 * ```html
 * <form x-data="formValidation()" @submit="validateAndSubmit">
 *   <input type="text"
 *          x-model="fields.username"
 *          @blur="validateField('username', required)"
 *          :class="{ 'error': errors.username }">
 *   <span x-show="errors.username" x-text="errors.username"></span>
 *
 *   <button type="submit" :disabled="!isValid">Submit</button>
 * </form>
 * ```
 *
 * Then add HTMX attributes to the form:
 * hx-post="/submit" hx-target="#result"
 */
function formValidation() {
    return {
        fields: {},
        errors: {},
        isValid: true,

        validateField(fieldName, validator) {
            const value = this.fields[fieldName];
            const error = validator(value);

            if (error) {
                this.errors[fieldName] = error;
            } else {
                delete this.errors[fieldName];
            }

            this.updateValidity();
            return !error;
        },

        validateAndSubmit(event) {
            // Validate all fields before allowing HTMX to submit
            const allValid = Object.keys(this.fields).every(field =>
                this.validateField(field, this.validators[field] || (() => null))
            );

            if (!allValid) {
                event.preventDefault();
                return false;
            }

            // HTMX will handle the actual submission
            return true;
        },

        updateValidity() {
            this.isValid = Object.keys(this.errors).length === 0;
        },

        reset() {
            this.fields = {};
            this.errors = {};
            this.isValid = true;
        }
    };
}

// Validator helper functions
const validators = {
    required: (value) => !value ? 'This field is required' : null,
    email: (value) => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value) ? 'Invalid email address' : null,
    minLength: (min) => (value) => value && value.length < min ? `Minimum length is ${min}` : null,
    maxLength: (max) => (value) => value && value.length > max ? `Maximum length is ${max}` : null,
    pattern: (regex, message) => (value) => !regex.test(value) ? message : null
};

/**
 * HTMX INTEGRATION HELPERS
 *
 * Listen to HTMX events and interact with Alpine components.
 */

// Reinitialize Alpine components after HTMX swaps
document.addEventListener('htmx:afterSwap', (event) => {
    // Alpine will automatically pick up x-data in the swapped content
    // But you can manually reinit specific components if needed
});

// Show loading state in Alpine during HTMX requests
document.addEventListener('htmx:beforeRequest', (event) => {
    // Set Alpine loading state if the component has one
    const alpineComponent = event.target.closest('[x-data]');
    if (alpineComponent && alpineComponent.__x) {
        const data = alpineComponent.__x.$data;
        if ('loading' in data) {
            data.loading = true;
        }
    }
});

document.addEventListener('htmx:afterRequest', (event) => {
    const alpineComponent = event.target.closest('[x-data]');
    if (alpineComponent && alpineComponent.__x) {
        const data = alpineComponent.__x.$data;
        if ('loading' in data) {
            data.loading = false;
        }
    }
});

/**
 * TOAST NOTIFICATION STORE
 *
 * Global Alpine.js store for managing toast notifications.
 *
 * Features:
 * - Add toasts with auto-dismiss
 * - Manual dismiss
 * - Progress bar animation
 * - Stacking with proper spacing
 * - HTMX integration via HX-Trigger
 *
 * Usage from Alpine components:
 * ```html
 * <button @click="$store.toasts.add({
 *   variant: 'success',
 *   title: 'Success',
 *   message: 'Operation completed',
 *   duration: 3000
 * })">Show Toast</button>
 * ```
 *
 * Usage from JavaScript:
 * ```js
 * window.toastStore.add({
 *   variant: 'error',
 *   title: 'Error',
 *   message: 'Something went wrong',
 *   duration: 5000
 * });
 * ```
 *
 * Usage from HTMX (server response header):
 * ```
 * HX-Trigger: {"showToast": {"variant": "info", "title": "Info", "message": "Data loaded", "duration": 3000}}
 * ```
 *
 * Variants: "info", "success", "warning", "error"
 * Duration: milliseconds (0 = manual dismiss only)
 */
document.addEventListener('alpine:init', () => {
    Alpine.store('toasts', {
        list: [],
        counter: 0,

        /**
         * Add a new toast notification
         * @param {Object} toast - Toast configuration
         * @param {string} toast.variant - Toast type: "info", "success", "warning", "error"
         * @param {string} toast.title - Toast title (optional)
         * @param {string} toast.message - Toast message (optional)
         * @param {number} toast.duration - Auto-dismiss duration in ms (0 = manual only)
         * @returns {number} Toast ID
         */
        add(toast) {
            toast = normalizeToast(toast);
            const id = ++this.counter;
            const duration = toast.duration || 0;

            const newToast = {
                id,
                variant: toast.variant || 'info',
                title: toast.title || '',
                message: toast.message || '',
                duration,
                remaining: duration,
                visible: true,
                timerId: null,
                intervalId: null
            };

            this.list.push(newToast);

            // Auto-dismiss if duration is set
            if (duration > 0) {
                this.startAutoDismiss(id, duration);
            }

            return id;
        },

        variantClasses(variant) {
            const variants = {
                success: 'bg-green-50 text-green-800',
                error: 'bg-red-50 text-red-800',
                warning: 'bg-yellow-50 text-yellow-800',
                info: 'bg-blue-50 text-blue-800'
            };
            return variants[variant] || variants.info;
        },

        closeButtonClasses(variant) {
            const variants = {
                success: 'text-green-700 hover:text-green-900 focus:ring-green-500',
                error: 'text-red-700 hover:text-red-900 focus:ring-red-500',
                warning: 'text-yellow-700 hover:text-yellow-900 focus:ring-yellow-500',
                info: 'text-blue-700 hover:text-blue-900 focus:ring-blue-500'
            };
            return variants[variant] || variants.info;
        },

        /**
         * Remove a toast by ID
         * @param {number} id - Toast ID
         */
        remove(id) {
            const index = this.list.findIndex(t => t.id === id);
            if (index === -1) return;

            const toast = this.list[index];

            // Clear timers
            if (toast.timerId) clearTimeout(toast.timerId);
            if (toast.intervalId) clearInterval(toast.intervalId);

            // Hide with animation, then remove from list
            toast.visible = false;

            // Remove from list after animation completes
            setTimeout(() => {
                const currentIndex = this.list.findIndex(t => t.id === id);
                if (currentIndex !== -1) {
                    this.list.splice(currentIndex, 1);
                }
            }, 300); // Match animation duration
        },

        /**
         * Start auto-dismiss timer for a toast
         * @param {number} id - Toast ID
         * @param {number} duration - Duration in ms
         */
        startAutoDismiss(id, duration) {
            const toast = this.list.find(t => t.id === id);
            if (!toast) return;

            // Update progress bar every 50ms
            const updateInterval = 50;
            toast.intervalId = setInterval(() => {
                toast.remaining = Math.max(0, toast.remaining - updateInterval);
            }, updateInterval);

            // Auto-dismiss after duration
            toast.timerId = setTimeout(() => {
                this.remove(id);
            }, duration);
        },

        /**
         * Remove all toasts
         */
        clear() {
            // Clear all timers
            this.list.forEach(toast => {
                if (toast.timerId) clearTimeout(toast.timerId);
                if (toast.intervalId) clearInterval(toast.intervalId);
            });
            this.list = [];
        }
    });
});

// Make toast store available globally for JavaScript access
if (typeof window !== 'undefined') {
    // Wait for Alpine to initialize
    document.addEventListener('alpine:init', () => {
        window.toastStore = Alpine.store('toasts');
    });
}

function normalizeToast(toast = {}) {
    return {
        ...toast,
        variant: toast.variant || toast.type || 'info'
    };
}

// HTMX integration: Listen for showToast events
document.addEventListener('htmx:afterRequest', (event) => {
    // Check if the response has a showToast trigger
    const xhr = event.detail.xhr;
    const triggerHeader = xhr.getResponseHeader('HX-Trigger');

    if (!triggerHeader) return;

    try {
        const triggers = JSON.parse(triggerHeader);

        // Handle showToast trigger
        if (triggers.showToast) {
            // Dispatch custom event that ToastContainer listens to
            window.dispatchEvent(new CustomEvent('show-toast', {
                detail: triggers.showToast
            }));
        }
    } catch (e) {
        // Trigger header might be a simple string, not JSON
        // In that case, we ignore it for toast purposes
    }
});

/**
 * LOG VIEWER PATTERN
 *
 * Real-time log streaming via SSE with auto-scroll, pause/resume, and download.
 *
 * Features:
 * - SSE connection with auto-reconnect
 * - Auto-scroll to bottom (can be paused)
 * - Line buffering when paused
 * - Download logs as text file
 * - Clear logs
 * - Timestamp toggle
 * - Connection state indicator
 *
 * Usage in Templ:
 * ```html
 * <div x-data="logViewer('alloc-123', 'nginx', 'stdout')"
 *      x-init="connect()"
 *      x-on:beforeunload.window="disconnect()">
 *   <div x-ref="logContainer" @scroll="handleScroll()" class="overflow-auto h-96">
 *     <template x-for="(line, index) in logs" :key="index">
 *       <div x-text="line.message"></div>
 *     </template>
 *   </div>
 * </div>
 * ```
 */
// A trailing newline adds no visible row; an empty message still renders one.
function countDisplayedLines(message) {
    const parts = String(message).split(/\r?\n/);
    if (parts.length > 1 && parts[parts.length - 1] === '') parts.pop();
    return parts.length;
}

function logViewer(allocId, initialTask, initialLogType) {
    const wrapPreferenceKey = 'wanderShouldWrapCode';

    return {
        // Configuration
        allocId: allocId,
        selectedTask: initialTask || '',
        logType: initialLogType || 'stdout',
        maxLines: 10000,
        tailBytes: 50000,

        // State
        logs: [],
        // Displayed lines across logs[]; entries are stream frames holding many lines.
        lineTotal: 0,
        bufferedLogs: [],
        sseClient: null,
        connectionState: 'disconnected', // disconnected, connecting, connected, error
        connectionError: '',
        isPaused: false,
        isAtBottom: true,
        showTimestamps: false,
        wrapLines: false,
        viewMode: 'live',
        lastUpdate: null,
        ansiParser: null,

        // Computed
        get bufferedCount() {
            return this.bufferedLogs.length;
        },

        init() {
            if (typeof AnsiParser !== 'undefined') this.ansiParser = new AnsiParser();
            try {
                this.wrapLines = window.localStorage.getItem(wrapPreferenceKey) === 'true';
            } catch (_) {
                this.wrapLines = false;
            }
        },

        // Build SSE URL
        buildUrl() {
            const params = new URLSearchParams({
                task: this.selectedTask,
                type: this.logType,
                follow: this.viewMode === 'live' ? 'true' : 'false',
                origin: this.viewMode === 'head' ? 'start' : 'end',
                offset: this.viewMode === 'tail' ? String(this.tailBytes) : '0',
            });
            return window.wanderScopeURL(`/ui/allocations/${this.allocId}/logs/stream?${params.toString()}`);
        },

        // Connect to SSE stream
        connect() {
            this.disconnect();
            this.connectionState = 'connecting';
            this.connectionError = '';

            const url = this.buildUrl();

            if (typeof SSEClient !== 'undefined') {
                // Use SSEClient class if available
                this.sseClient = new SSEClient(url, {
                    debug: false,
                    maxRetries: 10,
                    onConnect: () => {
                        this.connectionState = 'connected';
                        this.connectionError = '';
                    },
                    onDisconnect: () => {
                        if (this.connectionState === 'connected') {
                            this.connectionState = 'error';
                        }
                    },
                    onError: () => {
                        this.connectionState = 'error';
                    },
                    onMaxRetries: () => {
                        this.connectionState = 'disconnected';
                    }
                });

                // Listen for log events
                this.sseClient.on('log', (data) => {
                    this.handleLogLine(data);
                });

                // Listen for error events
                this.sseClient.on('error', (data) => {
                    this.handleStreamError(data);
                });

                this.sseClient.on('complete', () => {
                    this.finishSnapshot();
                });

                this.sseClient.on('restart', () => {
                    this.restartLiveStream();
                });

                // Listen for manual reconnection requests
                this._reconnectHandler = () => {
                    if (this.connectionState === 'disconnected' || this.connectionState === 'error') {
                        this.connect();
                    }
                };
                window.addEventListener('connection:reconnect-requested', this._reconnectHandler);

                this.sseClient.connect();
            } else {
                // Fallback to raw EventSource
                this.sseClient = new EventSource(url);

                this.sseClient.onopen = () => {
                    this.connectionState = 'connected';
                };

                this.sseClient.onerror = () => {
                    this.connectionState = 'error';
                };

                this.sseClient.addEventListener('log', (event) => {
                    try {
                        const data = JSON.parse(event.data);
                        this.handleLogLine(data);
                    } catch (e) {
                        this.handleLogLine({ message: event.data });
                    }
                });

                this.sseClient.addEventListener('complete', () => {
                    this.finishSnapshot();
                });

                this.sseClient.addEventListener('restart', () => {
                    this.restartLiveStream();
                });

                this.sseClient.addEventListener('error', (event) => {
                    if (!event.data) return;
                    try {
                        this.handleStreamError(JSON.parse(event.data));
                    } catch (_) {
                        this.handleStreamError({ message: event.data });
                    }
                });
            }
        },

        finishSnapshot() {
            this.disconnect();
            this.connectionState = 'complete';
        },

        restartLiveStream() {
            if (this.viewMode !== 'live') return;
            this.connectionError = '';
            this.connect();
        },

        handleStreamError(data = {}) {
            this.connectionError = data.message || 'The log stream stopped unexpectedly.';
            if (this.sseClient) {
                if (this.sseClient.disconnect) this.sseClient.disconnect();
                else if (this.sseClient.close) this.sseClient.close();
            }
            this.connectionState = 'error';
        },

        // Disconnect from SSE stream
        disconnect() {
            if (this.sseClient) {
                if (this.sseClient.disconnect) {
                    this.sseClient.disconnect();
                } else if (this.sseClient.close) {
                    this.sseClient.close();
                }
                this.sseClient = null;
            }

            // Remove reconnection listener
            if (this._reconnectHandler) {
                window.removeEventListener('connection:reconnect-requested', this._reconnectHandler);
                this._reconnectHandler = null;
            }

            this.connectionState = 'disconnected';
        },

        get lineCount() {
            return this.lineTotal;
        },

        // Handle incoming log line
        handleLogLine(data) {
            const rawMessage = String(data.message || data);
            const displayMessage = typeof AnsiParser !== 'undefined'
                ? AnsiParser.strip(rawMessage)
                : rawMessage;
            const segments = this.ansiParser
                ? this.ansiParser.parseSegments(rawMessage)
                : [{ text: rawMessage, className: '' }];

            const line = {
                timestamp: data.timestamp || this.formatTimestamp(new Date()),
                message: displayMessage,
                segments,
                rawMessage: rawMessage, // Keep raw for downloading
                lineCount: countDisplayedLines(displayMessage),
                level: data.level || null
            };

            this.lastUpdate = new Date();

            if (this.isPaused) {
                this.bufferedLogs.push(line);
            } else {
                this.appendLine(line);
            }
        },

        // Append line to logs
        appendLine(line) {
            this.logs.push(line);
            this.lineTotal += line.lineCount || 0;

            // Trim old logs if exceeding max
            if (this.logs.length > this.maxLines) {
                const removed = this.logs.splice(0, this.logs.length - this.maxLines);
                this.lineTotal -= removed.reduce((sum, entry) => sum + (entry.lineCount || 0), 0);
            }

            // Auto-scroll if at bottom
            if (this.isAtBottom) {
                this.$nextTick(() => {
                    this.scrollToBottom();
                });
            }
        },

        // Switch task
        switchTask() {
            this.clearLogs();
            this.connect();
        },

        // Set log type (stdout/stderr)
        setLogType(type) {
            if (this.logType !== type) {
                this.logType = type;
                this.clearLogs();
                this.connect();
            }
        },

        setViewMode(mode) {
            if (!['head', 'live', 'tail'].includes(mode)) return;
            if (this.viewMode === mode && mode === 'live') return;
            this.viewMode = mode;
            this.clearLogs();
            this.connect();
        },

        toggleWrap() {
            this.wrapLines = !this.wrapLines;
            try {
                window.localStorage.setItem(wrapPreferenceKey, String(this.wrapLines));
            } catch (_) {
                // The toggle remains useful when storage is unavailable.
            }
        },

        // Toggle pause state
        togglePause() {
            this.isPaused = !this.isPaused;

            if (!this.isPaused) {
                // Flush buffered logs
                this.bufferedLogs.forEach(line => this.appendLine(line));
                this.bufferedLogs = [];
            }
        },

        // Clear all logs
        clearLogs() {
            this.logs = [];
            this.lineTotal = 0;
            this.bufferedLogs = [];
        },

        // Handle scroll events
        handleScroll() {
            const container = this.$refs.logContainer;
            if (!container) return;

            const threshold = 50; // pixels from bottom
            const atBottom = container.scrollHeight - container.scrollTop - container.clientHeight < threshold;

            this.isAtBottom = atBottom;

            // Auto-resume when user scrolls to bottom
            if (atBottom && this.isPaused && this.bufferedLogs.length > 0) {
                this.togglePause();
            }
        },

        // Scroll to bottom
        scrollToBottom() {
            const container = this.$refs.logContainer;
            if (container) {
                container.scrollTop = container.scrollHeight;
                this.isAtBottom = true;
            }
        },

        // Download logs as text file
        downloadLogs() {
            const lines = this.logs.map(line => {
                const plainMessage = typeof AnsiParser !== 'undefined'
                    ? AnsiParser.strip(line.rawMessage)
                    : line.rawMessage;

                if (this.showTimestamps && line.timestamp) {
                    return `${line.timestamp} ${plainMessage}`;
                }
                return plainMessage;
            });

            const content = lines.join('\n');
            const blob = new Blob([content], { type: 'text/plain' });
            const url = URL.createObjectURL(blob);

            const a = document.createElement('a');
            a.href = url;
            a.download = `${this.allocId.substring(0, 8)}-${this.selectedTask}-${this.logType}.log`;
            document.body.appendChild(a);
            a.click();
            document.body.removeChild(a);
            URL.revokeObjectURL(url);
        },

        // Format timestamp for display
        formatTimestamp(date) {
            const pad = (n) => n.toString().padStart(2, '0');
            return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ` +
                   `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
        },

        // Format time for "last update" display
        formatTime(date) {
            if (!date) return '';
            const now = new Date();
            const diff = Math.floor((now - date) / 1000);

            if (diff < 5) return 'just now';
            if (diff < 60) return `${diff}s ago`;
            if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
            return date.toLocaleTimeString();
        }
    };
}

/**
 * AGENT MONITOR PATTERN
 *
 * Streams one client or server agent's logs through Wander's same-origin SSE proxy.
 * Output is text-only and bounded to the most recent 50 KB.
 */
function agentMonitor(targetType, targetId, initialLevel, region = '') {
    return {
        targetType,
        targetId,
        region,
        level: initialLevel || 'info',
        output: '',
        maxOutputLength: 50000,
        connectionState: 'disconnected',
        connectionError: '',
        isStreaming: false,
        stream: null,

        buildUrl() {
            const path = `/ui/${this.targetType}/${encodeURIComponent(this.targetId)}/monitor/stream`;
            const url = new URL(window.wanderScopeURL(`${path}?level=${encodeURIComponent(this.level)}`), window.location.origin);
            if (this.region) url.searchParams.set('region', this.region);
            return `${url.pathname}${url.search}`;
        },

        connect() {
            this.disconnect(false);
            this.connectionState = 'connecting';
            this.connectionError = '';
            this.isStreaming = true;

            const stream = new EventSource(this.buildUrl());
            this.stream = stream;
            stream.onopen = () => {
                this.connectionState = 'connected';
            };
            stream.addEventListener('log', (event) => {
                try {
                    const data = JSON.parse(event.data);
                    this.append(data.message || '');
                } catch (_) {
                    this.append(event.data || '');
                }
            });
            stream.addEventListener('error', (event) => {
                if (event.data) {
                    try {
                        const data = JSON.parse(event.data);
                        this.connectionError = data.message || 'The monitor stream stopped unexpectedly.';
                    } catch (_) {
                        this.connectionError = 'The monitor stream stopped unexpectedly.';
                    }
                } else {
                    this.connectionError = 'The monitor stream disconnected.';
                }
                this.connectionState = 'error';
                this.disconnect(false);
                this.connectionState = 'error';
            });
        },

        disconnect(markPaused = true) {
            if (this.stream) {
                this.stream.close();
                this.stream = null;
            }
            this.isStreaming = false;
            if (markPaused) this.connectionState = 'paused';
        },

        toggle() {
            if (this.isStreaming) {
                this.disconnect(true);
            } else {
                this.connect();
            }
        },

        changeLevel() {
            if (this.output) {
                this.append(`\n...changing log level to ${this.level}...\n\n`);
            }
            const url = new URL(window.location.href);
            url.searchParams.set('level', this.level);
            window.history.replaceState({}, '', url);
            this.connect();
        },

        append(chunk) {
            this.output += String(chunk);
            if (this.output.length > this.maxOutputLength) {
                this.output = this.output.slice(-this.maxOutputLength);
            }
            this.$nextTick(() => {
                if (this.$refs.output) {
                    this.$refs.output.scrollTop = this.$refs.output.scrollHeight;
                }
            });
        }
    };
}

function copyText(value) {
    return {
        copied: false,
        async copy() {
            if (await writeClipboardText(value)) {
                this.copied = true;
                window.setTimeout(() => { this.copied = false; }, 1500);
                return;
            }

            this.copied = false;
            reportCopyFailure();
        }
    };
}

async function writeClipboardText(value) {
    try {
        if (navigator.clipboard?.writeText) {
            await navigator.clipboard.writeText(value);
            return true;
        }
    } catch (_) {
        // Browser clipboard permissions vary; use the selection-based fallback.
    }
    return copyTextFallback(value);
}

function reportCopyFailure() {
    window.dispatchEvent(new CustomEvent('show-toast', { detail: { type: 'error', message: 'Failed to copy to clipboard' } }));
}

function copyTextFallback(value) {
    const textArea = document.createElement('textarea');
    textArea.value = value;
    textArea.setAttribute('readonly', '');
    textArea.style.position = 'fixed';
    textArea.style.opacity = '0';
    document.body.appendChild(textArea);
    textArea.select();

    try {
        return document.execCommand('copy');
    } catch (_) {
        return false;
    } finally {
        textArea.remove();
    }
}

/**
 * EXEC TERMINAL PATTERN
 *
 * Interactive terminal emulator using xterm.js for exec sessions.
 *
 * Features:
 * - xterm.js terminal emulator
 * - WebSocket connection for bidirectional I/O
 * - Auto-fit to container size
 * - Window resize handling
 * - Connection state management
 * - Disconnect on page unload
 *
 * Usage in Templ:
 * ```html
 * <div x-data="execTerminal('alloc-123', 'nginx', '/bin/sh')"
 *      x-init="init()"
 *      x-on:beforeunload.window="disconnect()">
 *   <div x-ref="terminal" class="workspace-surface"></div>
 *   <button @click="toggleConnection()">Connect/Disconnect</button>
 * </div>
 * ```
 *
 * Dependencies:
 * - xterm.js (loaded as /static/js/xterm.min.js)
 * - xterm-addon-fit (loaded as /static/js/xterm-addon-fit.min.js)
 */
function execTerminal(allocId, initialTask, initialCommand) {
    // The xterm objects live outside the component's reactive state. Read
    // through Alpine's proxy, xterm compares the proxies it is handed with the
    // raw objects it stored, so dispose() throws "Could not dispose an addon
    // that has not been loaded". A throw in destroy() aborts Alpine's mutation
    // handling, which leaves the next tab's content without Alpine.
    let terminal = null;
    let fitAddon = null;
    let inputDisposable = null;

    return {
        // Configuration
        allocId: allocId,
        selectedTask: initialTask || '',
        command: initialCommand || '/bin/sh',

        // State
        websocket: null,
        connectionState: 'disconnected', // disconnected, connecting, connected, complete, error
        resizeObserver: null,
        resizeTimeout: null, // For debouncing resize events
        lastSentDims: { cols: 0, rows: 0 }, // Track last sent dimensions to avoid duplicates
        lastExitCode: null,

        // Initialize xterm.js terminal
        init() {
            // Check if xterm.js is loaded
            if (typeof Terminal === 'undefined') {
                console.error('xterm.js not loaded. Make sure xterm.min.js is included.');
                return;
            }

            // Listen for manual reconnection requests
            this._reconnectHandler = () => {
                if (this.connectionState === 'disconnected' || this.connectionState === 'error') {
                    this.connect();
                }
            };
            window.addEventListener('connection:reconnect-requested', this._reconnectHandler);

            // Create terminal instance with dark theme
            terminal = new Terminal({
                cursorBlink: true,
                cursorStyle: 'block',
                fontSize: 14,
                fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace',
                theme: {
                    background: '#1e1e1e',
                    foreground: '#d4d4d4',
                    cursor: '#d4d4d4',
                    cursorAccent: '#1e1e1e',
                    black: '#000000',
                    red: '#cd3131',
                    green: '#0dbc79',
                    yellow: '#e5e510',
                    blue: '#2472c8',
                    magenta: '#bc3fbc',
                    cyan: '#11a8cd',
                    white: '#e5e5e5',
                    brightBlack: '#666666',
                    brightRed: '#f14c4c',
                    brightGreen: '#23d18b',
                    brightYellow: '#f5f543',
                    brightBlue: '#3b8eea',
                    brightMagenta: '#d670d6',
                    brightCyan: '#29b8db',
                    brightWhite: '#ffffff'
                },
                scrollback: 10000,
                allowProposedApi: true
            });

            // Load fit addon if available
            if (typeof FitAddon !== 'undefined') {
                fitAddon = new FitAddon.FitAddon();
                terminal.loadAddon(fitAddon);
            }

            // Open terminal in the container
            const container = this.$refs.terminal;
            if (container) {
                terminal.open(container);

                // Initial fit
                this.$nextTick(() => {
                    this.fit();
                });

                // Set up resize observer for auto-fit
                this.setupResizeObserver(container);
            }

            // Handle window resize
            this._resizeHandler = () => this.fit();
            window.addEventListener('resize', this._resizeHandler);

            // Register terminal input once for the component lifetime. Registering
            // inside connect() duplicates input after every reconnect.
            inputDisposable = terminal.onData(data => {
                if (this.websocket && this.websocket.readyState === WebSocket.OPEN) {
                    this.websocket.send(JSON.stringify({ type: 'input', data: data }));
                }
            });

            // Write welcome message
            terminal.writeln('\x1b[1;34m=== Wander Exec Terminal ===\x1b[0m');
            terminal.writeln('');
            terminal.writeln('Click \x1b[1;32mConnect\x1b[0m to start an exec session.');
            terminal.writeln('');
        },

        // Fit terminal to container
        fit() {
            if (fitAddon) {
                try {
                    fitAddon.fit();

                    // Debounce resize events to server to avoid flooding
                    if (this.connectionState === 'connected' && this.websocket) {
                        // Clear any pending resize
                        if (this.resizeTimeout) {
                            clearTimeout(this.resizeTimeout);
                        }

                        // Debounce: wait 100ms before sending resize
                        this.resizeTimeout = setTimeout(() => {
                            const dims = { cols: terminal.cols, rows: terminal.rows };
                            // Only send if dimensions actually changed
                            if (dims.cols !== this.lastSentDims.cols || dims.rows !== this.lastSentDims.rows) {
                                this.sendResize(dims);
                                this.lastSentDims = dims;
                            }
                        }, 100);
                    }
                } catch (e) {
                    console.warn('Failed to fit terminal:', e);
                }
            }
        },

        // Set up ResizeObserver for container
        setupResizeObserver(container) {
            if (typeof ResizeObserver !== 'undefined') {
                this.resizeObserver = new ResizeObserver(() => {
                    this.fit();
                });
                this.resizeObserver.observe(container);
            }
        },

        // Toggle connection state
        toggleConnection() {
            if (this.connectionState === 'connected') {
                this.disconnect();
            } else if (this.connectionState === 'disconnected' || this.connectionState === 'complete' || this.connectionState === 'error') {
                this.connect();
            }
        },

        connectionMessage() {
            if (this.connectionState === 'error') return 'Connection lost. Click Connect to reconnect.';
            if (this.connectionState === 'complete') return `Session ended (exit code: ${this.lastExitCode ?? 0}). Click Connect to start another session.`;
            return 'Click Connect to start an exec session';
        },

        // Build WebSocket URL for exec
        buildWebSocketUrl() {
            const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
            const host = window.location.host;
            const cmd = encodeURIComponent(this.command || '/bin/sh');
            return window.wanderScopeURL(`${protocol}//${host}/ui/allocations/${encodeURIComponent(this.allocId)}/exec/ws?task=${encodeURIComponent(this.selectedTask)}&command=${cmd}`);
        },

        // Connect to exec session via WebSocket
        connect() {
            if (this.connectionState === 'connecting' || this.connectionState === 'connected') {
                return;
            }

            this.connectionState = 'connecting';
            this.lastExitCode = null;
            terminal.clear();
            terminal.writeln('\x1b[33mConnecting to exec session...\x1b[0m');
            terminal.writeln(`\x1b[90mTask: ${this.selectedTask}\x1b[0m`);
            terminal.writeln(`\x1b[90mCommand: ${this.command || '/bin/sh'}\x1b[0m`);
            terminal.writeln('');

            try {
                const url = this.buildWebSocketUrl();
                const socket = new WebSocket(url);
                socket.wanderExpectedClosure = false;
                this.websocket = socket;

                socket.onopen = () => {
                    if (this.websocket !== socket) return;
                    this.connectionState = 'connected';
                    terminal.writeln('\x1b[32mConnected!\x1b[0m');
                    terminal.writeln('');

                    // Dispatch global WebSocket connection event
                    window.dispatchEvent(new CustomEvent('ws:connect', {
                        detail: { id: url, url: url }
                    }));

                    // Focus terminal
                    terminal.focus();

                    // Send initial resize with current dimensions
                    const initialDims = { cols: terminal.cols, rows: terminal.rows };
                    this.sendResize(initialDims);
                    this.lastSentDims = initialDims;
                };

                socket.onmessage = (event) => {
                    if (this.websocket !== socket) return;
                    // Handle incoming data from exec session
                    if (event.data instanceof Blob) {
                        // Binary data
                        event.data.text().then(text => {
                            terminal.write(text);
                        });
                    } else {
                        // Text data - could be JSON for control messages or raw output
                        try {
                            const msg = JSON.parse(event.data);
                            if (msg.type === 'output' && msg.data) {
                                terminal.write(msg.data);
                            } else if (msg.type === 'error') {
                                terminal.writeln(`\x1b[31mError: ${msg.message}\x1b[0m`);
                            } else if (msg.type === 'exit') {
                                const exitCode = Number.isInteger(msg.code) ? msg.code : 0;
                                terminal.writeln('');
                                terminal.writeln(`\x1b[33mSession ended (exit code: ${exitCode})\x1b[0m`);
                                this.lastExitCode = exitCode;
                                this.connectionState = 'complete';
                                socket.wanderExpectedClosure = true;
                                if (socket.readyState === WebSocket.OPEN) {
                                    socket.close();
                                }
                            }
                        } catch (e) {
                            // Not JSON, treat as raw terminal output
                            terminal.write(event.data);
                        }
                    }
                };

                socket.onerror = (error) => {
                    if (this.websocket !== socket || socket.wanderExpectedClosure) return;
                    console.error('WebSocket error:', error);
                    terminal.writeln('');
                    terminal.writeln('\x1b[31mConnection error occurred.\x1b[0m');
                    this.connectionState = 'error';

                    // Dispatch global WebSocket error event
                    window.dispatchEvent(new CustomEvent('ws:error', {
                        detail: { id: url, url: url, error: error }
                    }));
                };

                socket.onclose = (event) => {
                    if (this.websocket !== socket) return;
                    if (!socket.wanderExpectedClosure && (this.connectionState === 'connected' || this.connectionState === 'connecting')) {
                        terminal.writeln('');
                        terminal.writeln('\x1b[31mConnection lost.\x1b[0m');
                        this.connectionState = 'error';
                    }
                    this.websocket = null;

                    // Dispatch global WebSocket disconnect event
                    window.dispatchEvent(new CustomEvent('ws:disconnect', {
                        detail: { id: url, url: url }
                    }));
                };

            } catch (e) {
                console.error('Failed to connect:', e);
                terminal.writeln(`\x1b[31mFailed to connect: ${e.message}\x1b[0m`);
                this.connectionState = 'error';
            }
        },

        // Send resize message to server
        sendResize(dims) {
            if (this.websocket && this.websocket.readyState === WebSocket.OPEN) {
                this.websocket.send(JSON.stringify({
                    type: 'resize',
                    cols: dims.cols,
                    rows: dims.rows
                }));
            }
        },

        // Disconnect from exec session
        disconnect() {
            // Clear any pending resize timeout
            if (this.resizeTimeout) {
                clearTimeout(this.resizeTimeout);
                this.resizeTimeout = null;
            }

            this.connectionState = 'disconnected';
            if (this.websocket) {
                const socket = this.websocket;
                socket.wanderExpectedClosure = true;
                // Send close message if possible
                if (socket.readyState === WebSocket.OPEN) {
                    try {
                        socket.send(JSON.stringify({ type: 'close' }));
                    } catch (e) {
                        // Ignore send errors during close
                    }
                }
                socket.close();
                this.websocket = null;
                window.dispatchEvent(new CustomEvent('ws:disconnect', {
                    detail: { id: socket.url, url: socket.url }
                }));
            }
            this.lastSentDims = { cols: 0, rows: 0 };
            this.lastExitCode = null;
        },

        // Cleanup on destroy
        destroy() {
            this.disconnect();

            // Remove reconnection listener
            if (this._reconnectHandler) {
                window.removeEventListener('connection:reconnect-requested', this._reconnectHandler);
                this._reconnectHandler = null;
            }

            if (this._resizeHandler) {
                window.removeEventListener('resize', this._resizeHandler);
                this._resizeHandler = null;
            }

            if (inputDisposable) {
                inputDisposable.dispose();
                inputDisposable = null;
            }

            if (this.resizeObserver) {
                this.resizeObserver.disconnect();
                this.resizeObserver = null;
            }

            if (terminal) {
                terminal.dispose();
                terminal = null;
            }
        }
    };
}

/**
 * EVALUATIONS PANEL PATTERN
 *
 * Slide-out panel from right side for displaying recent evaluations.
 *
 * Features:
 * - Open/close state management
 * - Escape key to close
 * - Click backdrop to close
 * - Smooth slide animations from right
 * - HTMX auto-refresh integration
 *
 * Usage in Templ:
 * ```html
 * <div x-data="evaluationsPanel()"
 *      @toggle-evaluations.window="toggle()">
 *   @EvaluationsPanel(EvaluationsPanelProps{ID: "evaluations"})
 * </div>
 * ```
 */
function evaluationsPanel(initialOpen = false) {
    return {
        isOpen: initialOpen,

        open() {
            this.isOpen = true;
            // Prevent body scroll
            document.body.style.overflow = 'hidden';
        },

        close() {
            this.isOpen = false;
            // Restore body scroll
            document.body.style.overflow = '';
        },

        toggle() {
            if (this.isOpen) {
                this.close();
            } else {
                this.open();
            }
        }
    };
}

/**
 * CONNECTION STATUS PATTERN
 *
 * Global connection health monitor for SSE and WebSocket connections.
 *
 * Features:
 * - Monitors global connection state
 * - Visual indicator with color-coded status
 * - Automatic reconnection detection
 * - Connection health checks
 * - Status text and tooltips
 *
 * Usage in Templ:
 * ```html
 * <div x-data="connectionStatus()" x-init="init()">
 *   <div :class="state === 'connected' ? 'bg-green-500' : 'bg-red-500'"></div>
 *   <span x-text="statusText"></span>
 * </div>
 * ```
 *
 * States:
 * - "connected": All monitored connections are healthy
 * - "disconnected": No active connections
 * - "connecting": Attempting to establish connection
 * - "reconnecting": Attempting to reconnect after disconnect
 * - "error": Connection errors detected
 */
function connectionStatus(options = {}) {
    const defaults = {
        checkInterval: 5000, // Check connection health every 5 seconds
        connectionTimeout: 30000, // Consider connection stale after 30 seconds
        enableHealthCheck: true,
        healthURL: '/v1/agent/self'
    };

    const config = { ...defaults, ...options };

    return {
        state: 'connecting', // connected, disconnected, connecting, reconnecting, error
        lastConnectedAt: null,
        lastHeartbeatAt: null,
        retryCount: 0,
        showTooltip: false,
        healthCheckInterval: null,
        connections: new Map(), // Track individual connections

        get statusText() {
            const stateTexts = {
                'connected': 'Connected',
                'disconnected': 'Disconnected',
                'connecting': 'Connecting...',
                'reconnecting': `Reconnecting... (${this.retryCount})`,
                'error': 'Connection Error'
            };
            return stateTexts[this.state] || 'Unknown';
        },

        init() {
            // Listen for SSE connection events
            this.setupSSEListeners();

            // Listen for WebSocket connection events
            this.setupWebSocketListeners();

            // Start health check if enabled
            if (config.enableHealthCheck) {
                this.startHealthCheck();
            }

            // Initial state check
            this.checkAPIHealth();
        },

        setupSSEListeners() {
            // Listen for SSE connect events from sse-client.js
            document.addEventListener('sse:connect', (event) => {
                this.handleConnectionEvent('connect', 'sse', event.detail);
            });

            document.addEventListener('sse:disconnect', (event) => {
                this.handleConnectionEvent('disconnect', 'sse', event.detail);
            });

            document.addEventListener('sse:error', (event) => {
                this.handleConnectionEvent('error', 'sse', event.detail);
            });

            // Listen for SSE heartbeats (if available)
            document.addEventListener('sse:heartbeat', (event) => {
                this.handleHeartbeat('sse', event.detail);
            });
        },

        setupWebSocketListeners() {
            // Listen for WebSocket events
            document.addEventListener('ws:connect', (event) => {
                this.handleConnectionEvent('connect', 'websocket', event.detail);
            });

            document.addEventListener('ws:disconnect', (event) => {
                this.handleConnectionEvent('disconnect', 'websocket', event.detail);
            });

            document.addEventListener('ws:error', (event) => {
                this.handleConnectionEvent('error', 'websocket', event.detail);
            });
        },

        handleConnectionEvent(eventType, connType, detail) {
            const connId = detail?.id || `${connType}-default`;

            if (eventType === 'connect') {
                this.connections.set(connId, {
                    type: connType,
                    state: 'connected',
                    connectedAt: new Date(),
                    lastHeartbeatAt: new Date()
                });
                this.lastConnectedAt = this.formatTime(new Date());
                this.retryCount = 0;
            } else if (eventType === 'disconnect') {
                const conn = this.connections.get(connId);
                if (conn) {
                    conn.state = 'disconnected';
                }
            } else if (eventType === 'error') {
                const conn = this.connections.get(connId);
                if (conn) {
                    conn.state = 'error';
                }
            }

            this.updateState();
        },

        handleHeartbeat(connType, detail) {
            const connId = detail?.id || `${connType}-default`;
            const conn = this.connections.get(connId);
            if (conn) {
                conn.lastHeartbeatAt = new Date();
                this.lastHeartbeatAt = new Date();
            }
        },

        updateState() {
            if (this.connections.size === 0) {
                this.state = 'disconnected';
                return;
            }

            const states = Array.from(this.connections.values()).map(c => c.state);

            // If any connection is connected, show connected
            if (states.includes('connected')) {
                this.state = 'connected';
            }
            // If any connection has an error, show error
            else if (states.includes('error')) {
                this.state = 'error';
            }
            // If all are disconnected, show disconnected
            else if (states.every(s => s === 'disconnected')) {
                this.state = 'disconnected';
            }
            // Otherwise, show connecting
            else {
                this.state = 'connecting';
            }
        },

        startHealthCheck() {
            this.healthCheckInterval = setInterval(() => {
                this.checkConnectionHealth();
            }, config.checkInterval);
        },

        async checkAPIHealth() {
            try {
                const response = await fetch(config.healthURL, {
                    credentials: 'same-origin',
                    headers: { Accept: 'application/json' }
                });
                this.connections.set('api-health', {
                    type: 'api',
                    state: response.ok ? 'connected' : 'error',
                    connectedAt: new Date(),
                    lastHeartbeatAt: new Date()
                });
                if (response.ok) {
                    this.lastConnectedAt = this.formatTime(new Date());
                }
            } catch (_) {
                this.connections.set('api-health', {
                    type: 'api',
                    state: 'disconnected',
                    connectedAt: null,
                    lastHeartbeatAt: new Date()
                });
            }
            this.updateState();
        },

        async checkConnectionHealth() {
            await this.checkAPIHealth();
            const now = new Date();
            let hasStaleConnection = false;

            for (const [connId, conn] of this.connections.entries()) {
                if (conn.state === 'connected') {
                    const timeSinceHeartbeat = now - conn.lastHeartbeatAt;

                    // If no heartbeat in connectionTimeout, mark as stale
                    if (timeSinceHeartbeat > config.connectionTimeout) {
                        conn.state = 'error';
                        hasStaleConnection = true;
                    }
                }
            }

            if (hasStaleConnection) {
                this.updateState();
            }
        },

        reconnect() {
            // Dispatch a custom event that connection consumers can listen to
            window.dispatchEvent(new CustomEvent('connection:reconnect-requested'));

            // Increment retry count
            this.retryCount++;
            this.state = 'reconnecting';

            // Reset connections to trigger reconnection
            this.connections.clear();
            this.checkAPIHealth();

            // Close tooltip after clicking reconnect
            this.showTooltip = false;
        },

        formatTime(date) {
            if (!date) return '';
            return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
        },

        destroy() {
            if (this.healthCheckInterval) {
                clearInterval(this.healthCheckInterval);
                this.healthCheckInterval = null;
            }
        }
    };
}

function fileExplorer() {
    return {
        previewOpen: false,
        previewFileName: '',
        previewDownloadUrl: '',
        expandedDirs: {},

        toggleDir(path) {
            this.expandedDirs[path] = !this.expandedDirs[path];
        },

        isDirExpanded(path) {
            return this.expandedDirs[path] === true;
        },

        openPreview(fileName, downloadUrl) {
            this.previewOpen = true;
            this.previewFileName = fileName;
            this.previewDownloadUrl = downloadUrl;
        },

        closePreview() {
            this.previewOpen = false;
            this.previewFileName = '';
            this.previewDownloadUrl = '';
        }
    };
}

function filePreviewStream() {
    return {
        streamURL: '',
        streamClient: null,
        decoder: null,
        content: '',
        maxContentLength: 50000,
        isStreaming: false,
        hasStreamed: false,
        streamError: '',

        init() {
            this.streamURL = this.$root.dataset.fileStreamUrl || '';
        },

        toggleStream() {
            if (this.isStreaming) {
                this.stopStream();
            } else {
                this.startStream();
            }
        },

        startStream() {
            if (!this.streamURL) return;
            this.stopStream();
            this.content = '';
            this.streamError = '';
            this.hasStreamed = true;
            this.isStreaming = true;
            this.decoder = new TextDecoder();
            const url = window.wanderScopeURL(this.streamURL);

            if (typeof SSEClient !== 'undefined') {
                this.streamClient = new SSEClient(url, {
                    maxRetries: 10,
                    onError: () => { this.streamError = 'The file stream was interrupted.'; },
                    onMaxRetries: () => { this.isStreaming = false; },
                });
                this.streamClient.on('file', data => this.appendEncodedChunk(data.data));
                this.streamClient.on('error', data => {
                    this.streamError = data.message || 'The file stream stopped unexpectedly.';
                    this.stopStream();
                });
                this.streamClient.connect();
                return;
            }

            this.streamClient = new EventSource(url);
            this.streamClient.addEventListener('file', event => {
                const data = JSON.parse(event.data);
                this.appendEncodedChunk(data.data);
            });
            this.streamClient.onerror = () => {
                this.streamError = 'The file stream was interrupted.';
            };
        },

        appendEncodedChunk(encoded) {
            if (!encoded || !this.decoder) return;
            const binary = window.atob(encoded);
            const bytes = Uint8Array.from(binary, character => character.charCodeAt(0));
            this.content += this.decoder.decode(bytes, { stream: true });
            if (this.content.length > this.maxContentLength) {
                this.content = this.content.slice(-this.maxContentLength);
            }
            this.$nextTick(() => {
                const output = this.$root.querySelector('[data-file-stream-output]');
                if (output) output.scrollTop = output.scrollHeight;
            });
        },

        stopStream() {
            if (this.streamClient) {
                if (this.streamClient.disconnect) this.streamClient.disconnect();
                else if (this.streamClient.close) this.streamClient.close();
            }
            this.streamClient = null;
            this.isStreaming = false;
        },

        destroy() {
            this.stopStream();
        },
    };
}

function variableItemsState() {
    return {
        items: [],
        nextId: 1,
        editorMode: 'list',
        jsonText: '{}',
        jsonError: '',
        copiedItemId: null,
        copiedJSON: false,
        dirty: false,

        addItem(markDirty = true) {
            this.items.push({ id: this.nextId++, key: '', value: '', revealed: false });
            if (markDirty) this.markDirty();
        },

        removeItem(index) {
            this.items.splice(index, 1);
            this.jsonError = '';
            this.markDirty();
        },

        itemsObject() {
            const result = {};
            for (const item of this.items) {
                const key = item.key.trim();
                if (!key) return { error: 'Item keys cannot be blank.' };
                if (Object.prototype.hasOwnProperty.call(result, key)) {
                    return { error: `Duplicate item key: ${key}` };
                }
                result[key] = item.value;
            }
            return { value: result };
        },

        syncJSONFromItems() {
            const state = this.itemsObject();
            if (state.error) {
                this.jsonError = state.error;
                return false;
            }
            this.jsonText = JSON.stringify(state.value, null, 2);
            this.jsonError = '';
            return true;
        },

        parseJSONItems() {
            let value;
            try {
                value = JSON.parse(this.jsonText);
            } catch (_error) {
                return { error: 'Enter a valid JSON object.' };
            }
            if (value === null || Array.isArray(value) || typeof value !== 'object') {
                return { error: 'Variable JSON must be an object.' };
            }
            for (const [key, itemValue] of Object.entries(value)) {
                if (!key.trim()) return { error: 'Item keys cannot be blank.' };
                if (typeof itemValue !== 'string') {
                    return { error: `Value for ${key} must be a string.` };
                }
            }
            return { value };
        },

        validateJSON() {
            const state = this.parseJSONItems();
            this.jsonError = state.error || '';
            return !state.error;
        },

        applyJSONItems() {
            const state = this.parseJSONItems();
            if (state.error) {
                this.jsonError = state.error;
                return false;
            }
            this.items = Object.entries(state.value).map(([key, value]) => ({
                id: this.nextId++, key, value, revealed: false
            }));
            this.jsonError = '';
            return true;
        },

        switchEditorMode(mode) {
            if (mode === this.editorMode) return;
            if (mode === 'json') {
                if (!this.syncJSONFromItems()) return;
                this.editorMode = mode;
                return;
            }
            if (mode === 'list' && this.applyJSONItems()) this.editorMode = mode;
        },

        prepareSubmit(event) {
            const valid = this.editorMode === 'json' ? this.validateJSON() : this.syncJSONFromItems();
            if (!valid) event.preventDefault();
            return valid;
        },

        toggleItemVisibility(item) {
            item.revealed = !item.revealed;
        },

        async copyItem(item) {
            if (!await writeClipboardText(item.value)) {
                reportCopyFailure();
                return;
            }
            this.copiedItemId = item.id;
            window.setTimeout(() => {
                if (this.copiedItemId === item.id) this.copiedItemId = null;
            }, 1500);
        },

        async copyItemsJSON() {
            const state = this.itemsObject();
            if (state.error) {
                this.jsonError = state.error;
                return;
            }
            if (!await writeClipboardText(JSON.stringify(state.value, null, 2))) {
                reportCopyFailure();
                return;
            }
            this.copiedJSON = true;
            window.setTimeout(() => { this.copiedJSON = false; }, 1500);
        },

        markDirty() {
            this.dirty = true;
        },

        clearDirty() {
            this.dirty = false;
        },

        warnUnsaved(event) {
            if (!this.dirty) return;
            event.preventDefault();
            event.returnValue = '';
        },

        guardNavigation(event) {
            const link = event.target.closest?.('a[href]');
            if (!this.dirty || !link) return;
            if (window.confirm('Discard unsaved variable changes?')) {
                this.clearDirty();
                return;
            }
            event.preventDefault();
            event.stopImmediatePropagation();
        },

        guardHTMXNavigation(event) {
            const verb = event.detail?.requestConfig?.verb?.toLowerCase();
            if (!this.dirty || verb !== 'get') return;
            if (window.confirm('Discard unsaved variable changes?')) {
                this.clearDirty();
                return;
            }
            event.preventDefault();
        },

        handleMutationResult(event) {
            if (!event.detail?.successful) return;
            if (this.editorMode === 'json' && !this.applyJSONItems()) return;
            if (Array.isArray(this.originalItems)) {
                this.originalItems = JSON.parse(JSON.stringify(this.items));
            }
            const modifyIndex = event.detail?.xhr?.getResponseHeader('X-Wander-Modify-Index');
            if (modifyIndex && this.$refs?.modifyIndex) this.$refs.modifyIndex.value = modifyIndex;
            this.clearDirty();
        }
    };
}

function variableCreator() {
    return {
        ...variableItemsState(),

        init() {
            this.addItem(false);
            this.syncJSONFromItems();
            this.clearDirty();
        }
    };
}

function variableEditor() {
    return {
        ...variableItemsState(),
        originalItems: [],
        deleteModal: false,

        init() {
            const initialItems = JSON.parse(this.$root.dataset.variableItems || '{}');
            this.originalItems = Object.entries(initialItems).map(([key, value]) => ({
                id: this.nextId++,
                key,
                value,
                revealed: false
            }));
            this.resetItems();
        },

        // Alpine's CSP build cannot run "clearDirty(); close" from an
        // attribute, so the delete dialog's Cancel button calls this.
        cancelDelete() {
            this.clearDirty();
            this.deleteModal = false;
        },

        resetItems() {
            this.items = JSON.parse(JSON.stringify(this.originalItems));
            this.syncJSONFromItems();
			this.clearDirty();
            const feedback = document.getElementById('save-feedback');
            if (feedback) feedback.replaceChildren();
        }
    };
}

function searchBar() {
    return {
        init() {
            this.updateControls();
            this.$refs.input.addEventListener('input', () => this.updateControls());
            this.$refs.input.addEventListener('focus', () => {
                this.$refs.hint.style.display = 'none';
            });
            this.$refs.input.addEventListener('blur', () => this.updateControls());

        },

        updateControls() {
            const hasValue = this.$refs.input.value.length > 0;
            this.$refs.clearButton.style.display = hasValue ? 'block' : 'none';
            this.$refs.hint.style.display = hasValue || document.activeElement === this.$refs.input ? 'none' : 'block';
        },

        clear() {
            this.$refs.input.value = '';
            this.$refs.input.focus();
            this.updateControls();
            this.triggerSearch();
        },

        handleKeydown(event) {
            if (event.key !== 'Escape') return;
            this.$refs.input.value = '';
            this.$refs.input.blur();
            this.updateControls();
            this.triggerSearch();
        },

        triggerSearch() {
            if (this.$refs.input.getAttribute('hx-get') && window.htmx) {
                window.htmx.trigger(this.$refs.input, 'keyup');
            }
        }
    };
}

function resourceUtilizationChart() {
    return {
        data: [],
        color: '#3b82f6',
        resourceType: 'resource',

        init() {
            this.data = JSON.parse(this.$root.dataset.chartPoints || '[]');
            this.color = this.$root.dataset.chartColor || this.color;
            this.resourceType = this.$root.dataset.resourceType || this.resourceType;
            this.draw();
        },

        draw() {
            const container = this.$root;
            const svg = container.querySelector('svg');
            if (!svg || this.data.length === 0) return;

            const width = container.clientWidth;
            const height = container.clientHeight;
            const margin = { top: 10, right: 10, bottom: 25, left: 35 };
            const innerWidth = width - margin.left - margin.right;
            const innerHeight = height - margin.top - margin.bottom;
            svg.replaceChildren();

            const g = document.createElementNS('http://www.w3.org/2000/svg', 'g');
            g.setAttribute('transform', `translate(${margin.left},${margin.top})`);
            svg.appendChild(g);

            const xMin = Math.min(...this.data.map(point => point.time));
            const xMax = Math.max(...this.data.map(point => point.time));
            const xRange = Math.max(xMax - xMin, 1);
            const xScale = time => ((time - xMin) / xRange) * innerWidth;
            const yScale = value => innerHeight - (value / 100) * innerHeight;

            const defs = document.createElementNS('http://www.w3.org/2000/svg', 'defs');
            const gradient = document.createElementNS('http://www.w3.org/2000/svg', 'linearGradient');
            gradient.id = `gradient-${this.resourceType}-${Math.random().toString(36).slice(2, 11)}`;
            gradient.setAttribute('x1', '0%');
            gradient.setAttribute('y1', '0%');
            gradient.setAttribute('x2', '0%');
            gradient.setAttribute('y2', '100%');

            const gradientStops = [
                { offset: '0%', opacity: '0.3' },
                { offset: '100%', opacity: '0.05' }
            ];
            gradientStops.forEach(({ offset, opacity }) => {
                const stop = document.createElementNS('http://www.w3.org/2000/svg', 'stop');
                stop.setAttribute('offset', offset);
                stop.setAttribute('stop-color', this.color);
                stop.setAttribute('stop-opacity', opacity);
                gradient.appendChild(stop);
            });
            defs.appendChild(gradient);
            svg.insertBefore(defs, svg.firstChild);

            for (let index = 0; index <= 4; index++) {
                const y = (index / 4) * innerHeight;
                const line = document.createElementNS('http://www.w3.org/2000/svg', 'line');
                line.setAttribute('x1', '0');
                line.setAttribute('y1', y);
                line.setAttribute('x2', innerWidth);
                line.setAttribute('y2', y);
                line.setAttribute('stroke', '#e5e7eb');
                line.setAttribute('stroke-width', '1');
                line.setAttribute('class', 'dark:stroke-neutral-700');
                g.appendChild(line);

                const label = createSVGTextLabel('-5', y + 4, 'end');
                label.textContent = `${100 - index * 25}%`;
                g.appendChild(label);
            }

            const firstPoint = this.data[0];
            const lastPoint = this.data[this.data.length - 1];
            const plottedPoints = this.data
                .map(point => `${xScale(point.time)} ${yScale(point.value)}`)
                .join(' L ');

            const area = document.createElementNS('http://www.w3.org/2000/svg', 'path');
            area.setAttribute('d', `M ${xScale(firstPoint.time)} ${innerHeight} L ${plottedPoints} L ${xScale(lastPoint.time)} ${innerHeight} Z`);
            area.setAttribute('fill', `url(#${gradient.id})`);
            g.appendChild(area);

            const line = document.createElementNS('http://www.w3.org/2000/svg', 'path');
            line.setAttribute('d', `M ${plottedPoints}`);
            line.setAttribute('fill', 'none');
            line.setAttribute('stroke', this.color);
            line.setAttribute('stroke-width', '2');
            g.appendChild(line);

            [xMin, xMin + xRange / 2, xMax].forEach(time => {
                const label = createSVGTextLabel(xScale(time), innerHeight + 18, 'middle');
                const date = new Date(time);
                label.textContent = `${date.getHours().toString().padStart(2, '0')}:${date.getMinutes().toString().padStart(2, '0')}`;
                g.appendChild(label);
            });
        }
    };
}

function createSVGTextLabel(x, y, anchor) {
    const label = document.createElementNS('http://www.w3.org/2000/svg', 'text');
    label.setAttribute('x', x);
    label.setAttribute('y', y);
    label.setAttribute('text-anchor', anchor);
    label.setAttribute('class', 'text-xs fill-neutral-500 dark:fill-neutral-400');
    return label;
}

/**
 * Lets htmx swap the answers a dynamic host volume write uses to carry its
 * message: 403, 404 and 422. htmx does not swap error statuses by default.
 * Only requests from elements marked data-hv-write are affected.
 */
function swapHostVolumeWriteErrors(event) {
    const detail = event.detail;
    // detail.elt is the swap target; the element that made the request is in
    // the request configuration.
    const requester = detail && detail.requestConfig && detail.requestConfig.elt;
    if (!requester || !requester.hasAttribute('data-hv-write')) return;
    if ([403, 404, 422].includes(detail.xhr.status)) {
        detail.shouldSwap = true;
        detail.isError = false;
    }
}

/**
 * Swaps error responses the server marked as page navigations. htmx does not
 * swap error statuses by default, so a navigation that ended on a not found,
 * forbidden or unavailable page would otherwise leave the old page in place.
 * Only the marker header opts in, so tab, table and polling errors still do
 * not swap.
 */
document.addEventListener('htmx:beforeSwap', event => {
    const xhr = event.detail && event.detail.xhr;
    if (xhr && xhr.getResponseHeader('X-Wander-Navigation-Error') === 'true') {
        event.detail.shouldSwap = true;
        event.detail.isError = false;
    }
});

function hostVolumeWrites() {
    return {
        swapWriteErrors(event) {
            swapHostVolumeWriteErrors(event);
        }
    };
}

function modalBridge(property, state = {}) {
    return {
        ...state,
        parentState: null,

        swapWriteErrors(event) {
            swapHostVolumeWriteErrors(event);
        },

        init() {
            this.parentState = window.Alpine.$data(this.$root.parentElement);
            if (this.closeOnSuccess) {
                this.$root.addEventListener('htmx:afterRequest', event => {
                    if (event.detail && event.detail.successful) this.close();
                });
            }
        },

        get isOpen() {
            return this.parentState ? this.parentState[property] : false;
        },

        close() {
            if (this.parentState) this.parentState[property] = false;
        },

        trapFocus(event) {
            trapModalFocus(this.$root, event);
        }
    };
}

function trapModalFocus(root, event) {
    const selector = [
        'a[href]',
        'button:not([disabled])',
        'input:not([disabled])',
        'select:not([disabled])',
        'textarea:not([disabled])',
        '[tabindex]:not([tabindex="-1"])'
    ].join(',');
    const focusable = Array.from(root.querySelectorAll(selector)).filter(element => {
        return !element.hidden && element.getAttribute('aria-hidden') !== 'true';
    });
    if (focusable.length === 0) return;

    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    const active = document.activeElement;
    if (event.shiftKey && (active === first || !root.contains(active))) {
        event.preventDefault();
        last.focus();
    } else if (!event.shiftKey && active === last) {
        event.preventDefault();
        first.focus();
    }
}

function drainModalBridge() {
    return modalBridge('drainModal', {
        deadline: '',
        ignoreSystem: false
    });
}

function scaleControls() {
    return {
        count: 0,
        originalCount: 0,
        minCount: 0,
        maxCount: 999,
        hasConstraints: false,
        showConfirmModal: false,
        dialogOpener: null,

        init() {
            this.count = Number(this.$root.dataset.count || 0);
            this.originalCount = this.count;
            this.minCount = Number(this.$root.dataset.minCount || 0);
            this.maxCount = Number(this.$root.dataset.maxCount || 999);
            this.hasConstraints = this.$root.dataset.hasConstraints === 'true';
        },

        increment() {
            if (this.canIncrement()) this.count += 1;
        },

        decrement() {
            if (this.canDecrement()) this.count -= 1;
        },

        canIncrement() {
            return !this.hasConstraints || this.count < this.maxCount;
        },

        canDecrement() {
            return this.count > 0 && (!this.hasConstraints || this.count > this.minCount);
        },

        isValidCount() {
            if (!Number.isInteger(this.count) || this.count < 0) return false;
            if (!this.hasConstraints) return true;
            return this.count >= this.minCount && this.count <= this.maxCount;
        },

        hasChanges() {
            return this.isValidCount() && this.count !== this.originalCount;
        },

        openConfirmModal() {
            if (!this.hasChanges()) return;
            this.dialogOpener = document.activeElement;
            this.showConfirmModal = true;
            document.body.classList.add('overflow-hidden');
            this.$nextTick(() => this.$refs.scaleDialogClose?.focus());
        },

        closeConfirmModal() {
            this.showConfirmModal = false;
            document.body.classList.remove('overflow-hidden');
            const opener = this.dialogOpener;
            this.dialogOpener = null;
            this.$nextTick(() => opener?.focus());
        },

        trapFocus(event) {
            const dialog = this.$root.querySelector('[role="dialog"]');
            if (dialog) trapModalFocus(dialog, event);
        },

        resetCount() {
            this.count = this.originalCount;
        },

        handleScaleResponse(event) {
            if (!event.detail.successful) return;
            this.originalCount = this.count;
            this.closeConfirmModal();
        },

        destroy() {
            document.body.classList.remove('overflow-hidden');
        }
    };
}

function autoResizeTextArea() {
    return {
        init() {
            this.$nextTick(() => this.resize());
        },

        resize() {
            this.$el.style.height = 'auto';
            this.$el.style.height = this.$el.scrollHeight + 'px';
        }
    };
}

/**
 * JOB VERSION REVERT PATTERN
 *
 * Confirmation modal for reverting a job to an earlier version. The state
 * changes live in methods because the CSP build of Alpine evaluates only
 * single expressions: a statement list such as "a = 1; b = true" in an
 * attribute fails to parse, and the modal never opens.
 *
 * Usage in Templ:
 * ```html
 * <div x-data="jobVersionRevert" data-revert-base="/ui/jobs/example/versions/">
 *   <button @click="openRevert(3)">Revert</button>
 *   <button @click="confirmRevert" @htmx:after-request="revertFinished">Revert to Version</button>
 * </div>
 * ```
 */
function jobVersionRevert() {
    return {
        revertModalOpen: false,
        revertVersion: 0,

        openRevert(version) {
            this.revertVersion = version;
            this.revertModalOpen = true;
        },

        closeRevert() {
            this.revertModalOpen = false;
        },

        revertURL() {
            const path = `${this.$root.dataset.revertBase}${encodeURIComponent(this.revertVersion)}/revert`;
            return window.wanderScopeURL ? window.wanderScopeURL(path) : path;
        },

        // The request goes out through htmx so that it carries the same
        // headers and lifecycle events as the other job actions; the version
        // is only known once a row's Revert button was pressed.
        confirmRevert(event) {
            const source = event && event.currentTarget ? event.currentTarget : this.$root;
            const url = this.revertURL();
            this.revertModalOpen = false;
            window.htmx.ajax('POST', url, { source: source, swap: 'none' });
        },

        revertFinished(event) {
            const successful = event && event.detail && event.detail.successful;
            window.dispatchEvent(new CustomEvent('show-toast', {
                detail: successful
                    ? { variant: 'success', message: `Job reverted to version ${this.revertVersion}` }
                    : { variant: 'error', message: 'Failed to revert job' }
            }));
            if (successful) setTimeout(() => window.location.reload(), 500);
        }
    };
}

function versionDiffModal() {
    return {
        isOpen: true,

        init() {
            document.body.classList.add('overflow-hidden');
        },

        close() {
            this.isOpen = false;
            document.body.classList.remove('overflow-hidden');
            this.$nextTick(() => this.$root.remove());
        },

        destroy() {
            document.body.classList.remove('overflow-hidden');
        }
    };
}

/**
 * GLOBAL ALPINE CONFIGURATION
 *
 * Register components through Alpine's public API so the CSP-compatible build
 * does not need to evaluate functions from the global scope.
 */
document.addEventListener('alpine:init', () => {
    const components = {
        dropdown,
        modal,
        tabs,
        toggle,
        accordion,
        formValidation,
        logViewer,
        agentMonitor,
        copyText,
        execTerminal,
        evaluationsPanel,
        connectionStatus,
        fileExplorer,
        filePreviewStream,
        variableCreator,
        variableEditor,
        searchBar,
        resourceUtilizationChart,
        modalBridge,
        hostVolumeWrites,
        drainModalBridge,
        scaleControls,
        autoResizeTextArea,
        versionDiffModal,
        jobVersionRevert,
        jobSubmissionEditor: (...args) => window.jobSubmissionEditor(...args),
        jobDefinitionEditor: (...args) => window.jobDefinitionEditor(...args),
        policyEditor: (...args) => window.policyEditor(...args)
    };

    Object.entries(components).forEach(([name, component]) => {
        window.Alpine.data(name, component);
    });
});

if (typeof window !== 'undefined') {
    window.alpinePatterns = {
        dropdown,
        modal,
        tabs,
        toggle,
        accordion,
        formValidation,
        validators,
        logViewer,
        agentMonitor,
        copyText,
        execTerminal,
        evaluationsPanel,
        connectionStatus,
        fileExplorer,
        filePreviewStream,
        variableCreator,
        variableEditor,
        searchBar,
        resourceUtilizationChart,
        modalBridge,
        drainModalBridge,
        scaleControls,
        autoResizeTextArea,
        versionDiffModal,
        jobVersionRevert,
        normalizeToast
    };
}
