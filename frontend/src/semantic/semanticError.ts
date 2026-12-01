function pickErrorMessage(error: unknown): string {
  if (!error) return ''
  if (typeof error === 'string') return error
  const value = error as any
  const responseData = value?.response?.data
  const candidates = [
    value?.message,
    typeof value?.error === 'string' ? value.error : '',
    value?.error?.message,
    responseData?.message,
    typeof responseData?.error === 'string' ? responseData.error : '',
    responseData?.error?.message,
    typeof responseData === 'string' ? responseData : '',
  ]
  return candidates.find(item => typeof item === 'string' && item.trim())?.trim() || ''
}

/** Turn common semantic-module / Cube errors into actionable Chinese text. */
export function humanizeSemanticError(raw: string): string {
  const text = (raw || '').trim()
  if (!text) return ''

  let match = text.match(/^(dimension|measure) name "([^"]+)" is invalid$/i)
  if (match) {
    const kind = match[1].toLowerCase() === 'dimension' ? '维度标识' : '指标标识'
    return `${kind}「${match[2]}」不合法：只能使用小写英文字母、数字和下划线，并以小写字母开头。`
  }
  match = text.match(/^(dimension|measure) (.+) is missing its type$/i)
  if (match) {
    const kind = match[1].toLowerCase() === 'dimension' ? '维度' : '指标'
    return `${kind}「${match[2].trim()}」缺少类型，请选择 string / number / time / boolean 或相应聚合类型。`
  }
  if (/^cube must provide sql/i.test(text)) return '模型缺少 SQL 查询。请填写来源表或 SELECT 语句。'
  if (/^cube must specify data_source/i.test(text)) return '模型缺少数据源。请选择并绑定一个数据源。'
  if (/^YAML parse failed/i.test(text)) return `YAML 格式错误：${text.replace(/^YAML parse failed:\s*/i, '')}`
  if (/^YAML defines no cube or view/i.test(text)) return 'YAML 中没有定义 cube 或 view。'
  if (/^a model file may define only one cube or view/i.test(text)) return '一个模型文件只能定义一个 cube 或 view。'
  if (/^YAML has no unique primary object/i.test(text)) return 'YAML 中必须且只能有一个 cube 或 view。'
  if (/^join name ".+" is invalid/i.test(text)) return '关联标识不合法：只能使用小写英文字母、数字和下划线，并以小写字母开头。'
  if (/is missing its sql condition/i.test(text)) return `关联缺少 SQL 条件：${text}`
  if (/is missing its relationship/i.test(text)) return `关联缺少关系类型：${text}`
  if (/relationship ".+" is invalid/i.test(text)) return `关联关系类型不合法：${text}`
  if (/references model .+ which does not exist or is not published/i.test(text)) return `关联的目标模型不存在或尚未发布：${text}`
  if (/^data source not found/i.test(text)) return '模型绑定的数据源不存在或已被删除，请重新选择数据源。'
  if (/not found in the connected database/i.test(text)) return `源表中找不到目标表，请确认 schema 和表名：${text}`
  if (/model is not published/i.test(text)) return '模型尚未发布，请先发布后再预览。'
  if (/already exists in this workspace|在本空间已存在/i.test(text)) return text
  if (/Duplicate datasource ID/i.test(text)) return 'Cube 检测到重复的数据源标识，请重新同步或发布数据源配置。'
  if (/compile poll timeout/i.test(text)) return '发布后等待 Cube 编译超时。请检查字段定义、SQL、数据源连接和 Cube 服务；失败模型文件已自动撤下。'
  if (/cube not configured|CUBE_API_URL|CUBEJS_API_SECRET/i.test(text)) return 'Cube 服务未配置或不可用，请检查 CUBE_API_URL 和 CUBEJS_API_SECRET。'
  if (/unpublish not confirmed/i.test(text)) return `下线尚未被 Cube 确认：${text}`
  if (/only the creator or an admin/i.test(text)) return '只有模型创建者或管理员可以执行该操作。'
  return text
}

export function semanticErrorText(error: unknown, fallback: string): string {
  return humanizeSemanticError(pickErrorMessage(error)) || fallback
}
