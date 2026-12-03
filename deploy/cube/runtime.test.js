'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { createHmac, timingSafeEqual } = require('node:crypto');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const {
  createRuntime, driverConfig, datasourceIndex, selectDatasource, contextPartition,
} = require('./runtime');

// Synthetic fixtures only: no workspace/config/credentials are read by tests.
const SECRET = 'test-only-secret-not-for-deployment';
const source = (overrides = {}) => ({
  id: 'erp_main', title: 'ERP', type: 'mysql', host: 'database.invalid',
  database: 'fixture', user: 'readonly_fixture', password: 'fixture', ...overrides,
});
const claims = (overrides = {}) => ({
  sub: 'fixture-user', tenant_id: 1, groups: ['finance'],
  iat: Math.floor(Date.now() / 1000) - 1,
  exp: Math.floor(Date.now() / 1000) + 60, ...overrides,
});
const context = (overrides = {}) => ({ securityContext: claims(overrides) });
const index = (...entries) => datasourceIndex({ datasources: entries });

function sign(payload, algorithm = 'HS256', secret = SECRET) {
  const encoded = [JSON.stringify({ alg: algorithm, typ: 'JWT' }), JSON.stringify(payload)]
    .map((part) => Buffer.from(part).toString('base64url')).join('.');
  const hash = algorithm === 'HS512' ? 'sha512' : 'sha256';
  return `${encoded}.${createHmac(hash, secret).update(encoded).digest('base64url')}`;
}

// jsonwebtoken is supplied by the pinned Cube image, not this repository. This
// mock exercises the production require/options boundary with real HMAC tokens;
// it is NOT a substitute for the image acceptance test documented in README.
function verifyFixture(token, secret, options) {
  assert.deepEqual(Array.from(options.algorithms), ['HS256']);
  const parts = token.split('.');
  if (parts.length !== 3) throw new Error('malformed JWT');
  const header = JSON.parse(Buffer.from(parts[0], 'base64url').toString());
  if (!options.algorithms.includes(header.alg)) throw new Error('algorithm rejected');
  const expected = createHmac('sha256', secret).update(parts.slice(0, 2).join('.')).digest();
  const signature = Buffer.from(parts[2], 'base64url');
  if (expected.length !== signature.length || !timingSafeEqual(expected, signature)) {
    throw new Error('signature rejected');
  }
  const payload = JSON.parse(Buffer.from(parts[1], 'base64url').toString());
  if (payload.nbf > Date.now() / 1000) throw new Error('not active');
  return payload;
}

function runtime(overrides = {}) {
  return createRuntime({
    env: { CUBEJS_API_SECRET: SECRET },
    readFile: () => JSON.stringify({ datasources: [source()] }),
    parseYaml: JSON.parse,
    verifyJwt: verifyFixture,
    ...overrides,
  });
}

test('routes only exact configured stable IDs, including with one source', () => {
  const ds = index(source());
  assert.equal(selectDatasource(ds, { dataSource: 'erp_main' }).host, 'database.invalid');
  for (const name of ['wrong', 'ERP_MAIN', ' erp_main', '', 'toString', '__proto__']) {
    assert.throws(() => selectDatasource(ds, { dataSource: name }), /Unknown/);
  }
  for (const ctx of [undefined, {}, { dataSource: 'default' }, { dataSource: null }]) {
    assert.throws(() => selectDatasource(ds, ctx), /default/);
  }
});

test('default is opt-in, exact, and never masks unknown explicit sources', () => {
  const ds = index(source(), source({ id: 'second', host: 'second.invalid' }));
  for (const ctx of [undefined, {}, { dataSource: 'default' }]) {
    assert.equal(selectDatasource(ds, ctx, 'second').host, 'second.invalid');
  }
  assert.throws(() => selectDatasource(ds, { dataSource: 'wrong' }, 'second'), /Unknown/);
  for (const defaultId of ['missing', 'Second', ' second', 'second ']) {
    assert.throws(() => selectDatasource(ds, { dataSource: 'erp_main' }, defaultId), /does not exist/);
  }
  assert.throws(() => selectDatasource(ds, { dataSource: 1 }, 'second'), /Invalid/);
  assert.throws(() => selectDatasource(index(), {}), /default/);
  // A literally configured stable ID `default` is also an exact lookup.
  assert.equal(selectDatasource(index(source({ id: 'default' })), { dataSource: 'default' }).type, 'mysql');
});

test('rejects duplicate IDs rather than replacing connection credentials', () => {
  assert.throws(() => index(source(), source({ host: 'other.invalid' })), /Duplicate/);
});

test('validates document shape and stable ID syntax', () => {
  for (const document of [null, {}, [], { datasources: {} }, { datasources: [null] }]) {
    assert.throws(() => datasourceIndex(document));
  }
  for (const id of ['', 'ERP', 'erp-main', ' erp', 1, {}, '__proto__', 'a'.repeat(64)]) {
    assert.throws(() => index(source({ id })), /ID/);
  }
});

test('driver types have explicit defaults; sqlserver maps to Cube mssql', () => {
  for (const [type, cubeType, port] of [
    ['mysql', 'mysql', 3306], ['postgres', 'postgres', 5432],
    ['clickhouse', 'clickhouse', 8123], ['sqlserver', 'mssql', 1433],
    ['oracle', 'oracle', 1521],
  ]) {
    const config = driverConfig(source({ type }));
    assert.equal(config.type, cubeType);
    assert.equal(config.port, port);
    assert.equal(config[type === 'sqlserver' ? 'server' : 'host'], 'database.invalid');
    assert.equal(config[type === 'oracle' ? 'db' : 'database'], 'fixture');
    assert.equal(config.id, undefined);
    assert.equal(config.title, undefined);
  }
  for (const type of [undefined, '', 'MYSQL', 'jdbc', 'mssql', 'toString', '../driver', {}]) {
    assert.throws(() => driverConfig(source({ type })), /driver type/);
  }
});

test('rejects arbitrary driver fields, credential paths and nested options', () => {
  for (const extra of [
    { ssl: { ca: '/host/secret' } }, { sslKey: '/host/secret' },
    { options: {} }, { readOnly: false }, { dataSource: 'other' },
    { connectionString: 'anything' }, { exportBucket: 'anything' }, { initSql: 'anything' },
    { dialect: 'anything' }, { ssl: true },
    JSON.parse('{"__proto__":{"host":"other.invalid"}}'),
  ]) {
    assert.throws(() => driverConfig(source(extra)), /configuration field/);
  }
});

test('strict driver value types prevent coercion; password never becomes undefined string', () => {
  for (const field of ['host', 'database', 'user']) {
    for (const value of [undefined, '', ' ', {}, [], 1]) {
      assert.throws(() => driverConfig(source({ [field]: value })), /Invalid/);
    }
  }
  for (const port of [0, -1, 65536, '3306', null, NaN, 1.5, {}]) {
    assert.throws(() => driverConfig(source({ port })), /port/);
  }
  for (const password of [null, 123, {}, []]) {
    assert.throws(() => driverConfig(source({ password })), /password/);
  }
  assert.equal(driverConfig(source({ password: undefined })).password, '');
  assert.equal(driverConfig(source({ password: '' })).password, '');
  assert.throws(() => driverConfig(source({ title: {} })), /title/);
});

test('runtime reads only configured datasource document and fails closed on mutation/error', () => {
  let doc = { datasources: [source()] };
  const runtimeConfig = runtime({ readFile: (file) => {
    assert.equal(file, '/cube/conf/datasources.yaml');
    return JSON.stringify(doc);
  } });
  const result = runtimeConfig.driverFactory({ dataSource: 'erp_main' });
  result.host = 'changed.invalid';
  assert.equal(runtimeConfig.driverFactory({ dataSource: 'erp_main' }).host, 'database.invalid');
  doc = { datasources: [source(), source()] };
  assert.throws(() => runtimeConfig.driverFactory({ dataSource: 'erp_main' }), /Duplicate/);
  assert.throws(() => runtime({ readFile: () => { throw new Error('unavailable'); } })
    .driverFactory({ dataSource: 'erp_main' }), /unavailable/);
  assert.throws(() => runtime({ readFile: () => 'invalid document' })
    .driverFactory({ dataSource: 'erp_main' }));
});

test('runtime default comes only from explicit environment value', () => {
  const config = runtime({ env: { CUBEJS_API_SECRET: SECRET, CUBE_DEFAULT_DATASOURCE: 'erp_main' } });
  assert.equal(config.driverFactory({ dataSource: 'default' }).type, 'mysql');
  assert.throws(() => runtime().driverFactory({ dataSource: 'default' }), /default/);
});

test('requires nonempty secret at startup', () => {
  for (const secret of [undefined, '', ' ']) {
    assert.throws(() => runtime({ env: { CUBEJS_API_SECRET: secret } }), /required/);
  }
});

test('checkAuth verifies HS256 and retains only validated identity, including compiler subject', async () => {
  const request = {};
  await runtime().checkAuth(request, sign(claims({ sub: 'semantic-publisher', groups: ['admin'] })));
  assert.equal(request.securityContext.sub, 'semantic-publisher');
  assert.equal(request.securityContext.tenant_id, '1');
  assert.deepEqual(request.securityContext.groups, ['admin']);
  assert.equal(request.securityContext.iat, undefined);
  assert(Object.isFrozen(request.securityContext));
  const regular = {};
  await runtime().checkAuth(regular, sign(claims({ groups: undefined })));
  assert.deepEqual(regular.securityContext.groups, []);
});

test('checkAuth rejects absent token, bad signature, non-HS256, malformed and premature tokens', async () => {
  for (const token of [
    undefined, '', ' ', 'invalid', sign(claims(), 'HS256', 'wrong-secret'),
    sign(claims(), 'HS512'), sign(claims(), 'none'), sign(claims({ nbf: Date.now() / 1000 + 60 })),
  ]) {
    const request = { securityContext: { sub: 'prepopulated-admin' } };
    await assert.rejects(runtime().checkAuth(request, token));
    assert.equal(request.securityContext, undefined);
  }
});

test('checkAuth rejects empty/malformed subject and tenant identities, not just missing groups', async () => {
  for (const sub of [undefined, '', ' ', null, 0, 1, {}, []]) {
    await assert.rejects(runtime().checkAuth({}, sign(claims({ sub }))), /subject/);
  }
  for (const tenant_id of [undefined, '', ' ', null, 0, -1, 1.5, {}, [], '0', '01', 'tenant', Number.MAX_SAFE_INTEGER + 1]) {
    await assert.rejects(runtime().checkAuth({}, sign(claims({ tenant_id }))), /tenant/);
  }
  const request = {};
  await runtime().checkAuth(request, sign(claims({ tenant_id: '18446744073709551615' })));
  assert.equal(request.securityContext.tenant_id, '18446744073709551615');
});

test('legacy refuses governed token downgrade when admission configuration is missing', async () => {
  for (const artifactClaims of [{ iss: 'weknora-ontology' }, { aud: 'weknora-cube' },
    { artifact_id: 'a'.repeat(64) }, { model_version_id: 'version' }]) {
    await assert.rejects(runtime().checkAuth({}, sign(claims(artifactClaims))), /requires Cube admission/);
  }
});

test('checkAuth requires valid finite lifetime and string groups', async () => {
  const now = Math.floor(Date.now() / 1000);
  for (const overrides of [
    { exp: undefined }, { exp: now - 1 }, { exp: 'forever' }, { exp: now + 0.5 },
    { iat: undefined }, { iat: -1 }, { iat: now + 100 }, { iat: now + 10, exp: now + 5 },
    { groups: null }, { groups: {} }, { groups: 'admin' }, { groups: [''] }, { groups: [1] },
  ]) {
    await assert.rejects(runtime().checkAuth({}, sign(claims(overrides))));
  }
});

test('contextToGroups uses full trusted securityContext, never top-level metadata', () => {
  const config = runtime();
  assert.deepEqual(config.contextToGroups({ ...context(), groups: ['admin'] }), ['finance']);
  assert.deepEqual(config.contextToGroups(context({ groups: ['z', 'a', 'z'] })), ['a', 'z']);
  for (const bad of [null, {}, claims(), { securityContext: {} }, { securityContext: { groups: ['admin'] } }]) {
    assert.throws(() => config.contextToGroups(bad));
  }
});

test('app and orchestrator partition by tenant, subject and canonical groups', () => {
  const config = runtime();
  const baseline = contextPartition(context());
  assert.match(baseline, /^semantic_[a-f0-9]{64}$/);
  for (const overrides of [{ tenant_id: 2 }, { sub: 'other-user' }, { groups: ['admin'] }]) {
    assert.notEqual(contextPartition(context(overrides)), baseline);
  }
  assert.equal(contextPartition(context({ groups: ['z', 'a'] })),
    contextPartition(context({ groups: ['a', 'z', 'z'] })));
  assert.equal(contextPartition(context({ tenant_id: '1', iat: 1, exp: 2 })), baseline);
  assert.equal(config.contextToAppId(context()), baseline);
  assert.equal(config.contextToOrchestratorId(context()), baseline);
  assert.throws(() => config.contextToAppId({}));
  assert.throws(() => config.contextToOrchestratorId({}));
});

test('disables dev, all scheduled contexts and query-triggered pre-aggregation builds', async () => {
  const config = runtime();
  assert.equal(config.devServer, false);
  assert.equal(config.scheduledRefreshTimer, false);
  assert.deepEqual(await config.scheduledRefreshContexts(), []);
  assert.equal(config.orchestratorOptions.preAggregationsOptions.externalRefresh, true);
});

test('production default requires and callback wiring load with mocked image dependencies', async () => {
  const runtimeFile = path.join(__dirname, 'runtime.js');
  const cubeFile = path.join(__dirname, 'cube.js');
  const loaded = [];
  const runtimeModule = { exports: {} };
  const fakeRequire = (name) => {
    loaded.push(name);
    if (name === 'node:crypto') return require('node:crypto');
    if (name === 'node:fs') return { readFileSync: (file, encoding) => {
      assert.equal(file, '/fixture/datasources.yaml');
      assert.equal(encoding, 'utf8');
      return JSON.stringify({ datasources: [source()] });
    } };
    if (name === 'js-yaml') return { load: JSON.parse };
    if (name === 'jsonwebtoken') return { verify: verifyFixture };
    throw new Error(`Unexpected runtime dependency: ${name}`);
  };
  const sandbox = {
    require: fakeRequire, module: runtimeModule, Buffer,
    process: { env: { CUBEJS_API_SECRET: SECRET, CUBE_DATASOURCES_FILE: '/fixture/datasources.yaml' } },
  };
  vm.runInNewContext(fs.readFileSync(runtimeFile, 'utf8'), sandbox, { filename: runtimeFile });
  const cubeModule = { exports: {} };
  vm.runInNewContext(fs.readFileSync(cubeFile, 'utf8'), {
    module: cubeModule, require: (name) => {
      assert.equal(name, './runtime');
      return runtimeModule.exports;
    },
  }, { filename: cubeFile });
  const request = {};
  await cubeModule.exports.checkAuth(request, sign(claims()));
  assert.equal(cubeModule.exports.contextToGroups(request)[0], 'finance');
  assert.equal(cubeModule.exports.driverFactory({ dataSource: 'erp_main' }).type, 'mysql');
  assert(loaded.includes('jsonwebtoken'));
  assert(loaded.includes('js-yaml'));
});

test('compose pin, read-only mounts and loopback-only host port are enforced', () => {
  // Static assertion only: do not invoke Docker or interpolate/read .env.
  const compose = fs.readFileSync(path.join(__dirname, '../../docker-compose.cube.yml'), 'utf8');
  const cubeService = compose.split('\n  cube:\n')[1].split('\n  app:\n')[0];
  assert.match(cubeService, /image: cubejs\/cube:v1\.8\.18\n/);
  // A host port exists only so a host-run backend (make dev-app) can reach Cube.
  // It must stay bound to loopback and never be published on a wildcard address.
  const portLines = cubeService.split('\n').filter((l) => /4000/.test(l) && /^\s+-/.test(l));
  assert(portLines.length > 0, 'expected the dev host port mapping');
  for (const line of portLines) {
    assert.match(line, /127\.0\.0\.1:\d+:4000/, `host port must bind loopback: ${line.trim()}`);
  }
  assert.match(cubeService, /CUBEJS_DEV_MODE: "false"/);
  assert.match(cubeService, /CUBEJS_REFRESH_WORKER: "false"/);
  assert.match(cubeService, /CUBEJS_PRE_AGGREGATIONS_BUILDER: "false"/);
  for (const mount of ['/cube/conf/cube.js', '/cube/conf/runtime.js', '/cube/conf/runtime-ontology.js',
    '/cube/conf/runtime-hybrid.js', '/cube/conf/model', '/cube-workspace']) {
    assert(cubeService.includes(`${mount}:ro`), mount);
  }
});
