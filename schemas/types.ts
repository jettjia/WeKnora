/**
 * WeKnora Ontology TypeScript Types
 * 自动生成自 JSON Schema（可使用 quicktype 重新生成）
 */

// Domain 业务域
export interface Domain {
  id?: string;
  tenantId: number;
  name: string;
  iri?: string;
  description?: string;
  status?: "draft" | "active" | "archived";
  audience?: string;
  ownerName?: string;
  skillDoc?: string;
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

// Object 业务对象
export interface OntologyObject {
  id?: string;
  tenantId: number;
  domainId: string;
  name: string;
  alias?: string;
  parentId?: string;
  group?: string;
  description?: string;
  status?: "draft" | "published" | "deprecated";
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

// Attribute 对象属性
export interface Attribute {
  id?: string;
  tenantId: number;
  objectId: string;
  name: string;
  type?: "string" | "integer" | "float" | "boolean" | "date" | "datetime" | "enum" | "json";
  required?: boolean;
  bind?: string;
  mask?: "" | "mask" | "hash";
  vocabId?: string;
  note?: string;
  sortOrder?: number;
  createdAt?: string;
  updatedAt?: string;
}

// Relation 对象关系
export interface Relation {
  id?: string;
  tenantId: number;
  domainId: string;
  name: string;
  fromObjectId: string;
  toObjectId: string;
  cardinality?: "1:1" | "1:N" | "N:1" | "N:M";
  viaType?: "foreign_key" | "junction_table" | "semantic" | "";
  viaNote?: string;
  description?: string;
  status?: "draft" | "published" | "deprecated";
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

// Vocabulary 词表
export interface Vocabulary {
  id?: string;
  tenantId: number;
  domainId: string;
  name: string;
  iri?: string;
  purpose?: string;
  usedBy?: string[];
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

// VocabularyTerm 词表术语
export interface VocabularyTerm {
  id?: string;
  vocabularyId: string;
  label: string;
  parentId?: string;
  iri?: string;
}

// Action 动作
export interface Action {
  id?: string;
  tenantId: number;
  domainId: string;
  name: string;
  targetObjectId: string;
  targetType?: "connection" | "api" | "task";
  binding?: "rules" | "api" | "manual";
  bindingConfig?: Record<string, any>;
  paramsSchema?: Record<string, any>;
  conditions?: Record<string, any>;
  risk?: "low" | "medium" | "high" | "critical";
  impact?: string;
  riskTypeId?: string;
  approvalRequired?: boolean;
  identity?: string;
  description?: string;
  status?: "draft" | "published" | "deprecated";
  lastRunAt?: string | null;
  createdBy?: string;
  createdAt?: string;
  updatedAt?: string;
}

// SearchHit 搜索结果
export interface SearchHit {
  kind: "对象" | "属性" | "关系";
  domainId: string;
  domainName: string;
  object: string;
  name: string;
  detail: string;
  attributes?: HitAttr[];
  keywords?: string[];
}

export interface HitAttr {
  name: string;
  type: string;
  required: boolean;
  bind?: string;
  mask?: string;
}

// QueryResult 查询结果
export interface QueryResult {
  columns: string[];
  rows: Record<string, any>[];
  rowCount: number;
  duration: number;
  trace?: QueryTrace;
}

export interface QueryTrace {
  object: string;
  binding: string;
  sql: string;
  filters: Record<string, string>;
  limit: number;
}
