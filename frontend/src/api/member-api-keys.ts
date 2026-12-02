import { del, get, post } from '@/utils/request'

export type MemberAPIKeyStatus = 'active' | 'expired' | 'revoked'

export interface MemberAPIKey {
  id: number
  tenant_id: number
  user_id: string
  name: string
  key_prefix: string
  status: MemberAPIKeyStatus
  expires_at?: string | null
  revoked_at?: string | null
  last_used_at?: string | null
  created_at: string
  updated_at: string
}

export interface CreateMemberAPIKeyRequest {
  name: string
  expires_at?: string | null
  expires_in_days?: number | null
}

export interface CreateMemberAPIKeyResponse extends MemberAPIKey {
  token: string
}

export async function listMemberAPIKeys(): Promise<MemberAPIKey[]> {
  const res = (await get('/api/v1/me/api-keys')) as { data?: MemberAPIKey[] }
  return Array.isArray(res?.data) ? res.data : []
}

export async function createMemberAPIKey(
  payload: CreateMemberAPIKeyRequest,
): Promise<CreateMemberAPIKeyResponse> {
  const res = (await post('/api/v1/me/api-keys', payload)) as { data?: CreateMemberAPIKeyResponse }
  if (!res?.data) {
    throw new Error('Failed to create API key')
  }
  return res.data
}

export async function revokeMemberAPIKey(id: number): Promise<void> {
  await del(`/api/v1/me/api-keys/${encodeURIComponent(String(id))}`)
}
