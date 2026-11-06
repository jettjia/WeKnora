'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const http = require('node:http');
const { createRuntime } = require('./runtime');
const { postAdmission } = require('./runtime-ontology');

const hash = (letter) => letter.repeat(64);
const SOURCE = `ds_${hash('a')}`;
const env = {
  CUBEJS_API_SECRET: 'test-only-jwt-secret',
  CUBE_ONTOLOGY_ADMISSION_URL: 'http://admission.invalid/internal/ontology/cube/admit',
  CUBE_ONTOLOGY_ADMISSION_KEY: 'test-only-service-key',
  CUBE_DEFAULT_DATASOURCE: 'must-not-use-legacy-default',
};
const claims = (overrides = {}) => ({
  iss: 'weknora-ontology', aud: 'weknora-cube', sub: 'fixture-user', tenant_id: 1,
  iat: Math.floor(Date.now() / 1000) - 1, exp: Math.floor(Date.now() / 1000) + 60,
  model_version_id: 'fixture-version', artifact_id: hash('a'), policy_revision: hash('b'),
  binding_revision: hash('c'), effective_hash: hash('d'), ...overrides,
});
const payload = (overrides = {}) => ({
  artifactId: hash('a'), policyRevision: hash('b'), bindingRevision: hash('c'),
  effectiveHash: hash('d'), runtimeVersion: '1.8.18',
  files: [{ fileName: `o_${hash('a')}.yml`, content: 'cubes: []\n' }],
  datasources: [{ id: SOURCE, type: 'mysql', host: 'database.invalid',
    database: 'fixture', user: 'readonly', password: 'fixture' }],
  defaultDatasource: SOURCE, ...overrides,
});
function runtime(overrides = {}) {
  return createRuntime({
    env, runtimeVersion: () => '1.8.18',
    readFile: () => { throw new Error('Forbidden legacy disk access'); },
    parseYaml: () => { throw new Error('Forbidden legacy parser'); },
    verifyJwt: (token, secret, options) => {
      assert.equal(token, 'fixture-token');
      assert.equal(secret, env.CUBEJS_API_SECRET);
      assert.deepEqual(options, {
        algorithms: ['HS256'], issuer: 'weknora-ontology', audience: 'weknora-cube',
      });
      return claims();
    },
    admit: async (url, key, token) => {
      assert.equal(url.href, env.CUBE_ONTOLOGY_ADMISSION_URL);
      assert.equal(key, env.CUBE_ONTOLOGY_ADMISSION_KEY);
      assert.equal(token, 'fixture-token');
      return payload();
    },
    ...overrides,
  });
}
const authenticate = async (config) => {
  const request = {};
  await config.checkAuth(request, 'fixture-token');
  return request;
};

test('governed configuration fails closed on partial URL/key, unsupported URL or runtime version', () => {
  for (const overrides of [
    { env: { ...env, CUBE_ONTOLOGY_ADMISSION_KEY: '' } },
    { env: { ...env, CUBE_ONTOLOGY_ADMISSION_URL: '' } },
    { env: { ...env, CUBE_ONTOLOGY_ADMISSION_URL: 'file:///host/secret' } },
    { env: { ...env, CUBE_ONTOLOGY_ADMISSION_URL: 'http://user:secret@host.invalid' } },
    { env: { ...env, CUBE_ONTOLOGY_ADMISSION_KEY: 'header\ninjection' } },
    { runtimeVersion: () => '1.8.17' }, { runtimeVersion: () => { throw new Error('missing package'); } },
  ]) assert.throws(() => runtime(overrides));
});

test('governed auth rejects invalid/missing claims before admission, never revealing errors', async () => {
  for (const overrides of [
    { sub: '' }, { tenant_id: 0 }, { iss: undefined }, { iss: 'wrong' }, { aud: 'wrong' },
    { aud: ['weknora-cube'] }, { model_version_id: '' }, { artifact_id: undefined },
    { artifact_id: hash('A') }, { policy_revision: '' }, { binding_revision: '../binding' },
    { effective_hash: 'short' }, { exp: undefined }, { iat: undefined },
    { exp: Math.floor(Date.now() / 1000) + 1000 }, { exp: 1 },
  ]) {
    const config = runtime({ verifyJwt: () => claims(overrides),
      admit: () => { assert.fail('invalid claims reached admission'); } });
    const request = { securityContext: { sub: 'spoof' } };
    await assert.rejects(config.checkAuth(request, 'fixture-token'), /^Error: Cube admission denied$/);
    assert.equal(request.securityContext, undefined);
  }
  await assert.rejects(runtime({ verifyJwt: () => { throw new Error('SECRET payload'); } })
    .checkAuth({}, 'fixture-token'), /^Error: Cube admission denied$/);
  await assert.rejects(runtime().checkAuth({}, ''), /Cube admission denied/);
  await assert.rejects(runtime().checkAuth({}, 'x'.repeat(16385)), /Cube admission denied/);
});

test('authentication waits for admission; admission failure exposes no partial identity or legacy fallback', async () => {
  let resolve;
  const waiting = new Promise((done) => { resolve = done; });
  const config = runtime({ admit: () => waiting });
  const request = {};
  const auth = config.checkAuth(request, 'fixture-token');
  assert.equal(request.securityContext, undefined);
  assert.throws(() => config.repositoryFactory(request), /denied/);
  resolve(payload());
  await auth;
  assert.equal(request.securityContext.groups[0], 'ontology_reader');
  await assert.rejects(runtime({ admit: async () => { throw new Error('credential-bearing error'); } })
    .checkAuth({}, 'fixture-token'), /^Error: Cube admission denied$/);
});

test('stale/mismatched hashes/version, unsafe/duplicate files and malformed source configs fail admission', async () => {
  const file = payload().files[0];
  const source = payload().datasources[0];
  for (const overrides of [
    { artifactId: hash('f') }, { policyRevision: hash('f') }, { bindingRevision: hash('f') },
    { effectiveHash: hash('f') }, { runtimeVersion: 'latest' }, { files: [] },
    { files: [{ ...file, fileName: '../model.yml' }] }, { files: [{ ...file, fileName: 'custom.js' }] },
    { files: [{ ...file, content: '' }] }, { files: [file, file] },
    { files: [{ ...file, content: 'x'.repeat(2 * 1024 * 1024 + 1) }] },
    { files: Array(257).fill(file) }, { datasources: [] }, { datasources: [source, source] },
    { datasources: [{ ...source, id: 'legacy_slug' }] },
    { datasources: [{ ...source, connectionString: 'secret' }] },
    { datasources: [{ ...source, type: 'jdbc' }] }, { defaultDatasource: 'not-admitted' },
    { defaultDatasource: null },
  ]) {
    await assert.rejects(runtime({ admit: async () => payload(overrides) }).checkAuth({}, 'fixture-token'),
      /^Error: Cube admission denied$/);
  }
});

test('repository exposes admitted generated files only and datasource routing uses private trusted state', async () => {
  const config = runtime();
  const request = await authenticate(config);
  const repository = config.repositoryFactory(request);
  assert.equal(repository.localPath(), '/__ontology_generated_only__');
  assert.deepEqual(await repository.dataSchemaFiles(true), payload().files);
  const files = await repository.dataSchemaFiles();
  files[0].content = 'mutated';
  assert.equal((await repository.dataSchemaFiles())[0].content, 'cubes: []\n');
  assert.deepEqual(config.contextToGroups(request), ['ontology_reader']);
  assert.equal(config.schemaVersion(request), hash('d'));
  for (const dataSource of [SOURCE, 'default', undefined]) {
    assert.equal(config.driverFactory({ ...request, dataSource }).host, 'database.invalid');
  }
  for (const dataSource of ['wrong', 'erp_main', '', 'must-not-use-legacy-default']) {
    assert.throws(() => config.driverFactory({ ...request, dataSource }), /denied/);
  }
  const forged = { securityContext: { ...request.securityContext } };
  for (const callback of ['driverFactory', 'repositoryFactory', 'schemaVersion', 'contextToGroups', 'contextToAppId']) {
    assert.throws(() => config[callback](forged), /denied/);
  }
});

test('cached admitted callbacks survive original token expiry but new requests require fresh auth', async () => {
  const originalNow = Date.now;
  try {
    const start = originalNow();
    Date.now = () => start;
    let verifiedClaims = claims();
    const config = runtime({ verifyJwt: () => verifiedClaims });
    const request = await authenticate(config);
    const partition = config.contextToAppId(request);
    // Cube caches callbacks closing over the first authenticated context.
    const cachedDriver = () => config.driverFactory({ ...request, dataSource: SOURCE });
    const cachedSchema = () => config.schemaVersion(request);
    Date.now = () => start + 200000;
    assert.equal(cachedDriver().host, 'database.invalid');
    assert.equal(cachedSchema(), hash('d'));
    assert.deepEqual(await config.repositoryFactory(request).dataSchemaFiles(), payload().files);
    const expiredRequest = { securityContext: request.securityContext };
    await assert.rejects(config.checkAuth(expiredRequest, 'fixture-token'), /denied/);
    assert.equal(expiredRequest.securityContext, undefined);
    verifiedClaims = claims();
    const freshRequest = await authenticate(config);
    assert.equal(config.contextToAppId(freshRequest), partition);
    assert.equal(cachedDriver().host, config.driverFactory({ ...freshRequest, dataSource: SOURCE }).host);
    Date.now = () => start;
    const waitingConfig = runtime({ admit: async () => {
      Date.now = () => start + 200000;
      return payload();
    } });
    await assert.rejects(waitingConfig.checkAuth({}, 'fixture-token'), /denied/);
  } finally { Date.now = originalNow; }
});

test('public request context never contains admitted credentials, files or source endpoints', async () => {
  const config = runtime({ admit: async () => payload({ datasources: [{ ...payload().datasources[0],
    password: 'private-admission-password', user: 'private-driver-user' }] }) });
  const request = await authenticate(config);
  assert.equal(Object.hasOwn(request.securityContext, '_ontologyAdmission'), false);
  const serialized = JSON.stringify(request);
  for (const secret of ['private-admission-password', 'private-driver-user', 'database.invalid', 'datasources', 'fileName', 'cubes:']) {
    assert.equal(serialized.includes(secret), false);
  }
  assert.equal(config.driverFactory({ ...request, dataSource: SOURCE }).password, 'private-admission-password');
});

test('multiple admitted sources support exact routing without implicit default', async () => {
  const other = `ds_${hash('f')}`;
  const config = runtime({ admit: async () => payload({
    defaultDatasource: undefined,
    datasources: [...payload().datasources, { ...payload().datasources[0], id: other, host: 'other.invalid' }],
  }) });
  const request = await authenticate(config);
  assert.equal(config.driverFactory({ ...request, dataSource: other }).host, 'other.invalid');
  assert.equal(config.driverFactory({ ...request, dataSource: SOURCE }).host, 'database.invalid');
  assert.throws(() => config.driverFactory({ ...request, dataSource: 'default' }), /denied/);
});

test('cache partitions include identity and all model/artifact/policy/binding/effective revisions', async () => {
  const baselineConfig = runtime();
  const baseline = baselineConfig.contextToAppId(await authenticate(baselineConfig));
  assert.match(baseline, /^ontology_[a-f0-9]{64}$/);
  for (const [claim, value, responseField] of [
    ['tenant_id', 2], ['sub', 'another-user'], ['model_version_id', 'other-version'],
    ['artifact_id', hash('e'), 'artifactId'], ['policy_revision', hash('e'), 'policyRevision'],
    ['binding_revision', hash('e'), 'bindingRevision'], ['effective_hash', hash('e'), 'effectiveHash'],
  ]) {
    const config = runtime({ verifyJwt: () => claims({ [claim]: value }),
      admit: async () => payload(responseField ? { [responseField]: value } : {}) });
    const request = await authenticate(config);
    assert.notEqual(config.contextToAppId(request), baseline);
    assert.equal(config.contextToAppId(request), config.contextToOrchestratorId(request));
  }
});

async function withServer(handler, run) {
  const server = http.createServer(handler);
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  try {
    await run(new URL(`http://127.0.0.1:${server.address().port}/internal/ontology/cube/admit`));
  } finally {
    server.closeAllConnections();
    await new Promise((resolve) => server.close(resolve));
  }
}

test('HTTP admission sends only verified token with separate bearer and accepts bounded JSON', async () => {
  await withServer((request, response) => {
    assert.equal(request.method, 'POST');
    assert.equal(request.headers.authorization, 'Bearer service-fixture');
    const chunks = [];
    request.on('data', (chunk) => chunks.push(chunk));
    request.on('end', () => {
      assert.deepEqual(JSON.parse(Buffer.concat(chunks)), { token: 'signed-fixture' });
      response.writeHead(200, { 'Content-Type': 'application/json' });
      response.end(JSON.stringify(payload()));
    });
  }, async (url) => assert.deepEqual(await postAdmission(url, 'service-fixture', 'signed-fixture'), payload()));
});

test('HTTP admission refuses redirects, non-JSON, malformed JSON, oversized and failed responses', async () => {
  let redirected = false;
  for (const handler of [
    (req, res) => { if (req.url === '/redirected') redirected = true; res.writeHead(302, { Location: '/redirected' }); res.end(); },
    (req, res) => { res.writeHead(403); res.end('credential-bearing rejection'); },
    (req, res) => { res.writeHead(200, { 'Content-Type': 'text/html' }); res.end('{}'); },
    (req, res) => { res.writeHead(200, { 'Content-Type': 'application/json' }); res.end('invalid'); },
    (req, res) => { res.writeHead(200, { 'Content-Type': 'application/json', 'Content-Length': 2097153 }); res.end('{}'); },
    (req, res) => { res.writeHead(200, { 'Content-Type': 'application/json' }); res.end('x'.repeat(2097153)); },
    (req, res) => { res.writeHead(200, { 'Content-Type': 'application/json' }); res.write('{'); res.destroy(); },
  ]) {
    await withServer(handler, async (url) => assert.rejects(postAdmission(url, 'fixture-key', 'fixture-token'),
      /^Error: Cube admission denied$/));
  }
  assert.equal(redirected, false);
});

test('HTTP admission enforces 10-second wall-clock response deadline', { timeout: 15000 }, async () => {
  await withServer(() => {}, async (url) => {
    const start = Date.now();
    await assert.rejects(postAdmission(url, 'fixture-key', 'fixture-token'), /^Error: Cube admission denied$/);
    assert(Date.now() - start >= 9900);
    assert(Date.now() - start < 14000);
  });
});
