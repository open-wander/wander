'use strict'

const test = require('node:test')
const assert = require('node:assert/strict')
const fs = require('node:fs')
const path = require('node:path')
const vm = require('node:vm')

const script = fs.readFileSync(path.join(__dirname, '../static/js/main.js'), 'utf8')
const template = fs.readFileSync(path.join(__dirname, '../templates/site.templ'), 'utf8')

// The attribute comes from the template so the markup and script cannot drift apart.
const toggleAttribute = template.match(/<button (data-theme[\w-]*)/)[1]

function toDataKey(attribute) {
  return attribute.replace(/^data-/, '').replace(/-(\w)/g, (_, letter) => letter.toUpperCase())
}

function fakeElement(parent, dataset) {
  const classes = new Set()
  const listeners = []
  return {
    dataset,
    attributes: {},
    classList: {
      toggle(name, force) { force ? classes.add(name) : classes.delete(name) },
      contains: (name) => classes.has(name),
    },
    setAttribute(name, value) { this.attributes[name] = value },
    addEventListener(name, listener) { if (name === 'click') listeners.push(listener) },
    click() {
      listeners.forEach((listener) => listener())
      if (parent) parent.click()
    },
  }
}

function loadPage(savedTheme) {
  const storage = new Map(savedTheme ? [['wander-site-theme', savedTheme]] : [])
  const root = fakeElement(null, {})
  const text = fakeElement(root, {})
  const button = fakeElement(root, { [toDataKey(toggleAttribute)]: '' })
  const elements = [root, text, button]
  const select = (selector) => {
    const key = toDataKey(selector.slice(1, -1))
    return elements.filter((element) => key in element.dataset)
  }
  const window = {
    matchMedia: () => ({ matches: false, addEventListener() {} }),
    addEventListener(name, listener) { if (name === 'DOMContentLoaded') listener() },
  }
  const document = {
    documentElement: root,
    querySelector: (selector) => select(selector)[0] || null,
    querySelectorAll: select,
  }
  const localStorage = {
    getItem: (key) => storage.get(key) ?? null,
    setItem: (key, value) => storage.set(key, value),
  }
  vm.runInNewContext(script, { window, document, localStorage })
  return { root, text, button, storage }
}

test('clicking page content leaves the theme alone', () => {
  const page = loadPage('light')
  page.text.click()
  page.root.click()
  assert.equal(page.root.dataset.theme, 'light')
  assert.equal(page.storage.get('wander-site-theme'), 'light')
})

test('the toggle button moves one step per click', () => {
  const page = loadPage()
  for (const theme of ['light', 'dark', 'system']) {
    page.button.click()
    assert.equal(page.root.dataset.theme, theme)
    assert.equal(page.storage.get('wander-site-theme'), theme)
    assert.equal(page.root.classList.contains('dark'), theme === 'dark')
    assert.equal(page.button.attributes['aria-label'], 'Color theme: ' + theme + '. Activate to change.')
  }
})
