import { test, expect, type Page } from '@playwright/test'
import { readFileSync } from 'node:fs'
const fixture = JSON.parse(readFileSync(process.env.C3_READY!, 'utf8'))
const origin = process.env.C3_ORIGIN!
const forbidden = /C3_PRIVATE_ROW_CANARY|C3_SECRET_SOURCE_ERROR|C3_AUTH_CANARY|SELECT private/
const errors: string[] = []
const allowedAPI = (method: string, path: string) => [
  ['GET', /^\/api\/v1\/ontology\/(domains|versions|changes|projection\/status|connections\/for-picker)$/],
  ['GET', /^\/api\/v1\/ontology\/domains\/[^/]+\/(objects|stats|relations|actions|vocabularies|shapes|cqs|grants|graph|capabilities)$/],
  ['GET', /^\/api\/v1\/ontology\/objects\/[^/]+$/],
  ['GET', /^\/api\/v1\/ontology\/cqs\/[^/]+\/validation-runs$/],
  ['PUT', /^\/api\/v1\/ontology\/(cqs|attributes)\/[^/]+$/],
  ['POST', /^\/api\/v1\/ontology\/(versions\/publish|cqs\/[^/]+\/verify|domains\/[^/]+\/auto-draft\/(preview|apply))$/],
].some(([m, pattern]) => m === method && (pattern as RegExp).test(path))
let unexpected: string[] = []
async function state(page: Page) {
  const r = await page.request.get('/__c3/state', { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect(r.ok()).toBeTruthy(); return r.json()
}
async function control(page: Page, mode: string) {
  const r = await page.request.post(`/__c3/mode/${mode}`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect(r.ok()).toBeTruthy()
}
async function evidence(page: Page, name: string) {
  await expect(page.locator('body')).not.toContainText(forbidden)
  await page.screenshot({ path: test.info().outputPath(`${name}.png`), fullPage: true })
}
async function open(page: Page, identity = 'editor') {
  unexpected = []
  await page.context().route('**/*', async route => {
    const req = route.request(), url = new URL(req.url())
    if (url.origin !== origin) { unexpected.push(req.url()); await route.abort('blockedbyclient'); return }
    if (url.pathname.startsWith('/api/') && !allowedAPI(req.method(), url.pathname)) {
      unexpected.push(req.url()); await route.fulfill({ status: 599, body: 'Unknown fixture API route' }); return
    }
    await route.continue({ headers: { ...req.headers(), 'x-c3-token': fixture.token, 'x-c3-identity': identity } })
  })
  page.on('pageerror', error => { errors.push(error.message); console.error('C3 pageerror', error.message) })
  page.on('requestfailed', request => { if (!request.failure()?.errorText.includes('ERR_ABORTED')) unexpected.push(`failed ${request.url()}`) })
  page.on('response', response => {
    const url = new URL(response.url())
    const unpublishedCapabilities = response.status() === 404 && response.request().method() === 'GET' &&
      url.pathname.endsWith('/capabilities') && url.searchParams.get('source') === 'published'
    if (response.status() >= 400 && url.pathname.startsWith('/api/') && !unpublishedCapabilities) {
      unexpected.push(`${response.status()} ${response.url()}`)
    }
  })
  await page.goto(`/e2e/ontology-browser.html?identity=${identity}`)
  await expect(page.getByRole('heading', { name: 'C3 isolated ontology fixture' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Save verification configuration' })).toBeVisible()
}

test('C3 real Vue/TDesign configuration persists through real handlers and SQLite', async ({ page }) => {
  await open(page)
  await expect(page.getByText('Configure an explicit single-object verification specification', { exact: true })).toBeVisible()
  await evidence(page, '01-initial')
  expect((await state(page)).reads).toBe(0)
  await page.getByText('Configure an explicit single-object verification specification', { exact: true }).click()
  await page.locator('.cq-spec .t-select').first().click()
  await page.getByText('Records', { exact: true }).last().click()
  await page.getByRole('button', { name: 'Save verification configuration', exact: true }).click()
  await expect(page.locator('p[role="status"]')).toContainText('Configuration saved')
  await page.getByRole('button', { name: 'Reload saved configuration', exact: true }).click()
  await expect(page.locator('.cq-spec .t-select input').first()).toHaveValue('Records')
  expect((await state(page)).reads).toBe(0)
  await page.getByRole('button', { name: 'Publish fixture model' }).click()
  await expect(page.locator('p[role="status"]')).toContainText('Published v1.0.0')
  const actionReadiness = page.locator('.capability-item').filter({ hasText: 'C3 action readiness' })
  await expect(actionReadiness).toContainText('Static checks passed')
  await evidence(page, '02-config-saved-published')
  expect(unexpected).toEqual([]); expect(errors).toEqual([])

  const verify = page.getByRole('button', { name: 'Verify published specification', exact: true })
  await verify.click()
  await expect(page.getByText('Unpublished workspace specifications are not used.', { exact: false })).toBeVisible()
  await evidence(page, '03-confirm-dialog')
  await page.getByRole('button', { name: 'Cancel', exact: true }).click()
  expect((await state(page)).reads).toBe(0)
  await verify.click()
  await page.getByRole('button', { name: 'Confirm live read-only verification', exact: true }).dblclick()
  await expect(page.locator('.cq-evidence')).toContainText('Observation passed')
  expect((await state(page)).reads).toBe(1)
  expect((await state(page)).runs).toBe(1)
  await evidence(page, '04-one-read-double-confirm')

  for (const [mode, label, count] of [
    ['assertion_failed', 'Sample assertion failed', 2],
    ['source_error', 'Source read error', 3],
    ['blocked', 'Blocked', 3],
    ['passed', 'Observation passed', 4],
  ] as const) {
    await control(page, mode)
    await verify.click()
    await page.getByRole('button', { name: 'Confirm live read-only verification', exact: true }).click()
    await expect(page.locator('.cq-evidence')).toContainText(label)
    expect((await state(page)).reads).toBe(count)
    await evidence(page, `05-${mode}`)
  }
  await control(page, 'history')
  await page.getByRole('button', { name: 'Verification history', exact: true }).click()
  await expect(page.locator('.cq-run')).toHaveCount(20)
  await page.getByRole('button', { name: 'Next', exact: true }).click()
  await expect(page.locator('.cq-run')).toHaveCount(7)
  await expect(page.locator('.cq-pages')).toContainText('21–27 / 27')
  expect((await state(page)).reads).toBe(4)
  await evidence(page, '06-pagination')
  await page.locator('.t-drawer__close-btn').click()

  // Draft-only changes must not alter the immutable publication being read.
  const limit = page.locator('.cq-spec .t-input-number input').first()
  await limit.fill('2'); await limit.press('Tab')
  await page.getByRole('button', { name: 'Save verification configuration', exact: true }).click()
  await expect(page.locator('p[role="status"]')).toContainText('Configuration saved')
  await verify.click()
  await page.getByRole('button', { name: 'Confirm live read-only verification', exact: true }).click()
  await expect(page.locator('.cq-evidence')).toContainText('Reverification required / stale evidence')
  expect((await state(page)).reads).toBe(5)
  const history = await page.request.get(`/api/v1/ontology/cqs/${fixture.cqId}/validation-runs`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  const records = await history.json()
  expect(records.items[0].sampleLimit).toBe(10)
  expect(records.items[0].status).toBe('passed')
  expect(records.items[0].applicable).toBe(false)
  expect(JSON.stringify(records)).not.toMatch(forbidden)
  await evidence(page, '07-draft-isolated-stale')
  expect(unexpected).toEqual([]); expect(errors).toEqual([])
})

test('C3 actual domain workbench saves CQ configuration and rejects stale table imports', async ({ page }) => {
  await open(page)
  const before = await state(page)
  await page.getByRole('button', { name: 'Domain workbench', exact: true }).click()
  await expect(page.locator('.dw-title')).toContainText('C3 browser domain')
  await page.locator('.dw-chip').filter({ hasText: 'Competency' }).click()
  await page.locator('.dw-cq').getByRole('button', { name: 'Edit', exact: true }).click()
  const dialog = page.locator('.t-dialog:visible')
  await expect(dialog.locator('.cq-spec')).toBeVisible()
  if (!(await dialog.getByRole('checkbox').isChecked())) {
    await dialog.getByRole('checkbox').check()
    await dialog.locator('.cq-spec .t-select').first().click()
    await page.getByText('Records', { exact: true }).last().click()
  }
  await dialog.locator('.cq-spec .t-input-number input').first().fill('3')
  await dialog.locator('.cq-spec .t-input-number input').first().press('Tab')
  await dialog.getByRole('button', { name: 'Confirm', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  const stored = await page.request.get(`/api/v1/ontology/domains/${fixture.domainId}/cqs`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect((await stored.json())[0].verificationSpec.limit).toBe(3)
  await page.locator('.dw-cq').getByRole('button', { name: 'Edit', exact: true }).click()
  await expect(dialog.locator('.cq-spec .t-input-number input').first()).toHaveValue('3')
  await dialog.getByRole('button', { name: 'Cancel', exact: true }).click()
  await evidence(page, '11-real-parent-cq-save-reload')
  const capabilityResponse = page.waitForResponse(r => new URL(r.url()).pathname === `/api/v1/ontology/domains/${fixture.domainId}/capabilities` && r.ok())
  await page.locator('.dw-cq').getByRole('button', { name: 'Verify published specification', exact: true }).click()
  await page.getByRole('button', { name: 'Confirm live read-only verification', exact: true }).click()
  await expect(page.locator('.dw-cq .cq-evidence')).toContainText('Reverification required / stale evidence')
  await capabilityResponse
  expect((await state(page)).reads).toBe(before.reads + 1)
  await page.locator('.dw-chip').filter({ hasText: /^Objects/ }).click()
  await page.getByRole('button', { name: 'Pick objects from connection', exact: true }).click()
  await page.locator('.t-dialog:visible .t-select').click()
  await page.getByText('catalog（db）', { exact: true }).click()
  await expect(page.locator('.dw-tablerow input:disabled')).toHaveCount(5)
  await page.locator('.dw-tablerow .t-checkbox__label').filter({ hasText: /^main \/ good$/ }).click()
  await page.locator('.dw-tablerow .t-checkbox__label').filter({ hasText: /^main \/ fresh$/ }).click()
  // Environment fixture changes metadata only; the user still clicks the real
  // parent confirmation. No browser JS mutation or component-method injection.
  await control(page, 'metadata-stale')
  const posts: string[] = []
  page.on('request', request => {
    if (request.method() === 'POST' && /\/auto-draft\/(preview|apply)$/.test(new URL(request.url()).pathname)) posts.push(request.url())
  })
  await page.getByRole('button', { name: 'Preview drafts', exact: true }).click()
  // Stale metadata aborts before the preview request; the selection is kept
  // so the user can see the notice and re-pick against fresh evidence.
  await expect(page.locator('.t-dialog:visible')).toHaveCount(1)
  expect(posts).toEqual([])
  const objects = await page.request.get(`/api/v1/ontology/domains/${fixture.domainId}/objects`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect((await objects.json()).map((o: { name: string }) => o.name)).toEqual(['Records'])
  expect((await state(page)).reads).toBe(before.reads + 1)
  await evidence(page, '12-real-parent-stale-no-partial')
  await page.locator('.t-dialog:visible').getByRole('button', { name: 'Cancel', exact: true }).click()
  await page.getByRole('button', { name: 'Pick objects from connection', exact: true }).click()
  await page.locator('.dw-tablerow .t-checkbox__label').filter({ hasText: /^main \/ good$/ }).click()
  await page.getByRole('button', { name: 'Preview drafts', exact: true }).click()
  await expect(page.locator('.dw-autoplan')).toContainText('New objects 1')
  await page.getByRole('button', { name: 'Apply drafts', exact: true }).click()
  await expect(page.locator('.t-dialog:visible')).toHaveCount(0)
  await expect(page.locator('.dw')).toContainText('Good')
  expect(posts).toHaveLength(2)
  expect(posts[0]).toContain('/auto-draft/preview')
  expect(posts[1]).toContain('/auto-draft/apply')
  expect((await state(page)).reads).toBe(before.reads + 1)
  await evidence(page, '13-real-parent-fresh-import')
  expect(unexpected).toEqual([]); expect(errors).toEqual([])
})

test('C3 table picker renders unsafe candidates disabled and persists literal binding', async ({ page }) => {
  await control(page, 'metadata-original')
  await open(page)
  const before = await state(page)
  await page.getByRole('button', { name: 'Choose binding', exact: true }).click()
  await page.locator('.fp-body .t-select').nth(0).click()
  await page.getByText('catalog', { exact: true }).last().click()
  await page.locator('.fp-body .t-select').nth(1).click()
  await expect(page.locator('.t-select-option.t-is-disabled')).toHaveCount(5)
  await evidence(page, '09-duplicate-missing-mismatch-disabled')
  await page.getByText('main / good', { exact: true }).last().click()
  await page.locator('.fp-body .t-select').nth(2).click()
  await page.getByText('id', { exact: true }).last().click()
  await page.locator('.t-dialog:visible').getByRole('button', { name: 'Bind', exact: true }).click()
  await expect(page.getByLabel('Saved binding', { exact: true })).toHaveText('catalog.good.id')
  await page.getByRole('button', { name: 'Reload saved configuration', exact: true }).click()
  await expect(page.getByLabel('Saved binding', { exact: true })).toHaveText('catalog.good.id')
  expect((await state(page)).reads).toBe(before.reads)
  await evidence(page, '10-literal-three-part-binding-persisted')
  expect(unexpected).toEqual([]); expect(errors).toEqual([])
})

test('C3 nested ObjectWorkbench saves binding and refreshes static evidence after masking', async ({ page }) => {
  await open(page)
  const before = await state(page)
  await page.getByRole('button', { name: 'Domain workbench', exact: true }).click()
  await page.locator('.dw-chip').filter({ hasText: /^Objects/ }).click()
  await page.locator('.dw-obj').filter({ hasText: 'Records' }).click()
  await expect(page.locator('.ow-name')).toHaveText('Records')
  await page.locator('.ow').getByRole('button', { name: 'Edit', exact: true }).click()
  await page.locator('.ow-bind').getByRole('button').click()
  await page.locator('.fp-body .t-select').nth(0).click()
  await page.getByText('source', { exact: true }).last().click()
  await page.locator('.fp-body .t-select').nth(1).click()
  await page.getByText('records', { exact: true }).last().click()
  await page.locator('.fp-body .t-select').nth(2).click()
  await page.getByText('title', { exact: true }).last().click()
  await page.locator('.t-dialog:visible').filter({ has: page.locator('.fp-body') }).getByRole('button', { name: 'Bind', exact: true }).click()
  await page.locator('.t-dialog:visible').getByRole('button', { name: 'Confirm', exact: true }).click()
  await expect(page.locator('.ow-bindcode')).toHaveText('source.records.title')
  const persisted = await page.request.get(`/api/v1/ontology/objects/${fixture.objectId}`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect((await persisted.json()).attributes[0].bind).toBe('source.records.title')
  const updated = page.waitForResponse(r => r.request().method() === 'PUT' && new URL(r.url()).pathname === `/api/v1/ontology/attributes/${fixture.attributeId}` && r.ok())
  await page.locator('.ow-masklink').click()
  await updated
  const report = await page.waitForResponse(r => new URL(r.url()).pathname === `/api/v1/ontology/domains/${fixture.domainId}/capabilities` && r.ok())
  expect((await report.json()).source).toBe('published')
  await expect(page.locator('.ow')).toContainText('object_read_ready')
  const masked = await page.request.get(`/api/v1/ontology/objects/${fixture.objectId}`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect((await masked.json()).attributes[0].mask).toBe('mask')
  await page.locator('.ow-tab').filter({ hasText: 'Shapes · CQs' }).click()
  await expect(page.locator('.ow .cq-evidence')).toContainText('Reverification required / stale evidence')
  expect((await state(page)).reads).toBe(before.reads)
  await evidence(page, '14-nested-binding-mask-refresh')
  expect(unexpected).toEqual([]); expect(errors).toEqual([])
})

test('C3 viewer can inspect evidence but direct verification POST is denied', async ({ page }) => {
  await open(page, 'viewer')
  await expect(page.getByRole('button', { name: 'Verify published specification', exact: true })).toHaveCount(0)
  const before = await state(page)
  const actionReadiness = page.locator('.capability-item').filter({ hasText: 'C3 action readiness' })
  await expect(actionReadiness).toContainText('lacks the domain editor grant')
  const denied = await page.request.post(`/api/v1/ontology/cqs/${fixture.cqId}/verify`, { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'viewer' } })
  expect(denied.status()).toBe(403)
  expect((await state(page)).reads).toBe(before.reads)
  const unauthed = await page.request.get('/__c3/state')
  expect(unauthed.status()).toBe(401)
  const unknown = await page.request.get('/api/v1/ontology/not-a-route', { headers: { 'X-C3-Token': fixture.token, 'X-C3-Identity': 'editor' } })
  expect(unknown.status()).toBe(404)
  await page.getByRole('button', { name: 'Verification history', exact: true }).click()
  await expect(page.locator('.cq-run').first()).toBeVisible()
  await page.locator('.t-drawer__close-btn').click()
  await page.getByRole('button', { name: 'Domain workbench', exact: true }).click()
  await page.locator('.dw-chip').filter({ hasText: 'Competency' }).click()
  await expect(page.locator('.dw-cq').getByRole('button', { name: 'Verify published specification', exact: true })).toHaveCount(0)
  await expect(page.locator('.dw-cq').getByRole('button', { name: 'Edit', exact: true })).toBeDisabled()
  await page.locator('.dw-chip').filter({ hasText: /^Objects/ }).click()
  await expect(page.getByRole('button', { name: 'Pick objects from connection', exact: true })).toHaveCount(0)
  await page.locator('.dw-obj').filter({ hasText: 'Records' }).click()
  await expect(page.locator('.ow-masklink')).toBeDisabled()
  await expect(page.locator('.ow').getByRole('button', { name: 'Edit', exact: true })).toBeDisabled()
  await page.locator('.ow-bindcode').click()
  await expect(page.locator('.t-dialog:visible')).toHaveCount(0)
  await evidence(page, '08-viewer-read-only')
  const finalState = await state(page)
  expect(finalState.reads).toBe(before.reads)
  expect(finalState.runs).toBe(before.runs)
  console.log(`C3 viewer denial preserved totals: sourceReads=${finalState.reads} persistedRuns=${finalState.runs}`)
  expect(unexpected).toEqual([]); expect(errors).toEqual([])
})
