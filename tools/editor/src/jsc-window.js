// For the tests' bundles in jsc, which has no window: markdown.js hands its mount to window.
globalThis.window = globalThis;
