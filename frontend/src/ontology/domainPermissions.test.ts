import assert from 'node:assert/strict'
import test from 'node:test'

import { canEditDomainContent, canManageDomainSettings } from './domainPermissions.ts'

test('domain owners can manage settings and grants', () => {
  assert.equal(canManageDomainSettings('owner'), true)
  assert.equal(canManageDomainSettings('admin'), true)
  assert.equal(canManageDomainSettings('editor'), false)
  assert.equal(canManageDomainSettings('viewer'), false)
  assert.equal(canManageDomainSettings(''), false)
})

test('editors can edit content without gaining settings access', () => {
  assert.equal(canEditDomainContent('owner'), true)
  assert.equal(canEditDomainContent('admin'), true)
  assert.equal(canEditDomainContent('editor'), true)
  assert.equal(canEditDomainContent('viewer'), false)
  assert.equal(canEditDomainContent(undefined), false)
})
