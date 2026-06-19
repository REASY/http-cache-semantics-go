#!/usr/bin/env node
'use strict';

const fs = require('fs');
const path = require('path');
const CachePolicy = require('./vendor/http-cache-semantics');

function main() {
    const fixturePath = process.argv[2];
    if (!fixturePath) {
        console.error('usage: node tools/jsref/index.js <fixtures.json>');
        process.exit(2);
    }

    const fixtures = JSON.parse(fs.readFileSync(fixturePath, 'utf8'));
    const outputs = fixtures.map(evaluateFixture);
    process.stdout.write(JSON.stringify(outputs, stableKeys(), 2));
    process.stdout.write('\n');
}

function evaluateFixture(fixture) {
    const requestTime = Date.parse(fixture.request_time);
    const responseTime = Date.parse(fixture.response_time);
    const now = Date.parse(fixture.now);
    if (![requestTime, responseTime, now].every(Number.isFinite)) {
        throw new Error(`invalid fixture time: ${fixture.name}`);
    }
    if (requestTime !== responseTime) {
        throw new Error(`JS differential fixtures require request_time == response_time: ${fixture.name}`);
    }

    CachePolicy.prototype.now = () => responseTime;
    const policy = new CachePolicy(
        toRequest(fixture.request),
        toResponse(fixture.response),
        toOptions(fixture.options)
    );
    policy.now = () => now;

    const newRequest = toRequest(fixture.new_request || fixture.request);
    return {
        storable: policy.storable(),
        timeToLive: policy.timeToLive(),
        satisfiesWithoutRevalidation: policy.satisfiesWithoutRevalidation(newRequest),
        revalidationHeaders: normalizeHeaders(policy.revalidationHeaders(newRequest)),
        responseHeaders: normalizeHeaders(policy.responseHeaders()),
    };
}

function toRequest(input) {
    return {
        method: input.method || 'GET',
        url: input.url,
        headers: normalizeHeaders(input.headers || {}),
    };
}

function toResponse(input) {
    return {
        status: input.status || 200,
        headers: normalizeHeaders(input.headers || {}),
    };
}

function toOptions(input) {
    return {
        shared: input.shared,
        cacheHeuristic: input.cacheHeuristic,
        immutableMinTimeToLive: input.immutableMinTimeToLive,
        ignoreCargoCult: input.ignoreCargoCult,
    };
}

function normalizeHeaders(headers) {
    const normalized = {};
    for (const [key, value] of Object.entries(headers || {})) {
        if (value !== undefined && value !== null && value !== '') {
            normalized[key.toLowerCase()] = String(value);
        }
    }
    return normalized;
}

function stableKeys() {
    const order = [
        'storable',
        'timeToLive',
        'satisfiesWithoutRevalidation',
        'revalidationHeaders',
        'responseHeaders',
    ];
    return (key, value) => {
        if (!value || Array.isArray(value) || typeof value !== 'object') {
            return value;
        }
        const keys = Object.keys(value).sort((a, b) => {
            const ai = order.indexOf(a);
            const bi = order.indexOf(b);
            if (ai !== -1 || bi !== -1) {
                return (ai === -1 ? Number.MAX_SAFE_INTEGER : ai) -
                    (bi === -1 ? Number.MAX_SAFE_INTEGER : bi);
            }
            return a.localeCompare(b);
        });
        const sorted = {};
        for (const sortedKey of keys) {
            sorted[sortedKey] = value[sortedKey];
        }
        return sorted;
    };
}

main();
