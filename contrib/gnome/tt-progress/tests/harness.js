// A tiny test harness for plain gjs: no dependencies.

const tests = [];

export function test(name, fn) {
    tests.push({name, fn});
}

function show(v) {
    try {
        return JSON.stringify(v);
    } catch {
        return String(v);
    }
}

function deepEqual(a, b) {
    if (Object.is(a, b))
        return true;
    if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null)
        return false;
    if (Array.isArray(a) !== Array.isArray(b))
        return false;
    const ka = Object.keys(a);
    const kb = Object.keys(b);
    if (ka.length !== kb.length)
        return false;
    return ka.every(k => Object.prototype.hasOwnProperty.call(b, k) && deepEqual(a[k], b[k]));
}

export const assert = {
    ok(v, msg = 'expected truthy') {
        if (!v)
            throw new Error(`${msg}: got ${show(v)}`);
    },
    equal(actual, expected, msg = '') {
        if (!Object.is(actual, expected))
            throw new Error(`${msg ? `${msg}: ` : ''}expected ${show(expected)}, got ${show(actual)}`);
    },
    deepEqual(actual, expected, msg = '') {
        if (!deepEqual(actual, expected))
            throw new Error(`${msg ? `${msg}: ` : ''}expected ${show(expected)}, got ${show(actual)}`);
    },
    throws(fn, msg = 'expected an exception') {
        try {
            fn();
        } catch {
            return;
        }
        throw new Error(msg);
    },
};

/** Runs every registered test; returns the number of failures. */
export function runAll() {
    let failed = 0;
    for (const {name, fn} of tests) {
        try {
            fn();
            print(`ok    ${name}`);
        } catch (e) {
            failed++;
            print(`FAIL  ${name}\n      ${e.message}`);
        }
    }
    print(`\n${tests.length - failed} passed, ${failed} failed, ${tests.length} total`);
    return failed;
}
