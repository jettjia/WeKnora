"""Wire contracts shared with internal/ontology/projection_types.go."""
import hashlib
import json
import re
from uuid import UUID

from pydantic import BaseModel, ConfigDict, Field, StrictInt, StrictStr, field_validator

MAX_BODY = 16 * 1024 * 1024
MAX_DOMAINS = 256
MAX_TRIPLES = 100_000
MAX_QUERY = 16 * 1024
MAX_RESULTS = 200
MAX_VALUE = 16 * 1024
MAX_ALIGN_ENTITIES = 256
MAX_ALIGN_RESULTS = 256
MAX_IPC = 8 * 1024 * 1024
CAPABILITY = "published_projection_v1"


class AlignmentEntity(BaseModel):
    model_config = ConfigDict(extra="forbid")

    id: StrictStr = Field(min_length=1, max_length=128)
    name: StrictStr = Field(default="", max_length=256)
    type: StrictStr = Field(default="", max_length=128)
    properties: dict[StrictStr, StrictStr] = Field(default_factory=dict)
    relationships: list[StrictStr] = Field(default_factory=list)
    embedding: list[float] = Field(default_factory=list)

    @field_validator("properties")
    @classmethod
    def bounded_properties(cls, value):
        if len(value) > 128:
            raise ValueError("too many alignment properties")
        for key, val in value.items():
            if len(key) > 128 or len(val) > 255:
                raise ValueError("alignment property is too large")
        return value

    @field_validator("relationships")
    @classmethod
    def bounded_relationships(cls, value):
        if len(value) > 128 or any(len(item) > 512 for item in value):
            raise ValueError("alignment relationships exceed budget")
        return value

    @field_validator("embedding")
    @classmethod
    def bounded_embedding(cls, value):
        if len(value) > 768 or not all(abs(item) <= 1e12 for item in value):
            raise ValueError("alignment embedding is invalid or too large")
        return value


class AlignmentRequest(BaseModel):
    model_config = ConfigDict(extra="forbid")

    threshold: float = Field(default=0.85, ge=0.0, le=1.0)
    entities: list[AlignmentEntity] = Field(min_length=2, max_length=MAX_ALIGN_ENTITIES)


def compact(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":"), allow_nan=False)


def valid_key(value):
    if not re.fullmatch(r"weknora-published-[0-9]{1,20}", value):
        raise ValueError("invalid published key")
    if not 0 < int(value.rsplit("-", 1)[1]) <= 2**64 - 1:
        raise ValueError("invalid tenant id")
    return value


def valid_uuid(value):
    if not re.fullmatch(r"[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}", value):
        raise ValueError("expected UUID string")
    UUID(value)
    return value


class WireModel(BaseModel):
    model_config = ConfigDict(extra="forbid")

    @field_validator("*")
    def utf8_strings(cls, value):
        if isinstance(value, str):
            try:
                value.encode("utf-8")
            except UnicodeEncodeError:
                raise ValueError("Strings must be valid UTF-8") from None
        return value


class Receipt(WireModel):
    key: StrictStr
    generation: StrictInt
    versionId: StrictStr
    version: StrictStr = Field(..., min_length=1, max_length=256)
    snapshotHash: StrictStr
    payloadHash: StrictStr

    _key = field_validator("key")(valid_key)
    _uuid = field_validator("versionId")(valid_uuid)

    @field_validator("generation")
    def generation_range(cls, value):
        if not 0 < value <= 2**63 - 1:
            raise ValueError("generation must be positive int64")
        return value

    @field_validator("snapshotHash")
    def snapshot_hash(cls, value):
        if not re.fullmatch(r"snap2_[0-9a-f]{24}", value):
            raise ValueError("invalid snapshot hash")
        return value

    @field_validator("payloadHash")
    def payload_hash(cls, value):
        if not re.fullmatch(r"[0-9a-f]{64}", value):
            raise ValueError("invalid payload hash")
        return value


class Domain(WireModel):
    domainId: StrictStr
    schemaTtl: StrictStr
    vocabTtl: StrictStr
    shapesTtl: StrictStr

    _uuid = field_validator("domainId")(valid_uuid)


class ProjectionPackage(Receipt):
    domains: list[Domain] = Field(..., max_length=MAX_DOMAINS)

    @field_validator("domains")
    def unique_domains(cls, domains):
        if len({d.domainId.lower() for d in domains}) != len(domains):
            raise ValueError("duplicate domainId")
        return domains

    def receipt(self):
        return {name: getattr(self, name) for name in Receipt.model_fields}

    def computed_hash(self):
        rows = [[d.domainId, d.schemaTtl, d.vocabTtl, d.shapesTtl] for d in self.domains]
        return hashlib.sha256(compact(rows).encode("utf-8")).hexdigest()


class PublishedQuery(Receipt):
    domainId: StrictStr
    query: StrictStr = Field(..., min_length=1)

    _uuid = field_validator("domainId")(valid_uuid)

    @field_validator("query")
    def query_size(cls, value):
        if len(value.encode("utf-8")) > MAX_QUERY:
            raise ValueError("query exceeds 16 KiB")
        return value

    def receipt(self):
        return {name: getattr(self, name) for name in Receipt.model_fields}


class WorkspaceValidation(WireModel):
    schemaTtl: StrictStr
    shapesTtl: StrictStr
    dataTtl: StrictStr = ""
