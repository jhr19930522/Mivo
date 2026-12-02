import assert from 'node:assert/strict'
import test, { type TestContext } from 'node:test'
import { fixture, flush } from '../../../test-utils/vueFixture.ts'

async function mountExternalApi(
  t: TestContext,
  props: { modelValue: boolean; spaceType: string; canManage: boolean },
) {
  const f = fixture(t)
  const updates: boolean[] = []
  const page = f.component(
    new URL('./SpaceExternalApiSettings.vue', import.meta.url),
    {
      'vue-i18n': { useI18n: () => ({ t: (key: string) => key }) },
    },
    {
      ...props,
      'onUpdate:modelValue': (val: boolean) => updates.push(val),
    },
  )
  await flush()
  return { ...f, ...page, updates }
}

test('Space Admin can toggle External API Exposure on Department/Project Space and Public Plaza', async (t) => {
  for (const spaceType of ['department_project', 'public_plaza']) {
    await t.test(spaceType, async (st) => {
      const view = await mountExternalApi(st, {
        modelValue: false,
        spaceType,
        canManage: true,
      })

      assert.equal(view.vm.isPersonalVault, false)
      assert.equal(view.vm.isDisabled, false)
      assert.equal(view.vm.effectiveEnabled, false)

      view.vm.handleToggle(true)
      assert.deepEqual(view.updates, [true])

      view.vm.handleToggle(false)
      assert.deepEqual(view.updates, [true, false])
    })
  }
})

test('Non-Space-Admin sees External API Exposure switch disabled and cannot toggle it', async (t) => {
  const view = await mountExternalApi(t, {
    modelValue: false,
    spaceType: 'department_project',
    canManage: false,
  })

  assert.equal(view.vm.isPersonalVault, false)
  assert.equal(view.vm.isDisabled, true)
  view.vm.handleToggle(true)
  assert.deepEqual(view.updates, [])
})

test('Personal Vault permanently disables External API Exposure and forces OFF', async (t) => {
  const view = await mountExternalApi(t, {
    modelValue: true,
    spaceType: 'personal_vault',
    canManage: true,
  })

  assert.equal(view.vm.isPersonalVault, true)
  assert.equal(view.vm.isDisabled, true)
  assert.equal(view.vm.effectiveEnabled, false)
  assert.deepEqual(view.updates, [false], 'mounting Personal Vault with true must immediately coerce to false')

  view.vm.handleToggle(true)
  assert.deepEqual(view.updates, [false], 'toggling Personal Vault ON must be ignored')
})
