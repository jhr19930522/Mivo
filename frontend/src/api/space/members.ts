import { get, post, put, del } from '@/utils/request';
import type { SpaceRole } from '@/utils/kbPermission';

export interface SpaceMember {
  space_id: string;
  user_id: string;
  email: string;
  username: string;
  avatar?: string;
  role: SpaceRole;
  created_at: string;
  updated_at: string;
}

export interface UpsertSpaceMemberPayload {
  user_id?: string;
  email?: string;
  role: SpaceRole;
}

export async function listSpaceMembers(spaceId: string): Promise<{ success: boolean; data: SpaceMember[] }> {
  return (await get(`/api/v1/knowledge-bases/${encodeURIComponent(spaceId)}/members`)) as unknown as {
    success: boolean;
    data: SpaceMember[];
  };
}

export async function upsertSpaceMember(
  spaceId: string,
  payload: UpsertSpaceMemberPayload,
): Promise<{ success: boolean; data: SpaceMember }> {
  return (await post(`/api/v1/knowledge-bases/${encodeURIComponent(spaceId)}/members`, payload)) as unknown as {
    success: boolean;
    data: SpaceMember;
  };
}

export async function updateSpaceMemberRole(
  spaceId: string,
  userId: string,
  role: SpaceRole,
): Promise<{ success: boolean; data: SpaceMember }> {
  return (await put(
    `/api/v1/knowledge-bases/${encodeURIComponent(spaceId)}/members/${encodeURIComponent(userId)}`,
    { role },
  )) as unknown as {
    success: boolean;
    data: SpaceMember;
  };
}

export async function removeSpaceMember(spaceId: string, userId: string): Promise<{ success: boolean }> {
  return (await del(
    `/api/v1/knowledge-bases/${encodeURIComponent(spaceId)}/members/${encodeURIComponent(userId)}`,
  )) as unknown as { success: boolean };
}
