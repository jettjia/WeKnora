#!/usr/bin/env node
import { mkdir, writeFile } from 'node:fs/promises'
import { resolve, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'
import { chromium } from 'playwright-core'

const here = dirname(fileURLToPath(import.meta.url))
const frontend = resolve(here, '../..')
const repo = resolve(frontend, '..')
const manifestPath = resolve(repo, 'deploy/ontology/demo-datasets/equipment-maintenance/acceptance-full.json')
const origin = process.env.WEKNORA_UI_ORIGIN || 'http://127.0.0.1:5173'
const userEmail = process.env.WEKNORA_USER
const userPassword = process.env.WEKNORA_PASSWORD
const tenantName = process.env.WEKNORA_TENANT_NAME || '明鸿·华东空间'
const tenantId = process.env.WEKNORA_TENANT_ID || '10001'
const agentName = process.env.WEKNORA_AGENT_NAME || '设备维保助手'
const outputDir = resolve(process.env.WEKNORA_E2E_OUTPUT || resolve(repo, 'test-results/equipment-maintenance'), new Date().toISOString().replace(/[:.]/g, '-'))

const args = new Map(process.argv.slice(2).map((arg) => {
  const match = arg.match(/^--([^=]+)=(.*)$/)
  return match ? [match[1], match[2]] : [arg.slice(2), '']
}))
const phase = args.get('phase') || 'chat'
const only = args.get('only') ? args.get('only').split(',') : null
const repeatCount = Math.max(1, Number.parseInt(args.get('repeat') || '1', 10))

if (!userEmail || !userPassword) {
  console.error('Set WEKNORA_USER and WEKNORA_PASSWORD before running this UI e2e test.')
  process.exit(2)
}
if (!['chat', 'pages', 'all'].includes(phase)) {
  console.error(`Unknown --phase=${phase}; use chat, pages, or all`)
  process.exit(2)
}

await mkdir(outputDir, { recursive: true })
const manifest = JSON.parse(await (await import('node:fs/promises')).readFile(manifestPath, 'utf8'))
const consoleIssues = []

const log = (message) => console.log(`[${new Date().toISOString()}] ${message}`)

async function attachBrowserDiagnostics(page) {
  page.on('console', (message) => {
    if (message.type() === 'error' || message.type() === 'warning') {
      consoleIssues.push({ page: page.url(), type: message.type(), text: message.text() })
    }
  })
  page.on('pageerror', error => consoleIssues.push({ page: page.url(), type: 'pageerror', text: error.message }))
  page.on('requestfailed', request => {
    if (!request.url().includes('hot-update') && request.failure()?.errorText !== 'net::ERR_ABORTED') {
      consoleIssues.push({ page: page.url(), type: 'requestfailed', text: `${request.method()} ${request.url()} ${request.failure()?.errorText}` })
    }
  })
}

async function closeGuide(page) {
  // The welcome and contextual onboarding guides can mount after a route or
  // agent selection. Do not treat a single absent frame as completion.
  let absentCount = 0
  for (let attempt = 0; attempt < 20; attempt++) {
    const skipButton = page.getByRole('button', { name: /^跳过(引导)?$/ }).first()
    try {
      await skipButton.waitFor({ state: 'visible', timeout: 300 })
      await skipButton.click()
      await page.locator('.guide:visible').first().waitFor({ state: 'hidden', timeout: 3000 })
    } catch {}
    const guidePresent = await page.locator('.guide:visible').count() > 0
    absentCount = guidePresent ? 0 : absentCount + 1
    if (absentCount >= 4) break
    await page.waitForTimeout(500)
  }
}
async function login(page) {
  log('login through the real UI')
  await page.goto(`${origin}/login`, { waitUntil: 'domcontentloaded' })
  await page.locator('input[autocomplete="email"]').waitFor({ state: 'visible', timeout: 30000 })
  await page.locator('input[autocomplete="email"]').fill(userEmail)
  await page.locator('input[autocomplete="current-password"]').fill(userPassword)
  await page.locator('button.submit-button').click()
  await page.waitForURL(url => !url.pathname.startsWith('/login'), { timeout: 30000 })
  await page.goto(`${origin}/platform/creatChat`, { waitUntil: 'domcontentloaded' })
  await closeGuide(page)
}

async function switchTenant(page) {
  const currentName = await page.locator('.user-tenant-name, .tenant-trigger .tenant-name').first().innerText({ timeout: 30000 }).catch(() => '')
  if (currentName.includes(tenantName)) {
    log(`already in tenant ${tenantName}`)
    return
  }
  const sidebarSelector = page.locator('.tenant-trigger').first()
  if (await sidebarSelector.count()) {
    log(`switch to tenant ${tenantId} through the sidebar selector`)
    await sidebarSelector.click()
  } else {
    log(`switch to tenant ${tenantId} through the user menu`)
    await page.locator('.user-button').first().waitFor({ state: 'visible', timeout: 30000 })
    await page.locator('.user-button').first().click()
    const tenantPanel = page.locator('.dropdown-tenant-panel').first()
    await tenantPanel.waitFor({ state: 'visible', timeout: 10000 })
    await tenantPanel.hover()
  }
  if (await page.locator('.tenant-dropdown').count()) {
    const search = page.locator('.tenant-dropdown .search-input')
    await search.waitFor({ state: 'visible', timeout: 10000 })
    await search.fill(tenantId)
    const target = page.locator('.tenant-dropdown .tenant-item').filter({ hasText: tenantId })
    await target.first().waitFor({ state: 'visible', timeout: 15000 })
    await target.first().click()
  } else {
    const target = page.locator('.tenant-submenu-item').filter({ hasText: tenantName })
    await target.first().waitFor({ state: 'visible', timeout: 15000 })
    await target.first().click()
  }
  await page.waitForLoadState('domcontentloaded')
  await page.locator('.tenant-trigger .tenant-name').filter({ hasText: tenantName }).first()
    .waitFor({ state: 'visible', timeout: 30000 })
  await closeGuide(page)
  const selected = await page.evaluate(() => localStorage.getItem('weknora_selected_tenant_id'))
  if (selected !== tenantId) throw new Error(`Tenant switch was not persisted: ${selected}`)
}

async function selectAgent(page) {
  await closeGuide(page)
  const modeButton = page.locator('.agent-mode-btn').first()
  await modeButton.waitFor({ state: 'visible', timeout: 30000 })
  const modeText = normalize(await modeButton.innerText())
  if (modeText.includes(agentName)) {
    await page.getByPlaceholder('输入问题或描述任务…').first().waitFor({ state: 'visible', timeout: 30000 })
    return
  }
  if (!modeText.includes('快速问答')) throw new Error(`unexpected agent mode button: ${modeText}`)
  await modeButton.click()
  const option = page.locator('.agent-option-name').filter({ hasText: agentName }).first()
  await option.waitFor({ state: 'visible', timeout: 30000 })
  await option.click()
  await page.waitForTimeout(400)
  await closeGuide(page)
  await page.getByPlaceholder('输入问题或描述任务…').first().waitFor({ state: 'visible', timeout: 30000 })
}

async function authHeaders(page) {
  const values = await page.evaluate(() => ({
    token: localStorage.getItem('weknora_token') || '',
    tenant: localStorage.getItem('weknora_selected_tenant_id') || '',
  }))
  const token = values.token.replace(/^Bearer\s+/i, '')
  return {
    Authorization: `Bearer ${token}`,
    ...(values.tenant ? { 'X-Tenant-ID': values.tenant } : {}),
  }
}

async function loadMessages(page, sessionId) {
  const response = await fetch(`${origin}/api/v1/messages/${sessionId}/load?limit=50`, {
    headers: await authHeaders(page),
  })
  if (!response.ok) throw new Error(`message load failed: HTTP ${response.status}`)
  const payload = await response.json()
  return Array.isArray(payload) ? payload : payload.data || payload.messages || []
}

async function sendFromUi(page, question) {
  const input = page.getByPlaceholder('输入问题或描述任务…').first()
  await input.fill(question)
  await page.locator('button[aria-label="发送"]').first().click()
}

async function waitForNewAssistant(page, sessionId, baselineIds, timeoutMs) {
  const started = Date.now()
  let lastMessage = null
  while (Date.now() - started <= timeoutMs) {
    await page.waitForTimeout(2000)
    const messages = await loadMessages(page, sessionId)
    const assistants = messages.filter(message => message.role === 'assistant' && !baselineIds.has(message.id))
    const candidates = assistants.filter(message => message.is_completed)
    if (candidates.length > 0) {
      lastMessage = candidates[candidates.length - 1]
      return { message: lastMessage, elapsedMs: Date.now() - started }
    }
    const mightStillRun = assistants.some(message => !message.is_completed)
    const generationEnded = await page.locator('button.stop-btn, button[aria-label="停止生成"]').count() === 0
    if (!mightStillRun && generationEnded && candidates.length === assistants.length && assistants.length > 0) {
      lastMessage = assistants[assistants.length - 1]
      return { message: lastMessage, elapsedMs: Date.now() - started }
    }
  }
  throw new Error(`timed out after ${timeoutMs}ms waiting for a completed assistant message`)
}

function collectTools(message) {
  const tools = []
  for (const step of message.agent_steps || []) {
    for (const call of step.tool_calls || []) {
      const rawResult = call.result ?? call.output ?? call.tool_data ?? ''
      const payload = rawResult?.output ?? rawResult?.data?.json ?? rawResult
      tools.push({
        name: call.name || call.tool_name || '',
        output: typeof payload === 'string' ? payload : JSON.stringify(payload, null, 2),
      })
    }
  }
  return tools
}

function normalize(value) {
  return String(value ?? '').replace(/\r/g, '').replace(/\s+/g, ' ').trim()
}

function checkExpectation(expect, answer, tools, message, uiAnswer) {
  const errors = []
  const names = tools.map(tool => tool.name).filter(Boolean)
  const uniqueNames = [...new Set(names)]
  const toolText = tools.map(tool => tool.output).join('\n')
  const answerText = normalize(uiAnswer || message.content || answer)

  for (const required of expect.tools_required || []) {
    if (!uniqueNames.includes(required)) errors.push(`required tool ${required} not found (found: ${uniqueNames.join(',') || 'none'})`)
  }
  if (expect.tools_required_any?.length && !expect.tools_required_any.some(tool => uniqueNames.includes(tool))) {
    errors.push(`none of required tools ${expect.tools_required_any.join(',')} found (found: ${uniqueNames.join(',') || 'none'})`)
  }
  for (const forbidden of expect.tools_forbidden || []) {
    if (uniqueNames.includes(forbidden)) errors.push(`forbidden tool ${forbidden} was called`)
  }
  if (expect.query_executor && !toolText.includes(`"executor":"${expect.query_executor}"`) && !toolText.includes(`"source":"${expect.query_executor}"`)) {
    errors.push(`query executor ${expect.query_executor} not found in tool output`)
  }
  for (const expected of expect.tool_text_contains || []) {
    if (!toolText.includes(expected)) errors.push(`tool output missing ${JSON.stringify(expected)}`)
  }
  for (const expected of expect.answer_contains_all || []) {
    if (!answerText.includes(normalize(expected))) errors.push(`UI answer missing ${JSON.stringify(expected)}`)
  }
  if (expect.answer_numbers?.length) {
    const actualNumbers = (answerText.match(/\d+(?:\.\d+)?/g) || []).map(String)
    for (const expected of expect.answer_numbers) {
      if (!actualNumbers.includes(expected)) errors.push(`UI answer does not contain number ${expected}`)
    }
  }
  if (expect.citation_required) {
    const references = message.knowledge_references || []
    if (references.length === 0) errors.push('citation_required but knowledge_references is empty')
    const compound = normalize(JSON.stringify(references))
    if (expect.citation_title_any?.length && !expect.citation_title_any.some(title => compound.includes(normalize(title)))) {
      errors.push(`citation title not found: ${expect.citation_title_any.join(',')}`)
    }
  }
  return errors
}

async function readFinalUiAnswer(page) {
  const answers = page.locator('.answer-content.markdown-content')
  await answers.last().waitFor({ state: 'visible', timeout: 30000 })
  let previous = ''
  let stableCount = 0
  // The UI completes after the API sets is_completed: server state is final
  // while the displayed text may still be in its stable render/type pass.
  for (let attempt = 0; attempt < 90; attempt++) {
    const count = await answers.count()
    const current = await answers.nth(count - 1).innerText({ timeout: 10000 })
    if (current && current === previous) {
      stableCount++
      if (stableCount >= 6) return current
    } else {
      stableCount = 0
    }
    previous = current
    await page.waitForTimeout(500)
  }
  throw new Error('final answer text did not stabilize in UI')
}

async function openCitationPanel(page) {
  const headers = page.locator('.refer_header')
  const count = await headers.count()
  if (count === 0) return false
  await headers.nth(count - 1).click()
  await page.waitForTimeout(500)
  return true
}

async function runChatSuite(page, runOutputDir, repeatIndex) {
  const results = []
  const manifestScenarios = [...manifest.scenarios]
  if (only) {
    const selected = manifestScenarios.filter(scenario => only.includes(scenario.id))
    if (selected.length !== only.length) throw new Error(`Unknown --only scenario(s): ${only.join(',')}`)
  }
  const scenarios = only ? manifestScenarios.filter(scenario => only.includes(scenario.id)) : manifestScenarios
  const actionIdBase = process.env.WEKNORA_ACTION_ID || `WO-UI-20261130-${String(Date.now()).slice(-6)}`
  const actionId = repeatIndex > 1 ? `${actionIdBase}-r${repeatIndex}` : `${actionIdBase}`

  for (const scenario of scenarios) {
    log(`scenario ${scenario.id} repeat ${repeatIndex}: start`)
    await page.goto(`${origin}/platform/creatChat`, { waitUntil: 'domcontentloaded' })
    await closeGuide(page)
    await selectAgent(page)
    const rounds = [{ id: scenario.id, question: scenario.question, expect: scenario.expect },
      ...(scenario.followups || []).map((followup, index) => ({ id: `${scenario.id}-${index + 1}`, ...followup }))]

    for (const [roundIndex, originalRound] of rounds.entries()) {
      const round = { ...originalRound }
      if (scenario.id === 'create-work-order-action-full') {
        round.question = round.question.replaceAll('WO-E2E-20261127-001', actionId)
        round.expect = { ...round.expect }
        round.expect.answer_contains_all = (round.expect.answer_contains_all || []).map(value => value.replaceAll('WO-E2E-20261127-001', actionId))
      }
      const baseline = roundIndex === 0 ? new Set() : new Set((await loadMessages(page, page.url().match(/\/platform\/chat\/([^/?#]+)/)?.[1] || '')).map(message => message.id))
      await sendFromUi(page, round.question)
      await page.waitForURL(/\/platform\/chat\//, { timeout: 15000 })
      const sessionId = page.url().match(/\/platform\/chat\/([^/?#]+)/)?.[1]
      if (!sessionId) throw new Error(`no session URL after sending ${round.id}`)
      const timeoutMs = (round.expect.max_seconds || 240) * 1000
      const { message, elapsedMs } = await waitForNewAssistant(page, sessionId, baseline, timeoutMs)
      const tools = collectTools(message)
      const uiAnswer = await readFinalUiAnswer(page)
      let citationOpened = null
      if (round.expect.citation_required) citationOpened = await openCitationPanel(page)
      const errors = checkExpectation(round.expect, message.content, tools, message, uiAnswer)
      const screenshot = `${runOutputDir}/${round.id}.png`
      await page.screenshot({ path: screenshot, fullPage: true })
      const result = {
        scenario: scenario.id,
        round: round.id,
        repeatIndex,
        sessionId,
        messageId: message.id,
        elapsedMs,
        actionId: scenario.id === 'create-work-order-action-full' ? actionId : undefined,
        citationPanelOpened: citationOpened,
        tools: tools.map(tool => tool.name),
        passed: errors.length === 0,
        errors,
        answer: message.content,
        uiAnswer,
        request: round.question,
      }
      results.push(result)
      await writeFile(`${runOutputDir}/${round.id}.json`, JSON.stringify(result, null, 2))
      log(`repeat ${repeatIndex} round ${round.id}: ${result.passed ? 'PASS' : 'FAIL'} in ${(elapsedMs / 1000).toFixed(1)}s${errors.length ? ` (${errors.join('; ')})` : ''}`)
      if (!result.passed) break
    }
  }

  return results
}

async function runPagesSuite(page) {
  const pageResults = []
  const record = (name, passed, errors = [], screenshot = null, details = {}) => {
    const result = { name, passed, errors, screenshot, details }
    pageResults.push(result)
    writeFile(`${outputDir}/pages-${name}.json`, JSON.stringify(result, null, 2))
    log(`page ${name}: ${passed ? 'PASS' : 'FAIL'}${errors.length ? ` (${errors.join('; ')})` : ''}`)
  }

  log('pages: ontology domain workbench')
  await page.goto(`${origin}/platform/ontology`, { waitUntil: 'domcontentloaded' })
  await closeGuide(page)
  await page.locator('.aside_box').waitFor({ state: 'visible', timeout: 30000 })
  await page.locator('.kg-nav').waitFor({ state: 'visible', timeout: 30000 })
  // The global guide may mount after the ontology page itself.
  await closeGuide(page)
  await page.getByText('设备维保域', { exact: true }).first().click()
  await page.locator('.dw-title').filter({ hasText: '设备维保域 · 工作台' }).waitFor({ state: 'visible', timeout: 30000 })
  const errors = []
  const expectedNav = ['总览', '本体建模', '数据连接', '治理审计', '问数回收']
  const navText = normalize(await page.locator('.kg-nav').innerText())
  for (const label of expectedNav) if (!navText.includes(label)) errors.push(`missing ontology nav ${label}`)
  if (!await page.locator('.aside_box').isVisible()) errors.push('platform sidebar disappeared')
  const chips = await page.locator('.dw-chip').allInnerTexts()
  for (const expected of ['对象7', '关系3', '行动2', '词表1']) {
    if (!chips.some(chip => normalize(chip).replace(/\s+/g, '').includes(expected))) errors.push(`missing workbench chip ${expected}`)
  }
  await page.screenshot({ path: `${outputDir}/pages-ontology-workbench.png`, fullPage: true })
  record('ontology-workbench', errors.length === 0, errors, `${outputDir}/pages-ontology-workbench.png`, { chips })

  log('pages: inspect all domain objects')
  const objectErrors = []
  await page.locator('.dw-chip').filter({ hasText: /^对象/ }).first().click()
  await page.locator('.dw-obj').first().waitFor({ state: 'visible', timeout: 30000 })
  const objectNames = await page.locator('.dw-obj b').allInnerTexts()
  const expectedObjects = ['设备', '维保记录', '备件', '工单', '故障记录', '传感器数据', '设备运行指标']
  for (const expected of expectedObjects) {
    if (!objectNames.some(name => normalize(name).includes(expected))) objectErrors.push(`missing object ${expected}`)
  }
  for (const name of expectedObjects) {
    const card = page.locator('.dw-obj', { hasText: name }).first()
    await card.click()
    await page.locator('.ow-name').waitFor({ state: 'visible', timeout: 30000 })
    if (!await page.locator('.capability-panel').count()) objectErrors.push(`capability panel missing for ${name}`)
    const screenshotName = `pages-object-${name}.png`
    await page.screenshot({ path: `${outputDir}/${screenshotName}`, fullPage: true })
    await page.locator('.dw-crumb__link').filter({ hasText: '域内对象' }).first().click()
    await page.locator('.dw-obj').first().waitFor({ state: 'visible', timeout: 30000 })
  }
  record('ontology-objects', objectErrors.length === 0, objectErrors, null, { objectNames })

  log('pages: connections overview')
  await page.locator('.kg-nav__item[aria-label="数据连接"]').click()
  const cards = page.locator('.cn-card')
  await cards.first().waitFor({ state: 'visible', timeout: 30000 })
  const expectedConnections = ['设备维保演示库', 'IoT传感器平台', 'failure_record']
  const connectionCards = expectedConnections.map(name => page.locator('.cn-card').filter({ hasText: name }).first())
  const allConnectionNames = await page.locator('.cn-card__title').allInnerTexts()
  const connectionErrors = []
  const connectionNames = []
  for (const name of expectedConnections) {
    if (!allConnectionNames.some(actualName => normalize(actualName).includes(name))) connectionErrors.push(`missing non-Odoo connection ${name}`)
  }
  for (let index = 0; index < expectedConnections.length; index++) {
    const card = connectionCards[index]
    if (await card.count() === 0) continue
    connectionNames.push(expectedConnections[index])
    await card.click()
    const drawer = page.locator('.t-drawer--open:visible, .t-drawer:visible').first()
    await drawer.waitFor({ state: 'visible', timeout: 30000 })
    await page.waitForTimeout(500)
    const drawerText = normalize(await drawer.innerText())
    if (!drawerText) connectionErrors.push(`connection drawer empty: ${expectedConnections[index]}`)
    if (!drawerText.includes(expectedConnections[index])) connectionErrors.push(`connection drawer does not contain title ${expectedConnections[index]}`)
    await drawer.locator('.t-drawer__close-btn:visible').first().click().catch(async () => page.keyboard.press('Escape'))
    await page.waitForTimeout(300)
  }
  await page.screenshot({ path: `${outputDir}/pages-connections.png`, fullPage: true })
  record('ontology-connections', connectionErrors.length === 0, connectionErrors, `${outputDir}/pages-connections.png`, { connectionNames })

  log('pages: governance tabs')
  const governanceErrors = []
  await page.locator('.kg-nav__item[aria-label="治理审计"]').click()
  await page.locator('.gv-headrow').waitFor({ state: 'visible', timeout: 30000 })
  const tabs = page.getByRole('tab')
  const tabCount = await tabs.count()
  for (let index = 0; index < tabCount; index++) {
    const tab = tabs.nth(index)
    await tab.scrollIntoViewIfNeeded()
    await tab.click()
    await page.waitForTimeout(700)
  }
  const governanceText = normalize(await page.locator('body').innerText())
  for (const expected of ['校验报告', '脱敏与权限', '行动审批', '对齐与合并', '决策审计回放', '风险登记表']) {
    if (!governanceText.includes(expected)) governanceErrors.push(`governance tab text missing ${expected}`)
  }
  await page.screenshot({ path: `${outputDir}/pages-governance.png`, fullPage: true })
  record('ontology-governance', governanceErrors.length === 0, governanceErrors, `${outputDir}/pages-governance.png`, { tabCount })

  log('pages: question harvest')
  const harvestErrors = []
  await page.locator('.kg-nav__item[aria-label="问数回收"]').click()
  await page.locator('.harvest').waitFor({ state: 'visible', timeout: 30000 })
  const harvestText = normalize(await page.locator('.harvest').innerText())
  for (const expected of ['Top 原问', 'Top 搜索词', 'Top 命中对象', 'Top 拒绝码', '改进建议', '处理状态', '操作']) if (!harvestText.includes(expected)) harvestErrors.push(`harvest missing ${expected}`)
  await page.screenshot({ path: `${outputDir}/pages-harvest.png`, fullPage: true })
  record('ontology-harvest', harvestErrors.length === 0, harvestErrors, `${outputDir}/pages-harvest.png`, { textPreview: harvestText.slice(0, 400) })

  const pageErrorText = consoleIssues.filter(issue => issue.type === 'pageerror' || issue.type === 'requestfailed')
  if (pageErrorText.length) {
    record('browser-console-request-errors', false, pageErrorText.map(issue => issue.text))
  } else {
    record('browser-console-request-errors', true)
  }
  return pageResults
}

const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.WEKNORA_CHROME || '/usr/bin/google-chrome',
  args: ['--no-sandbox'],
})
const context = await browser.newContext({ viewport: { width: 1440, height: 1000 } })
const page = await context.newPage()
attachBrowserDiagnostics(page)

let exitCode = 0
try {
  await login(page)
  await switchTenant(page)
  const chatResults = []
  if (phase === 'chat' || phase === 'all') {
    if (repeatCount > 1) {
      mkdir(outputDir, { recursive: true })
    }
    for (let repeatIndex = 1; repeatIndex <= repeatCount; repeatIndex++) {
      const runOutputDir = repeatCount > 1 ? `${outputDir}/repeat-${repeatIndex}` : outputDir
      await mkdir(runOutputDir, { recursive: true })
      const repeatResults = await runChatSuite(page, runOutputDir, repeatIndex)
      chatResults.push(...repeatResults)
      const repeatSummary = {
        repeatIndex,
        total: repeatResults.length,
        passed: repeatResults.filter(result => result.passed).length,
        failed: repeatResults.filter(result => !result.passed).length,
      }
      await writeFile(`${runOutputDir}/repeat-summary.json`, JSON.stringify(repeatSummary, null, 2))
      log(`repeat ${repeatIndex} summary: ${repeatSummary.passed}/${repeatSummary.total} passed`)
    }
  }
  const pageResults = phase === 'pages' || phase === 'all' ? await runPagesSuite(page) : []
  const allResults = [...chatResults, ...pageResults]
  const summary = {
    generatedAt: new Date().toISOString(),
    origin,
    tenant: tenantName,
    tenantId,
    phase,
    repeatCount,
    scenarios: only,
    total: allResults.length,
    passed: allResults.filter(result => result.passed).length,
    failed: allResults.filter(result => !result.passed).length,
    consoleIssues,
    results: allResults.map(result => ({...result, answer: result.answer?.slice(0, 1000), uiAnswer: result.uiAnswer?.slice(0, 1000)})),
  }
  await writeFile(`${outputDir}/summary.json`, JSON.stringify(summary, null, 2))
  log(`summary: ${summary.passed}/${summary.total} passed; report ${resolve(outputDir, 'summary.json')}`)
  if (summary.failed > 0) process.exit(1)
} catch (error) {
  console.error(error)
  console.error('CURRENT_URL', page.url())
  console.error('BODY_TEXT', normalize(await page.locator('body').innerText().catch(() => '<unreadable>')).slice(0, 3000))
  await page.screenshot({ path: `${outputDir}/fatal-error.png`, fullPage: true }).catch(() => {})
  exitCode = 1
} finally {
  await browser.close()
  console.log(consoleIssues.length ? `Console/request warnings/errors: ${consoleIssues.length}` : 'Console/request warnings/errors: 0')
  if (exitCode) process.exit(1)
  process.exit(0)
}
