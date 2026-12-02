import assert from 'node:assert/strict'
import test from 'node:test'

import enUS from './en-US.ts'
import jaJP from './ja-JP.ts'
import koKR from './ko-KR.ts'
import ruRU from './ru-RU.ts'
import zhCN from './zh-CN.ts'
import zhTW from './zh-TW.ts'

type LocaleValue = string | Record<string, unknown> | unknown[]

function collectStrings(value: LocaleValue, path = ''): Array<{ path: string; value: string }> {
  if (typeof value === 'string') return [{ path, value }]
  if (Array.isArray(value)) {
    return value.flatMap((item, index) =>
      collectStrings(item as LocaleValue, `${path}[${index}]`),
    )
  }
  if (value && typeof value === 'object') {
    return Object.entries(value).flatMap(([key, item]) =>
      collectStrings(item as LocaleValue, path ? `${path}.${key}` : key),
    )
  }
  return []
}

function withoutTechnicalTenantTokens(value: string): string {
  return value
    .replace(/\{tenant(?:Id)?\}/g, '')
    .replace(/\btenant_id\b/gi, '')
    .replace(/\btenantless\b/gi, '')
    .replace(/\bX-Tenant-ID\b/g, '')
}

const localeChecks = [
  { name: 'zh-CN', locale: zhCN, forbidden: /租户/ },
  { name: 'zh-TW', locale: zhTW, forbidden: /租戶/ },
  { name: 'en-US', locale: enUS, forbidden: /\btenants?\b/i },
  { name: 'ko-KR', locale: koKR, forbidden: /테넌트/ },
  { name: 'ja-JP', locale: jaJP, forbidden: /テナント/ },
  { name: 'ru-RU', locale: ruRU, forbidden: /(?:тенант|арендатор)/i },
]

test('user-facing locale values use workspace terminology', () => {
  for (const check of localeChecks) {
    const legacyValues = collectStrings(check.locale)
      .filter(({ value }) => check.forbidden.test(withoutTechnicalTenantTokens(value)))
      .map(({ path, value }) => `${check.name}:${path}=${value}`)

    assert.deepEqual(
      legacyValues,
      [],
      `${check.name} still contains user-facing tenant terminology`,
    )
  }
})

test('Personal Vault terminology is consistent across all locales and aligned in zh-CN / zh-TW', () => {
  for (const { name, locale } of localeChecks) {
    const wbTerm = (locale as any).knowledgeBase?.workbench?.spaceTypePersonalVault
    const tierTerm = (locale as any).space?.tier?.personalVault
    assert.equal(
      wbTerm,
      tierTerm,
      `${name} Personal Vault label drifted: workbench=${JSON.stringify(wbTerm)} vs space.tier=${JSON.stringify(tierTerm)}`,
    )
  }

  // zh-CN canonical Personal Vault term: 个人私密库
  const zhCNKeys = [
    (zhCN as any).knowledgeBase.workbench.spaceTypePersonalVault,
    (zhCN as any).space.tier.personalVault,
    (zhCN as any).space.members.personalVaultNotice,
    (zhCN as any).space.externalApi.personalVaultDisabledDesc,
    (zhCN as any).memberApiKeys.description,
    (zhCN as any).memberApiKeys.scopeHint,
  ]
  for (const val of zhCNKeys) {
    assert.ok(val.includes('个人私密库'), `zh-CN Personal Vault copy must use 个人私密库: ${val}`)
    assert.ok(!val.includes('个人保险箱') && !val.includes('个人空间'), `zh-CN drifted term in: ${val}`)
  }

  // zh-TW canonical Personal Vault term: 個人私密庫
  const zhTWKeys = [
    (zhTW as any).knowledgeBase.workbench.spaceTypePersonalVault,
    (zhTW as any).space.tier.personalVault,
    (zhTW as any).space.members.personalVaultNotice,
    (zhTW as any).space.externalApi.personalVaultDisabledDesc,
    (zhTW as any).memberApiKeys.description,
    (zhTW as any).memberApiKeys.scopeHint,
  ]
  for (const val of zhTWKeys) {
    assert.ok(val.includes('個人私密庫'), `zh-TW Personal Vault copy must use 個人私密庫: ${val}`)
    assert.ok(!val.includes('個人保險箱') && !val.includes('個人空間'), `zh-TW drifted term in: ${val}`)
  }
})
