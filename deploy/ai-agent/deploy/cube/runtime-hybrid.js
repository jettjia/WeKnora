'use strict';

// Hybrid runtime: one Cube process serves BOTH independently authored semantic
// models (legacy workspace JWTs) and governed ontology artifacts (admission
// JWTs). Cube already isolates work per request (server-core resolves
// checkAuth / repositoryFactory / driverFactory / contextToAppId / schemaVersion
// from the request context), so the two modes can share a process without
// sharing state.
//
// Security properties kept intact:
//   - A governed-shaped token is never served by the legacy workspace. If
//     admission is unavailable it fails closed; there is no downgrade path.
//   - A legacy token can never reach admitted artifacts or admitted credentials.
//   - Each branch keeps its original validation rules; nothing is relaxed here.
//   - Mode is opt-in (CUBE_ONTOLOGY_HYBRID) so governed-only deployments keep
//     their previous strict behaviour.

// @cubejs-backend/shared and js-yaml are supplied by the pinned Cube image, not
// by this repository, so they are required lazily: unit tests inject their own
// repository/datasource behaviour and never need the image packages present.
const createHash = require('node:crypto').createHash;
const { driverConfig, datasourceIndex, selectDatasource, identity, securityContext, contextPartition } = require('./runtime');
const { postAdmission, validateAdmission, governedClaims } = require('./runtime-ontology');

const record = (value) => value !== null && typeof value === 'object' && !Array.isArray(value);
const nonempty = (value) => typeof value === 'string' && value.trim().length > 0;
const DENIED = 'Cube admission denied';
const GOVERNED_KEYS = ['iss', 'aud', 'artifact_id', 'model_version_id',
  'policy_revision', 'binding_revision', 'effective_hash'];

function isGovernedShaped(claims) {
  return record(claims) && GOVERNED_KEYS.some((key) => Object.prototype.hasOwnProperty.call(claims, key));
}

function configureHybrid(runtime, {
  env, verifyJwt,
  decodeJwt = (token) => require('jsonwebtoken').decode(token),
  admit = postAdmission,
  runtimeVersion = () => require('@cubejs-backend/server-core/package.json').version,
  readFile = (file) => require('node:fs').readFileSync(file, 'utf8'),
  parseYaml = (text) => require('js-yaml').load(text),
  legacyRepository,
}) {
  if (!nonempty(env.CUBE_ONTOLOGY_ADMISSION_URL) || !nonempty(env.CUBE_ONTOLOGY_ADMISSION_KEY) ||
      /[\r\n]/.test(env.CUBE_ONTOLOGY_ADMISSION_KEY)) {
    throw new Error('Cube admission URL and key must both be configured');
  }
  const url = new URL(env.CUBE_ONTOLOGY_ADMISSION_URL);
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.hash) {
    throw new Error('Invalid Cube admission URL');
  }
  if (runtimeVersion() !== '1.8.18') throw new Error('Governed Cube requires runtime 1.8.18');

  // Two independent signing keys, one per consumer. The ontology backend keeps
  // its own ONTOLOGY_CUBE_API_SECRET; the semantic module keeps CUBEJS_API_SECRET.
  // Neither deployment secret has to change, and a token signed by one key can
  // never authenticate the other branch.
  const legacySecret = env.CUBEJS_API_SECRET;
  const governedSecret = env.CUBE_ONTOLOGY_JWT_SECRET || legacySecret;
  const datasourceFile = env.CUBE_DATASOURCES_FILE || '/cube/conf/datasources.yaml';
  const defaultId = env.CUBE_DEFAULT_DATASOURCE;
  // Legacy repository is bound once: the deployment's publisher writes files
  // in place, and FileRepository re-reads them per compilation. Only the image
  // has @cubejs-backend/shared, so the default is resolved lazily here.
  // FileRepository resolves paths against process.cwd(), while deployments
  // naturally configure an absolute CUBE_MODEL_DIR. Convert it to a path
  // relative to the Cube working directory, otherwise /cube/conf/model becomes
  // /cube/conf/cube/conf/model and the repository sees an empty directory.
  const configuredModelDir = env.CUBE_MODEL_DIR || '/cube/conf/model';
  const legacyModelDir = require('node:path').isAbsolute(configuredModelDir)
    ? require('node:path').relative(process.cwd(), configuredModelDir)
    : configuredModelDir;
  const legacyRepo = legacyRepository
    ? legacyRepository()
    : new (require('@cubejs-backend/shared').FileRepository)(legacyModelDir);

  // Legacy compilers are cached by schemaVersion. In non-dev mode Cube does
  // not include file contents in that version, so adding/removing a model or
  // a datasource would otherwise continue serving a stale schema. Hash the
  // workspace files and datasource file metadata to make publish/unpublish
  // and connection sync invalidate the compiler. Never hash credentials.
  const legacySchemaVersion = async () => {
    const fs = require('node:fs/promises');
    const stats = await fs.stat(datasourceFile).catch(() => null);
    const files = await legacyRepo.dataSchemaFiles();
    const digest = createHash('sha256').update(JSON.stringify({
      files,
      datasource: stats ? { mtimeMs: stats.mtimeMs, size: stats.size } : null,
    }));
    return `legacy_${digest.digest('hex')}`;
  };

  // Admitted material lives only here, keyed by the exact frozen context the
  // governed branch attached. Legacy contexts never enter this map.
  const trusted = new WeakMap();
  const admittedOf = (context) => {
    const state = record(context) && record(context.securityContext) &&
      trusted.get(context.securityContext);
    return state || null;
  };
  const requireAdmitted = (context) => {
    const state = admittedOf(context);
    // A governed request whose compiler callback lost its admitted state must
    // fail closed rather than silently borrow the legacy workspace.
    if (!state) throw new Error(DENIED);
    return state;
  };

  return {
    ...runtime,
    checkAuth: async (request, token) => {
      delete request.securityContext;
      try {
        if (!nonempty(token) || Buffer.byteLength(token, 'utf8') > 16384) {
          throw new Error('JWT is required');
        }
        // Mode routing reads the *unverified* payload only to choose which key
        // and which rule-set applies. Every branch then verifies the signature
        // with its own secret before any claim is trusted, so a token cannot
        // talk its way into the other branch.
        const peek = decodeJwt(token);
        if (!record(peek)) throw new Error('JWT is required');
        if (!isGovernedShaped(peek)) {
          // Legacy branch: exact previous rules from runtime.js.
          const claims = verifyJwt(token, legacySecret, { algorithms: ['HS256'] });
          const sec = identity(claims);
          const now = Math.floor(Date.now() / 1000);
          if (!Number.isInteger(claims.iat) || claims.iat < 0 || claims.iat > now + 30 ||
              !Number.isInteger(claims.exp) || claims.exp <= now || claims.exp <= claims.iat) {
            throw new Error('Invalid JWT lifetime');
          }
          request.securityContext = Object.freeze({ ...sec, groups: Object.freeze(sec.groups) });
          return;
        }
        // Governed branch: issuer/audience are verified, never inferred.
        const verified = verifyJwt(token, governedSecret, {
          algorithms: ['HS256'], issuer: 'weknora-ontology', audience: 'weknora-cube',
        });
        const claims = governedClaims(verified);
        const state = validateAdmission(await admit(url, env.CUBE_ONTOLOGY_ADMISSION_KEY, token), claims);
        if (claims.exp <= Math.floor(Date.now() / 1000)) throw new Error(DENIED);
        const securityContext = Object.freeze({
          ...claims, groups: Object.freeze(['ontology_reader']),
        });
        const partitionHash = createHash('sha256').update(JSON.stringify([
          claims.tenant_id, claims.sub, claims.model_version_id, claims.artifact_id,
          claims.policy_revision, claims.binding_revision, claims.effective_hash,
          securityContext.groups,
        ])).digest('hex');
        trusted.set(securityContext, { ...state, partition: `ontology_${partitionHash}` });
        request.securityContext = securityContext;
      } catch {
        // Never leak which check failed, and never fall back across modes.
        throw new Error(DENIED);
      }
    },
    contextToGroups: (context) =>
      (admittedOf(context) ? ['ontology_reader'] : securityContext(context).groups),
    contextToAppId: (context) =>
      (admittedOf(context) ? requireAdmitted(context).partition : contextPartition(context)),
    contextToOrchestratorId: (context) =>
      (admittedOf(context) ? requireAdmitted(context).partition : contextPartition(context)),
    schemaVersion: (context) => {
      const state = admittedOf(context);
      // Admitted artifacts pin the exact effective hash; legacy workspaces
      // derive their version from workspace/datasource changes.
      return state ? state.admission.effectiveHash : legacySchemaVersion();
    },
    repositoryFactory: (context) => {
      const state = admittedOf(context);
      if (!state) return legacyRepo;
      return {
        // Inert path, not a model directory; dataSchemaFiles never touches disk.
        localPath: () => '/__ontology_generated_only__',
        dataSchemaFiles: async () => state.admission.files.map((file) => ({ ...file })),
      };
    },
    driverFactory: (context) => {
      const state = admittedOf(context);
      if (state) {
        const id = context.dataSource;
        if (state.sources.has(id)) return { ...state.sources.get(id) };
        if ((id === undefined || id === null || id === 'default') && state.defaultId) {
          return { ...state.sources.get(state.defaultId) };
        }
        throw new Error(DENIED);
      }
      return selectDatasource(datasourceIndex(parseYaml(readFile(datasourceFile))), context, defaultId);
    },
  };
}

module.exports = { configureHybrid, isGovernedShaped, driverConfig };