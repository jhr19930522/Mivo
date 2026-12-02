import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  permissionCanEditKB,
  permissionCanManageKB,
  spaceRoleCanRead,
  spaceRoleCanDownload,
  spaceRoleCanUpload,
  spaceRoleCanEditAnyDocument,
  spaceRoleCanManageSpace,
  spaceRoleCanMutateDocument,
} from './kbPermission.ts'

describe('kbPermission & Mivo Space Role matrix', () => {
  it('recognizes space_admin in legacy permission helpers', () => {
    assert.equal(permissionCanManageKB('space_admin'), true)
    assert.equal(permissionCanManageKB('owner'), true)
    assert.equal(permissionCanManageKB('admin'), true)
    assert.equal(permissionCanManageKB('editor'), false)
    assert.equal(permissionCanManageKB('contributor'), false)
    assert.equal(permissionCanManageKB('viewer'), false)

    assert.equal(permissionCanEditKB('space_admin'), true)
    assert.equal(permissionCanEditKB('editor'), true)
    assert.equal(permissionCanEditKB('contributor'), false)
    assert.equal(permissionCanEditKB('viewer'), false)
  })

  it('allows Viewer+ to read and download Documents in readable Spaces', () => {
    for (const role of ['space_admin', 'editor', 'contributor', 'viewer'] as const) {
      assert.equal(spaceRoleCanRead(role), true, `${role} should read`)
      assert.equal(spaceRoleCanDownload(role), true, `${role} should download`)
    }
    assert.equal(spaceRoleCanRead(null), false)
    assert.equal(spaceRoleCanDownload(undefined), false)
    assert.equal(spaceRoleCanDownload('unknown'), false)
  })

  it('enforces upload, space-wide edit, and space-admin boundaries', () => {
    assert.equal(spaceRoleCanUpload('space_admin'), true)
    assert.equal(spaceRoleCanUpload('editor'), true)
    assert.equal(spaceRoleCanUpload('contributor'), true)
    assert.equal(spaceRoleCanUpload('viewer'), false)

    assert.equal(spaceRoleCanEditAnyDocument('space_admin'), true)
    assert.equal(spaceRoleCanEditAnyDocument('editor'), true)
    assert.equal(spaceRoleCanEditAnyDocument('contributor'), false)
    assert.equal(spaceRoleCanEditAnyDocument('viewer'), false)

    assert.equal(spaceRoleCanManageSpace('space_admin'), true)
    assert.equal(spaceRoleCanManageSpace('editor'), false)
    assert.equal(spaceRoleCanManageSpace('contributor'), false)
    assert.equal(spaceRoleCanManageSpace('viewer'), false)
  })

  it('enforces Contributor uploader-only Document mutation ownership (ADR-0002)', () => {
    // Space Admin & Editor: any Document
    assert.equal(spaceRoleCanMutateDocument('space_admin', 'bob', 'alice'), true)
    assert.equal(spaceRoleCanMutateDocument('editor', 'bob', 'alice'), true)
    assert.equal(spaceRoleCanMutateDocument('editor', '', 'alice'), true)

    // Contributor: only own uploaded Documents
    assert.equal(spaceRoleCanMutateDocument('contributor', 'alice', 'alice'), true)
    assert.equal(spaceRoleCanMutateDocument('contributor', 'bob', 'alice'), false)
    assert.equal(spaceRoleCanMutateDocument('contributor', '', 'alice'), false)
    assert.equal(spaceRoleCanMutateDocument('contributor', 'alice', ''), false)

    // Viewer: never
    assert.equal(spaceRoleCanMutateDocument('viewer', 'alice', 'alice'), false)
    assert.equal(spaceRoleCanMutateDocument('viewer', 'bob', 'alice'), false)
  })
})
