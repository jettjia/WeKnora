# WeKnora Ontology JSON Schema

本体建模中心核心数据模型的 JSON Schema 定义，用于：

- **API 校验**：请求/响应的结构验证
- **LLM 辅助建模**：为 AI 提供完整的数据模型定义
- **前端类型生成**：自动生成 TypeScript 类型定义
- **文档生成**：自动生成交互式 API 文档

## Schema 列表

| Schema | 说明 | 对应 Go 结构 |
|--------|------|-------------|
| `domain.json` | 业务域 | `Domain` |
| `object.json` | 业务对象（owl:Class） | `Object` |
| `attribute.json` | 对象属性（owl:DataProperty） | `Attribute` |
| `relation.json` | 对象关系（owl:ObjectProperty） | `Relation` |
| `vocabulary.json` | 词表（skos:ConceptScheme） | `Vocabulary` |
| `action.json` | 动作（业务操作） | `Action` |

## 使用示例

### API 校验（Go）

```go
import "github.com/xeipuuv/gojsonschema"

schema, _ := gojsonschema.NewReferenceLoader("file://schemas/domain.json")
document, _ := gojsonschema.NewStringLoader(requestBody)
result, _ := gojsonschema.Validate(schema, document)
if !result.Valid() {
    // 处理校验错误
}
```

### LLM 辅助建模（Prompt）

```
请根据以下 JSON Schema 创建一个新的业务域：
[schemas/domain.json 内容]

要求：
- name: 供应链域
- description: 管理供应商、采购、库存等业务对象
- status: active
```

### TypeScript 类型生成

```bash
# 使用 quicktype 生成 TypeScript 类型
npx quicktype -s schema schemas/domain.json -o src/types/domain.ts
```

## 数据模型关系

```
Domain (1) ──< (N) Object
  │                  │
  │                  ├──< (N) Attribute
  │                  │
  │                  └──< (N) Relation (from/to)
  │
  ├──< (N) Vocabulary
  │         │
  │         └──< (N) VocabularyTerm
  │
  └──< (N) Action ──> Object (target)
```

## 版本

- Schema 版本：1.0.0
- 对应 WeKnora 版本：v0.x
- 最后更新：2026-10-22
