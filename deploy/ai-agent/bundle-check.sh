#!/usr/bin/env bash
# Validate the self-contained AI-AGENT deployment package before upload.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

required=(
  docker-compose.yml
  docker-compose.cube.yml
  docker-compose.ontology.yml
  docker-compose.qdrant-override.yml
  .env.ai-agent
  .env.docker.ai-agent
  .env.local.ai-agent
  gen-env.sh
  images.txt
  config/config.yaml
  deploy/cube/cube.js
  deploy/cube/runtime.js
  deploy/cube/runtime-ontology.js
  deploy/cube/runtime-hybrid.js
  deploy/cube/workspace/datasources.yaml
  deploy/ontology/ops/backup.sh
  deploy/ontology/ops/restore.sh
  deploy/ontology/ops/check.sh
  deploy/ontology/ops/canary.py
)

for file in "${required[@]}"; do
  if [[ ! -s "$file" ]]; then
    echo "FAIL missing/empty: $file" >&2
    exit 1
  fi
done

if grep -q 'legacySchemaVersion' deploy/cube/runtime-hybrid.js; then
  echo "OK Cube legacy schema invalidation present"
else
  echo "FAIL stale runtime-hybrid.js; run sync-from-repo.sh" >&2
  exit 1
fi

if [[ -f .env ]]; then
  if grep -R 'CHANGE_ME__' .env .env.local .env.docker >/dev/null 2>&1; then
    echo "FAIL generated env still contains CHANGE_ME placeholders" >&2
    exit 1
  fi
  aes_len=$(grep '^SYSTEM_AES_KEY=' .env | cut -d= -f2- | tr -d '\n' | wc -c)
  if [[ "$aes_len" -ne 32 ]]; then
    echo "FAIL SYSTEM_AES_KEY length is $aes_len, expected 32" >&2
    exit 1
  fi
  cube_secret=$(grep '^CUBEJS_API_SECRET=' .env | cut -d= -f2-)
  ontology_cube_secret=$(grep '^ONTOLOGY_CUBE_API_SECRET=' .env | cut -d= -f2-)
  jwt_secret=$(grep '^CUBE_ONTOLOGY_JWT_SECRET=' .env | cut -d= -f2-)
  if [[ "$cube_secret" != "$ontology_cube_secret" || "$cube_secret" != "$jwt_secret" ]]; then
    echo "FAIL Cube JWT secret chain mismatch" >&2
    exit 1
  fi
  if ! grep -q '^CUBE_ONTOLOGY_HYBRID=true' .env || \
     ! grep -q '^CUBE_ONTOLOGY_ADMISSION_URL=' .env || \
     ! grep -q '^CUBE_ONTOLOGY_ADMISSION_KEY=' .env; then
    echo "FAIL Cube hybrid admission settings missing from .env" >&2
    exit 1
  fi
else
  echo "WARN .env not generated yet; run gen-env.sh before deployment"
fi

docker compose \
  -f docker-compose.yml \
  -f docker-compose.cube.yml \
  -f docker-compose.ontology.yml \
  -f docker-compose.qdrant-override.yml \
  ${COMPOSE_PROFILE_ARGS:-} \
  --env-file .env --env-file .env.local --env-file .env.docker \
  config >/dev/null

echo "PASS AI-AGENT bundle is structurally complete"
