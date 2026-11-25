'use strict';

// Hybrid runtime tests: one Cube process, two isolated token modes.
// Fixtures are synthetic; no workspace, datasource file or credential is read.

const test = require('node:test');
const assert = require('node:assert/strict');
const { createRuntime } = require('./runtime');

const hash = (letter) => letter.repeat(64);
const SOURCE = `ds_${hash('a')}`;
const SECRET = 'test-only-hybrid-secret';
const GOVERNED_SECRET = 'test-only-governed-secret';

const env = {
  CUBEJS_API_SECRET: SECRET,
  CUBE_ONTOLOGY_JWT_SECRET: GOVERNED_SECRET,
  CUBE_ONTOLOGY_HYBRID: 'true',
  CUBE_ONTOLOGY_ADMISSION_URL: 'http://admission.invalid/internal/ontology/cube/admit',
  CUBE_ONTOLOGY_ADMISSION_KEY: 'test-only-service-key',
  CUBE_DATASOURCES_FILE: '/fixture/datasources.yaml',
  CUBE_MODEL_DIR: '/fixture/model',
};

const now = () => Math.floor(Date.now() / 1000);

const legacyClaims = (overrides = {}) => ({
  sub: 'fixture-user', tenant_id: 1, groups: ['finance'],
  iat: now() - 1, exp: now() + 60, ...overrides,
});

const governedClaims = (overrides = {}) => ({
  iss: 'weknora-ontology', aud: 'weknora-cube', sub: 'fixture-user', tenant_id: 1,
  iat: now() - 1, exp: now() + 60, model_version_id: 'fixture-version',
  artifact_id: hash('a'), policy_revision: hash('b'),
  binding_revision: hash('c'), effective_hash: hash('d'), ...overrides,
});

const admissionPayload = (overrides = {}) => ({
  artifactId: hash('a'), policyRevision: hash('b'), bindingRevision: hash('c'),
  effectiveHash: hash('d'), runtimeVersion: '1.8.18',
  files: [{ fileName: `o_${hash('a')}.yml`, content: 'cubes: []\n' }],
  datasources: [{ id: SOURCE, type: 'mysql', host: 'admitted.invalid',
    database: 'fixture', user: 'admitted', password: 'fixture' }],
  defaultDatasource: SOURCE, ...overrides,
});

// Each branch verifies with its own key. The peek used for routing is never
// trusted: passing the wrong secret must fail the branch that owns the token.
function fakeVerify(token, secret, options) {
  assert.deepEqual(Array.from(options.algorithms), ['HS256']);
  const strict = options.issuer !== undefined || options.audience !== undefined;
  if (token === 'legacy-token') {
    assert.equal(secret, SECRET, 'legacy tokens verify with CUBEJS_API_SECRET');
    if (strict) throw new Error('legacy token has no issuer/audience');
    return legacyClaims();
  }
  if (token === 'governed-token') {
    assert.equal(secret, GOVERNED_SECRET, 'governed tokens verify with CUBE_ONTOLOGY_JWT_SECRET');
    if (strict) {
      assert.equal(options.issuer, 'weknora-ontology');
      assert.equal(options.audience, 'weknora-cube');
    }
    return governedClaims();
  }
  throw new Error('unexpected token');
}

// Routing must not depend on verification succeeding: decode is unverified and
// only the payload shape is inspected.
const fakeDecode = (token) => ({
  'legacy-token': legacyClaims(),
  'governed-token': governedClaims(),
}[token]);

const legacyWorkspace = () => ({
    localPath: () => '/fixture/model',
    dataSchemaFiles: async () => [{ fileName: 'legacy.yml', content: 'cubes: []\n' }],
  });

function runtime(overrides = {}) {
  return createRuntime({
    env,
    runtimeVersion: () => '1.8.18',
    verifyJwt: fakeVerify,
    decodeJwt: fakeDecode,
    legacyRepository: legacyWorkspace,
    readFile: () => 'fixture-datasources',
    // js-yaml ships with the Cube image, not this repository: parse the fixture
    // document directly instead of requiring the package.
    parseYaml: () => ({
      datasources: [{
        id: 'erp_main', type: 'mysql', host: 'legacy.invalid',
        database: 'fixture', user: 'legacy', password: 'fixture',
      }],
    }),
    admit: async (url, key) => {
      assert.equal(url.href, env.CUBE_ONTOLOGY_ADMISSION_URL);
      assert.equal(key, env.CUBE_ONTOLOGY_ADMISSION_KEY);
      return admissionPayload();
    },
    ...overrides,
  });
}

async function authenticate(config, token) {
  const request = {};
  await config.checkAuth(request, token);
  return request;
}

test('hybrid serves legacy and governed tokens from one runtime', async () => {
  const config = runtime();
  const legacy = await authenticate(config, 'legacy-token');
  assert.equal(legacy.securityContext.sub, 'fixture-user');
  assert.deepEqual(legacy.securityContext.groups, ['finance']);

  const governed = await authenticate(config, 'governed-token');
  assert.equal(governed.securityContext.iss, 'weknora-ontology');
  assert.deepEqual(governed.securityContext.groups, ['ontology_reader']);

  // Partitions must differ, otherwise the compiler cache would be shared.
  assert.match(config.contextToAppId(legacy), /^semantic_/);
  assert.match(config.contextToAppId(governed), /^ontology_/);
  assert.notEqual(config.contextToAppId(legacy), config.contextToAppId(governed));
});

test('legacy contexts never reach admitted repository, driver or schema version', async () => {
  const config = runtime();
  const legacy = await authenticate(config, 'legacy-token');

  const repository = config.repositoryFactory(legacy);
  assert.equal(typeof repository.localPath, 'function');
  assert.notEqual(repository.localPath(), '/__ontology_generated_only__');
  // Legacy must read the workspace, never admitted files.
  const files = await repository.dataSchemaFiles();
  assert.ok(Array.isArray(files));

  assert.match(await config.schemaVersion(legacy), /^legacy_[0-9a-f]{64}$/);

  // The fixture document only declares erp_main; an admitted-only ID is unknown.
  assert.throws(() => config.driverFactory({ ...legacy, dataSource: SOURCE }), /Unknown data_source/);
  const driver = config.driverFactory({ ...legacy, dataSource: 'erp_main' });
  assert.equal(driver.host, 'legacy.invalid');
});

test('legacy schema version invalidates workspace changes', async () => {
  let files = [{ fileName: 'orders.yml', content: 'cubes: []\n' }];
  const config = runtime({
    legacyRepository: () => ({
      localPath: () => '/fixture/model',
      dataSchemaFiles: async () => files,
    }),
  });
  const legacy = await authenticate(config, 'legacy-token');
  const before = await config.schemaVersion(legacy);

  files = [...files, { fileName: 'orders2.yml', content: 'cubes: []\n' }];
  const after = await config.schemaVersion(legacy);
  assert.notEqual(before, after);
  assert.match(before, /^legacy_[0-9a-f]{64}$/);
  assert.match(after, /^legacy_[0-9a-f]{64}$/);
});

test('governed contexts never reach the legacy workspace or datasource file', async () => {
  const config = runtime();
  const governed = await authenticate(config, 'governed-token');

  assert.equal(config.repositoryFactory(governed).localPath(), '/__ontology_generated_only__');
  const files = await config.repositoryFactory(governed).dataSchemaFiles();
  assert.equal(files.length, 1);
  assert.equal(files[0].fileName, `o_${hash('a')}.yml`);

  assert.equal(config.schemaVersion(governed), hash('d'));
  // Only admitted sources resolve; the workspace ID is unknown here.
  assert.throws(() => config.driverFactory({ ...governed, dataSource: 'erp_main' }), /Cube admission denied/);
  assert.equal(config.driverFactory({ ...governed, dataSource: SOURCE }).host, 'admitted.invalid');
});

test('governed token fails closed when admission is unavailable; no legacy fallback', async () => {
  const config = runtime({ admit: async () => { throw new Error('admission down'); } });
  const request = {};
  await assert.rejects(config.checkAuth(request, 'governed-token'), /Cube admission denied/);
  assert.equal(request.securityContext, undefined);

  // A failed admission leaves no securityContext, so no later compiler callback
  // can resolve admitted files for it.
  const fresh = runtime();
  await authenticate(fresh, 'governed-token');
  const governedShaped = { ...governedClaims(), groups: ['ontology_reader'] };
  // A governed-shaped context that never passed admission gets the legacy
  // repository, never admitted artifact files.
  assert.notEqual(fresh.repositoryFactory({ securityContext: governedShaped }).localPath(),
    '/__ontology_generated_only__');
});

test('a governed-shaped payload cannot downgrade to the legacy branch', async () => {
  // The payload carries governed markers, so routing sends it to the governed
  // branch. That branch verifies issuer/audience; a legacy-signed token must
  // fail there instead of being retried as legacy.
  const config = runtime({
    verifyJwt: (token, secret, options) => {
      if (options.issuer === 'weknora-ontology') throw new Error('issuer mismatch');
      return legacyClaims();
    },
  });
  await assert.rejects(config.checkAuth({}, 'governed-token'), /Cube admission denied/);
});

test('each branch verifies with its own key; a token signed for one never opens the other', async () => {
  // The governed backend keeps ONTOLOGY_CUBE_API_SECRET; the semantic module
  // keeps CUBEJS_API_SECRET. Both stay as configured, and neither key can
  // authenticate the other branch's tokens.
  const config = runtime();
  const legacy = await authenticate(config, 'legacy-token');
  assert.deepEqual(legacy.securityContext.groups, ['finance']);
  const governed = await authenticate(config, 'governed-token');
  assert.deepEqual(governed.securityContext.groups, ['ontology_reader']);

  // Verification always receives the branch's own secret (asserted in
  // fakeVerify). Re-signing a governed payload with the legacy secret must fail.
  const crossed = runtime({
    verifyJwt: (token, secret, options) => {
      if (token === 'governed-token') {
        assert.equal(secret, GOVERNED_SECRET);
        throw new Error('signature verification failed');
      }
      return legacyClaims();
    },
  });
  await assert.rejects(crossed.checkAuth({}, 'governed-token'), /Cube admission denied/);
});

test('a single shared key still works when the governed secret is not set', async () => {
  const shared = runtime({
    env: { ...env, CUBE_ONTOLOGY_JWT_SECRET: '' },
    verifyJwt: (token, secret, options) => {
      assert.equal(secret, SECRET, 'falls back to CUBEJS_API_SECRET');
      return token === 'governed-token' ? governedClaims() : legacyClaims();
    },
  });
  await authenticate(shared, 'legacy-token');
  const governed = await authenticate(shared, 'governed-token');
  assert.deepEqual(governed.securityContext.groups, ['ontology_reader']);
});

test('hybrid requires both admission settings and runtime 1.8.18', () => {
  assert.throws(() => createRuntime({
    env: { ...env, CUBE_ONTOLOGY_ADMISSION_KEY: '' },
    runtimeVersion: () => '1.8.18',
  }), /must both be configured/);
  assert.throws(() => createRuntime({
    env, runtimeVersion: () => '1.8.17', verifyJwt: fakeVerify, admit: async () => admissionPayload(),
  }), /runtime 1\.8\.18/);
});

test('without the hybrid flag the previous strict separation still applies', async () => {
  const strict = createRuntime({
    env: { ...env, CUBE_ONTOLOGY_HYBRID: 'false' },
    runtimeVersion: () => '1.8.18',
    // Governed-only mode keeps using CUBEJS_API_SECRET for every token, and its
// issuer/audience requirement is what rejects legacy tokens (a real verifier
// fails a token that carries no `iss`).
    verifyJwt: (token, secret, options) => {
      assert.equal(secret, SECRET, 'strict mode uses CUBEJS_API_SECRET');
      if (options.issuer === 'weknora-ontology') {
        assert.equal(options.audience, 'weknora-cube');
        if (token !== 'governed-token') throw new Error('issuer mismatch');
        return governedClaims();
      }
      return legacyClaims();
    },
    admit: async () => admissionPayload(),
  });
  // Governed-only mode rejects legacy tokens outright.
  await assert.rejects(strict.checkAuth({}, 'legacy-token'), /Cube admission denied/);
  const governed = await authenticate(strict, 'governed-token');
  assert.deepEqual(governed.securityContext.groups, ['ontology_reader']);
});