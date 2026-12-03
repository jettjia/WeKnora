'use strict';

// Legacy runtime only. Governed manifest selection/claim binding is layered here later.
const { createHash } = require('node:crypto');
const fs = require('node:fs');

const DRIVERS = Object.freeze({
  mysql: { type: 'mysql', port: 3306 },
  postgres: { type: 'postgres', port: 5432 },
  clickhouse: { type: 'clickhouse', port: 8123 },
  sqlserver: { type: 'mssql', port: 1433 },
  oracle: { type: 'oracle', port: 1521 },
});
const FIELDS = new Set(['id', 'title', 'type', 'host', 'port', 'database', 'user', 'password']);
const SLUG = /^[a-z][a-z0-9_]{0,62}$/;
const own = (object, key) => Object.prototype.hasOwnProperty.call(object, key);
const record = (value) => value !== null && typeof value === 'object' && !Array.isArray(value);
const nonempty = (value) => typeof value === 'string' && value.trim().length > 0;

function driverConfig(source, { generated = false } = {}) {
  if (!record(source) || !own(DRIVERS, source.type)) {
    throw new Error('Unsupported datasource driver type');
  }
  if (Object.keys(source).some((key) => !FIELDS.has(key))) {
    // Do not echo values: datasource input can contain credentials.
    throw new Error('Unsupported datasource configuration field');
  }
  if (typeof source.id !== 'string' || !(generated ? /^ds_[a-f0-9]{64}$/ : SLUG).test(source.id)) {
    throw new Error('Invalid datasource ID');
  }
  if (source.title !== undefined && typeof source.title !== 'string') {
    throw new Error('Invalid datasource title');
  }
  for (const field of ['host', 'database', 'user']) {
    if (!nonempty(source[field])) throw new Error(`Invalid datasource ${field}`);
  }
  if (source.password !== undefined && typeof source.password !== 'string') {
    throw new Error('Invalid datasource password');
  }
  const driver = DRIVERS[source.type];
  const port = source.port === undefined ? driver.port : source.port;
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    throw new Error('Invalid datasource port');
  }
  // SQL Server's Cube driver expects `server`, not `host`; Oracle's driver
  // builds `host:port/db`, so its service name travels as `db` rather than
  // the generic `database` field.
  const hostKey = source.type === 'sqlserver' ? 'server' : 'host';
  const databaseKey = source.type === 'oracle' ? 'db' : 'database';
  return Object.freeze({
    type: driver.type,
    [hostKey]: source.host,
    port,
    [databaseKey]: source.database,
    user: source.user,
    password: source.password === undefined ? '' : source.password,
  });
}

function datasourceIndex(document) {
  if (!record(document) || !Array.isArray(document.datasources)) {
    throw new Error('Invalid datasource document');
  }
  const index = new Map();
  for (const source of document.datasources) {
    const config = driverConfig(source);
    if (index.has(source.id)) throw new Error('Duplicate datasource ID');
    index.set(source.id, config);
  }
  return index;
}

function selectDatasource(index, context, defaultId) {
  // An explicit default is solely for Cube's legacy `default`/absent dataSource
  // calls. Never use it for an unknown model's explicit data_source.
  if (defaultId !== undefined && defaultId !== '' && !index.has(defaultId)) {
    throw new Error('Configured default datasource does not exist');
  }
  const name = context && context.dataSource;
  if (name !== undefined && name !== null && typeof name !== 'string') {
    throw new Error('Invalid data_source');
  }
  if (index.has(name)) return { ...index.get(name) };
  if (name === undefined || name === null || name === 'default') {
    if (defaultId && index.has(defaultId)) return { ...index.get(defaultId) };
    throw new Error('Explicit default datasource is required');
  }
  throw new Error('Unknown data_source');
}

function identity(claims) {
  if (!record(claims) || !nonempty(claims.sub)) throw new Error('Invalid JWT subject');
  const tenant = claims.tenant_id;
  if (!(Number.isSafeInteger(tenant) && tenant > 0) &&
      !(typeof tenant === 'string' && /^[1-9][0-9]*$/.test(tenant))) {
    throw new Error('Invalid JWT tenant');
  }
  const groups = claims.groups === undefined ? [] : claims.groups;
  if (!Array.isArray(groups) || groups.some((group) => !nonempty(group))) {
    throw new Error('Invalid JWT groups');
  }
  return { sub: claims.sub, tenant_id: String(tenant), groups: [...new Set(groups)].sort() };
}

function securityContext(context) {
  // Cube passes the full request context, not a bare JWT payload. Do not trust
  // top-level groups/tenant/sub supplied as callback metadata.
  if (!record(context)) throw new Error('Missing security context');
  return identity(context.securityContext);
}

function contextPartition(context) {
  const sec = securityContext(context);
  const digest = createHash('sha256').update(JSON.stringify([
    sec.tenant_id, sec.sub, sec.groups,
  ])).digest('hex');
  return `semantic_${digest}`;
}

function createRuntime({
  env = process.env,
  readFile = (file) => fs.readFileSync(file, 'utf8'),
  parseYaml = (text) => require('js-yaml').load(text),
  verifyJwt = (token, secret, options) => require('jsonwebtoken').verify(token, secret, options),
  decodeJwt = (token) => require('jsonwebtoken').decode(token),
  admit,
  runtimeVersion,
  legacyRepository,
} = {}) {
  if (!nonempty(env.CUBEJS_API_SECRET)) throw new Error('CUBEJS_API_SECRET is required');
  const secret = env.CUBEJS_API_SECRET;
  const file = env.CUBE_DATASOURCES_FILE || '/cube/conf/datasources.yaml';
  const defaultId = env.CUBE_DEFAULT_DATASOURCE;

  const runtime = {
    devServer: false,
    scheduledRefreshTimer: false,
    scheduledRefreshContexts: async () => [],
    // No query-triggered pre-aggregation builds. This instance expects an
    // external builder, which is deliberately not provisioned by this overlay.
    orchestratorOptions: { preAggregationsOptions: { externalRefresh: true } },
    checkAuth: async (request, token) => {
      // Clear any pre-populated identity, including on a failed authentication.
      delete request.securityContext;
      if (!nonempty(token) || Buffer.byteLength(token, 'utf8') > 16384) throw new Error('JWT is required');
      const claims = verifyJwt(token, secret, { algorithms: ['HS256'] });
      // Never downgrade an artifact token into legacy mutable-workspace access
      // when an operator forgot to configure the admission service.
      if (record(claims) && ['iss', 'aud', 'artifact_id', 'model_version_id',
        'policy_revision', 'binding_revision', 'effective_hash'].some((key) => own(claims, key))) {
        throw new Error('Governed JWT requires Cube admission configuration');
      }
      const sec = identity(claims);
      const now = Math.floor(Date.now() / 1000);
      if (!Number.isInteger(claims.iat) || claims.iat < 0 || claims.iat > now + 30 ||
          !Number.isInteger(claims.exp) || claims.exp <= now || claims.exp <= claims.iat) {
        throw new Error('Invalid JWT lifetime');
      }
      request.securityContext = Object.freeze({ ...sec, groups: Object.freeze(sec.groups) });
    },
    contextToGroups: (context) => securityContext(context).groups,
    contextToAppId: contextPartition,
    contextToOrchestratorId: contextPartition,
    driverFactory: (context) => selectDatasource(
      // Re-read the atomically written document. No stale-cache or missing-file
      // fallback; malformed/duplicate configuration must fail closed.
      datasourceIndex(parseYaml(readFile(file))), context, defaultId,
    ),
  };
  // Opt-in single-process mode: serve legacy workspace tokens AND governed
  // admission tokens from one Cube. Requires both admission settings, exactly
  // like governed-only mode; without the flag the previous strict separation
  // remains (no cross-mode fallback).
  if (env.CUBE_ONTOLOGY_HYBRID === 'true') {
    return require('./runtime-hybrid').configureHybrid(runtime, {
      env, verifyJwt, decodeJwt, admit, runtimeVersion, readFile, parseYaml, legacyRepository,
    });
  }
  if (env.CUBE_ONTOLOGY_ADMISSION_URL || env.CUBE_ONTOLOGY_ADMISSION_KEY) {
    return require('./runtime-ontology').configureGoverned(runtime, {
      env, verifyJwt, admit, runtimeVersion,
    });
  }
  return runtime;
}

module.exports = {
  createRuntime, driverConfig, datasourceIndex, selectDatasource,
  identity, securityContext, contextPartition,
};
