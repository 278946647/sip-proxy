import { del, get, post, put } from './http'
import type { Address, AddressGroup, AppEntry, PolicyEffective } from './types/objects'

export const objectsApi = {
  // --- addresses ---
  listAddresses: () => get<Address[] | null>('/objects/addresses'),
  createAddress: (payload: Partial<Address>) => post<Address>('/objects/addresses', payload),
  updateAddress: (id: string, payload: Partial<Address>) => put<Address>(`/objects/addresses/${id}`, payload),
  deleteAddress: (id: string) => del<{ ok: boolean }>(`/objects/addresses/${id}`),

  // --- groups ---
  listGroups: () => get<AddressGroup[] | null>('/objects/groups'),
  createGroup: (payload: Partial<AddressGroup>) => post<AddressGroup>('/objects/groups', payload),
  updateGroup: (id: string, payload: Partial<AddressGroup>) => put<AddressGroup>(`/objects/groups/${id}`, payload),
  deleteGroup: (id: string) => del<{ ok: boolean }>(`/objects/groups/${id}`),

  // --- apps ---
  listApps: () => get<AppEntry[] | null>('/objects/apps'),
  createApp: (payload: Partial<AppEntry>) => post<AppEntry>('/objects/apps', payload),
  updateApp: (id: string, payload: Partial<AppEntry>) => put<AppEntry>(`/objects/apps/${id}`, payload),
  deleteApp: (id: string) => del<{ ok: boolean }>(`/objects/apps/${id}`),

  // --- policy ---
  applyPolicy: () => post<{ ok: boolean; message?: string }>('/policy/apply'),
  auditPolicy: () => post<{ rules_json: string }>('/policy/audit'),
  effectivePolicy: () => get<PolicyEffective>('/policy/effective'),
}
