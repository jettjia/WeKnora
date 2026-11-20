'use strict';

const http = require('node:http');
const https = require('node:https');
const { createHash } = require('node:crypto');
const { driverConfig, identity } = require('./runtime');

const MAX_BYTES = 2 * 1024 * 1024;
const TIMEOUT_MS = 10000;
const HASH = /^[a-f0-9]{64}$/;
const record = (value) => value !== null && typeof value === 'object' && !Array.isArray(value);
const nonempty = (value) => typeof value === 'string' && value.trim().length > 0;
const DENIED = 'Cube admission denied';

function admissionUrl(value) {
  const url = new URL(value);
  if (!['http:', 'https:'].includes(url.protocol) || url.username || url.password || url.hash) {
    throw new Error('Invalid Cube admission URL');
  }
  return url;
}

function postAdmission(url, key, token) {
  return new Promise((resolve, reject) => {
    let settled = false;
    let timer;
    let request;
    const finish = (error, value) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) reject(new Error(DENIED));
      else resolve(value);
    };
    const transport = url.protocol === 'https:' ? https : http;
    const body = JSON.stringify({ token });
    request = transport.request(url, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${key}`,
        'Content-Type': 'application/json',
        'Content-Length': Buffer.byteLength(body),
        Accept: 'application/json',
      },
    }, (response) => {
      // Core HTTP never follows redirects. Explicitly deny every non-200 status.
      if (response.statusCode !== 200 ||
          !/^application\/json(?:\s*;|$)/i.test(response.headers['content-type'] || '') ||
          Number(response.headers['content-length'] || 0) > MAX_BYTES) {
        finish(new Error(DENIED));
        response.destroy();
        request.destroy();
        return;
      }
      const chunks = [];
      let bytes = 0;
      response.on('data', (chunk) => {
        bytes += chunk.length;
        if (bytes > MAX_BYTES) {
          finish(new Error(DENIED));
          response.destroy();
          request.destroy();
        } else chunks.push(chunk);
      });
      response.on('error', () => finish(new Error(DENIED)));
      response.on('aborted', () => finish(new Error(DENIED)));
      response.on('end', () => {
        try { finish(null, JSON.parse(Buffer.concat(chunks).toString('utf8'))); }
        catch { finish(new Error(DENIED)); }
      });
    });
    request.on('error', () => finish(new Error(DENIED)));
    timer = setTimeout(() => {
      finish(new Error(DENIED));
      request.destroy();
    }, TIMEOUT_MS);
    request.end(body);
  });
}

function governedClaims(claims) {
  const sec = identity(claims);
  const now = Math.floor(Date.now() / 1000);
  if (claims.iss !== 'weknora-ontology' || claims.aud !== 'weknora-cube' ||
      !Number.isInteger(claims.iat) || claims.iat < 0 || claims.iat > now + 30 ||
      !Number.isInteger(claims.exp) || claims.exp <= now ||
      claims.exp <= claims.iat || claims.exp - claims.iat > 125 ||
      !nonempty(claims.model_version_id) || claims.model_version_id.length > 256) {
    throw new Error(DENIED);
  }
  const result = { ...sec, iss: claims.iss, aud: claims.aud, iat: claims.iat, exp: claims.exp,
    model_version_id: claims.model_version_id };
  for (const key of ['artifact_id', 'policy_revision', 'binding_revision', 'effective_hash']) {
    if (typeof claims[key] !== 'string' || !HASH.test(claims[key])) throw new Error(DENIED);
    result[key] = claims[key];
  }
  return result;
}

function validateAdmission(payload, claims) {
  if (!record(payload) || payload.runtimeVersion !== '1.8.18' ||
      payload.artifactId !== claims.artifact_id || payload.policyRevision !== claims.policy_revision ||
      payload.bindingRevision !== claims.binding_revision || payload.effectiveHash !== claims.effective_hash ||
      !Array.isArray(payload.files) || payload.files.length < 1 || payload.files.length > 256 ||
      !Array.isArray(payload.datasources) || payload.datasources.length < 1 || payload.datasources.length > 256) {
    throw new Error(DENIED);
  }
  const names = new Set();
  let bytes = 0;
  const files = payload.files.map((file) => {
    if (!record(file) || typeof file.fileName !== 'string' || !/^o_[a-f0-9]{64}\.yml$/.test(file.fileName) ||
        !nonempty(file.content) || names.has(file.fileName)) throw new Error(DENIED);
    names.add(file.fileName);
    bytes += Buffer.byteLength(file.content, 'utf8');
    if (bytes > MAX_BYTES) throw new Error(DENIED);
    return Object.freeze({ fileName: file.fileName, content: file.content });
  });
  const sources = new Map();
  for (const source of payload.datasources) {
    const config = driverConfig(source, { generated: true });
    if (sources.has(source.id)) throw new Error(DENIED);
    sources.set(source.id, config);
  }
  const defaultId = payload.defaultDatasource;
  if (defaultId !== undefined && (typeof defaultId !== 'string' || !sources.has(defaultId))) {
    throw new Error(DENIED);
  }
  // Admitted files and credentials stay in private trusted state, never in the
  // public securityContext that Cube may serialize, log or forward.
  const admission = Object.freeze({
    artifactId: payload.artifactId, policyRevision: payload.policyRevision,
    bindingRevision: payload.bindingRevision, effectiveHash: payload.effectiveHash,
    runtimeVersion: payload.runtimeVersion, files: Object.freeze(files),
    datasources: Object.freeze(payload.datasources.map((source) => Object.freeze({ ...source }))),
    ...(defaultId === undefined ? {} : { defaultDatasource: defaultId }),
  });
  return { admission, sources, defaultId };
}

function configureGoverned(runtime, {
  env, verifyJwt,
  admit = postAdmission,
  runtimeVersion = () => require('@cubejs-backend/server-core/package.json').version,
}) {
  if (!nonempty(env.CUBE_ONTOLOGY_ADMISSION_URL) || !nonempty(env.CUBE_ONTOLOGY_ADMISSION_KEY) ||
      /[\r\n]/.test(env.CUBE_ONTOLOGY_ADMISSION_KEY)) {
    throw new Error('Cube admission URL and key must both be configured');
  }
  const url = admissionUrl(env.CUBE_ONTOLOGY_ADMISSION_URL);
  if (runtimeVersion() !== '1.8.18') throw new Error('Governed Cube requires runtime 1.8.18');
  const trusted = new WeakMap();
  const stateOf = (context) => {
    const state = context && record(context.securityContext) && trusted.get(context.securityContext);
    // Compiler/orchestrator instances retain their first request context in
    // cached callbacks. This is immutable admitted material, not reusable HTTP
    // authentication: every incoming request still passes checkAuth below.
    if (!state) throw new Error(DENIED);
    return state;
  };
  const partition = (context) => stateOf(context).partition;

  return {
    ...runtime,
    checkAuth: async (request, token) => {
      delete request.securityContext;
      try {
        if (!nonempty(token) || Buffer.byteLength(token, 'utf8') > 16384) throw new Error(DENIED);
        const verified = verifyJwt(token, env.CUBEJS_API_SECRET, {
          algorithms: ['HS256'], issuer: 'weknora-ontology', audience: 'weknora-cube',
        });
        const claims = governedClaims(verified);
        // Authentication waits for admission; no identity/cached repo is exposed
        // on a failed, stale, incomplete or unavailable admission response.
        const state = validateAdmission(await admit(url, env.CUBE_ONTOLOGY_ADMISSION_KEY, token), claims);
        if (claims.exp <= Math.floor(Date.now() / 1000)) throw new Error(DENIED);
        const securityContext = Object.freeze({
          ...claims, groups: Object.freeze(['ontology_reader']),
        });
        const partitionHash = createHash('sha256').update(JSON.stringify([
          claims.tenant_id, claims.sub, claims.model_version_id, claims.artifact_id,
          claims.policy_revision, claims.binding_revision, claims.effective_hash, securityContext.groups,
        ])).digest('hex');
        trusted.set(securityContext, { ...state, partition: `ontology_${partitionHash}` });
        request.securityContext = securityContext;
      } catch {
        throw new Error(DENIED);
      }
    },
    contextToGroups: (context) => { stateOf(context); return ['ontology_reader']; },
    contextToAppId: partition,
    contextToOrchestratorId: partition,
    schemaVersion: (context) => stateOf(context).admission.effectiveHash,
    repositoryFactory: (context) => {
      const { admission } = stateOf(context);
      return {
        // Inert path, not a model directory; dataSchemaFiles never touches disk
        // or resolves JS/Python/Jinja dependencies, even when asked to include them.
        localPath: () => '/__ontology_generated_only__',
        dataSchemaFiles: async () => admission.files.map((file) => ({ ...file })),
      };
    },
    driverFactory: (context) => {
      const { sources, defaultId } = stateOf(context);
      const id = context.dataSource;
      if (sources.has(id)) return { ...sources.get(id) };
      if ((id === undefined || id === null || id === 'default') && defaultId) {
        return { ...sources.get(defaultId) };
      }
      throw new Error(DENIED);
    },
  };
}

module.exports = { configureGoverned, postAdmission, validateAdmission, governedClaims };
