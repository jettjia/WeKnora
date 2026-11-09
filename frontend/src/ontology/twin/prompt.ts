/**
 * Builds the task brief sent to the WeKnora agent for one twin generation run.
 *
 * The brief is deliberately explicit about the artifact contract: the agent
 * must query the ontology, use the selected skills, write one self-contained
 * HTML file, embed a Scene Spec with the exact scene/domain ids, and read
 * window.__TWIN_DATA__ instead of hard-coding business data.
 */
export function buildTwinScenePrompt(params: {
  sceneId: string
  sceneTitle: string
  domainId: string
  domainName: string
  skills: string[]
  userIntent: string
  mode: 'spec' | 'html'
}): string {
  const skills = params.skills.length ? params.skills.join('、') : '未选择（仅使用智能体已启用的能力）'
  const specRequirement = params.mode === 'spec'
    ? `4. 必须在 HTML 中嵌入 Scene Spec：
   <script type="application/json" id="twin-spec">{ ... }</script>
   - schemaVersion 固定为 "1.0"。
   - scene.id 必须为 "${params.sceneId}"，scene.domainId 必须为 "${params.domainId}"。
   - scene.name 使用 "${params.sceneTitle}"。
   - sections 仅使用：kpi-grid / status-board / relation-topology / alarm-list / instance-table / trend-chart / distribution-chart / text-note。
   - 区块硬性约束：status-board 必须带 statusAttr；relation-topology 必须带 rootObject 和至少一个 relation；trend-chart 必须是 metric_series 且带 window（如 7d）；distribution-chart 必须是 object_set 且带 groupBy（真实属性名）；alarm-list / instance-table 必须是 object_set 且带 object。
   - bindings 只引用真实对象、属性、关系、指标；指标引用写成 metric:<指标名>。
   - permissions.view.mode 固定为 "domain_grant"。
   - renderer 固定为 {"name":"twin-renderer","version":"1.0.0"}。
   - theme.designSystem 默认为 "industrial-light"：页面底色 #f7f8fa、卡片 #ffffff、正文 #1f2329，与 WeKnora 默认主题一致；仅当用户明确要求深色时改用 "industrial-dark"。
   - dataPolicies 的 refresh/intervalSeconds 不早于 5 秒，maxRowsPerSection 不超过 500。
   - 示例骨架：
     {"schemaVersion":"1.0","scene":{"id":"${params.sceneId}","name":"${params.sceneTitle}","domainId":"${params.domainId}"},"layout":{"type":"grid","columns":12},"sections":[{"id":"kpi","type":"kpi-grid","span":12,"height":2,"bindings":[{"id":"m1","kind":"metric","ref":"metric:<真实指标>"}]}],"dataPolicies":{"refresh":{"mode":"interval","intervalSeconds":30},"maxRowsPerSection":500,"masking":{"policy":"field-level","smallCellSuppression":5},"staleAfterSeconds":120},"permissions":{"view":{"mode":"domain_grant"}},"renderer":{"name":"twin-renderer","version":"1.0.0"},"theme":{"designSystem":"industrial-light"}}`
    : `4. 本次为自由 HTML 模式：仍建议嵌入 Scene Spec；若无法生成，至少输出完整 HTML。自由 HTML 版本发布需要管理员审批。`

  return `你是「AI 数字孪生」场景生成 Agent。请为业务域「${params.domainName}」生成一个可评审、可发布的孪生场景。

场景：${params.sceneTitle}
sceneId：${params.sceneId}
domainId：${params.domainId}
生成模式：${params.mode === 'spec' ? '受控编排（Spec 为源）' : '自由 HTML（管理员审批）'}
用户意图：${params.userIntent}

执行要求：
1. 先使用 kg_search / kg_query_sql / kg_get_subgraph 等只读工具确认该域已发布的对象、属性、关系、指标；禁止编造不存在的对象或数值。
2. 本次选中的 Skills：${skills}。使用前先读取对应 SKILL.md，按 Skill 的说明执行；不要调用未选中的 Skill。
3. 产物：在 /workspace/output/index.html 写入一个完整、自包含的 HTML5 文档。CSS/JS 内联，图片用 data: URI；禁止外部 CDN、外链字体、外链脚本。视觉默认使用浅色工作台（背景 #f7f8fa、卡片白底、正文深色、强调色可见），除非用户明确要求深色；不要使用纯黑大底。
${specRequirement}
5. 页面数据只从 window.__TWIN_DATA__ 读取；缺失时显示空态或“暂无数据”，不要在 HTML 里写死真实业务数据。
6. 禁止 fetch / XMLHttpRequest / WebSocket / EventSource / 表单 / iframe / object / embed / 顶层导航 / 外链；不要嵌入真实业务数据。
7. 写完后检查文件存在、大小合理、无外链，并简要报告产物路径与数据来源。`
}