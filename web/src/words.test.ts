import assert from 'node:assert/strict';
import { test } from 'node:test';
import type { Template } from './api.ts';
import { componentError, lasting, needs, newForm, offline, readEnv, joinWords, partsOf, splitWords, spoken, suggestName, toSpec } from './words.ts';

const cascade: Template = {
  metadata: { name: 'cascade' },
  spec: {
    components: [{ name: 'web', image: 'web:1', port: 80, replicas: 1 }, { name: 'worker', image: 'worker:1', port: 81, replicas: 2 }],
    sizes: [{ name: 'small', cpu: '1', memory: '1Gi', pods: 5 }],
    addons: [{ name: 'bucket', always: true }, { name: 'postgres' }],
    allowPublicURL: true, maxTTL: '4h0m0s', maxLifetime: '24h0m0s',
  },
};

void test('durations', () => {
  assert.equal(lasting('8h0m0s'), '8h');
  assert.equal(lasting('1h30m0s'), '1h 30m');
  assert.equal(lasting('24h0m0s'), '1d');
  assert.equal(spoken(-5), '0s');
  assert.equal(spoken(86400 + 60), '1d');
});

void test('an untouched form asks only for what the template cannot decide', () => {
  const f = newForm(cascade, 'pr-1');
  assert.deepEqual(toSpec(cascade, f), { template: 'cascade', ttl: '4h', size: 'small', publicURL: true, addons: [], components: [] });
});

void test('only differences are sent, and errors find their input again', () => {
  const f = newForm(cascade, 'pr-1');
  const worker = f.components[1];
  assert.ok(worker);
  worker.replicas = '9';
  worker.env = 'A=1=2\n\nB';
  const spec = toSpec(cascade, f);
  assert.deepEqual(spec.components, [{ name: 'worker', replicas: 9, env: [{ name: 'A', value: '1=2' }, { name: 'B', value: '' }] }]);
  const fields = { 'spec.components[0].replicas': 'too many' };
  assert.equal(componentError(fields, spec, 'worker', 'replicas'), 'too many');
  assert.equal(componentError(fields, spec, 'web', 'replicas'), undefined);
  assert.deepEqual(readEnv(newForm(cascade, 'x', spec).components[1]?.env ?? ''), [{ name: 'A', value: '1=2' }, { name: 'B', value: '' }], 'the customize form starts with the same values');
});

void test('a new form is complete, and an existing environment keeps its choices', () => {
  assert.match(suggestName(cascade), /^cascade-[a-z0-9]{4}$/);
  assert.equal(newForm(cascade, 'a', undefined, false).publicURL, false, 'no public URL where the cluster cannot give one');
  assert.equal(newForm(cascade, 'a', { template: 'cascade' }).publicURL, false, 'nobody is made public by opening the form');
  assert.deepEqual(partsOf(cascade), ['S3']);
});

void test('a custom environment brings whole components', () => {
  const custom: Template = { ...cascade, spec: { ...cascade.spec, custom: true, components: [{ name: 'web', image: 'nginx:1', port: 80 }] } };
  const f = newForm(custom, 'mine');
  assert.deepEqual(toSpec(custom, f).components, [{ name: 'web', image: 'nginx:1', port: 80, replicas: 1 }]);
  const words = ['sh', '-c', "echo 'a b'", ''];
  assert.deepEqual(splitWords(joinWords(words)), words);
  const spec = { template: 'custom', components: [{ name: 'api', image: 'api:2', port: 3000, replicas: 2, command: ['run', 'a b'] }] };
  assert.deepEqual(toSpec(custom, newForm(custom, 'mine', spec)).components, spec.components, 'customizing starts with what is there');
  assert.equal(componentError({ 'spec.components[0]': 'Duplicate value' }, toSpec(custom, f), 'web', 'name'), 'Duplicate value');
});

void test('what a template needs follows the chosen cloud', () => {
  assert.deepEqual(needs(cascade, 'aws'), [
    { name: 'public-urls', always: false }, { name: 'crossplane', always: true }, { name: 'aws', always: true },
  ]);
});

void test('AWS not being set up is not trouble', () => {
  const at = '2026-12-30T10:00:00Z';
  assert.deepEqual(offline({ status: { connections: [
    { name: 'aws', state: 'NotSetUp', lastChecked: at }, { name: 'mockcloud', state: 'Offline', lastChecked: at },
  ] } }), ['MockCloud']);
});
