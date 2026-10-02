-- 000010: 行动绑定配置(批次A2)——api=接口配置(URL/方法/六种认证,密钥 AES-GCM 加密)
-- mcp=MCP 服务与工具。authData 明文永不落库(整体封装为 authDataEnc),读路径统一剥离。
ALTER TABLE ontology_actions ADD COLUMN IF NOT EXISTS binding_config JSONB;
