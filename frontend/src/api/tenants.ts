import apiClient from './client'
import type { Invitation, InvitationPreview, NewInvitation, PaginatedResponse, Role, Tenant, TenantMember } from '@/types'

export interface CreateTenantPayload {
  name: string
  slug: string
}

export interface UpdateTenantPayload {
  name?: string
  settings?: Record<string, unknown>
  logoUrl?: string
}

export interface InviteMemberPayload {
  email: string
  role: string
}

export const tenantsApi = {
  async list(params?: { page?: number; pageSize?: number; search?: string; status?: string; plan?: string }): Promise<PaginatedResponse<Tenant>> {
    const { data } = await apiClient.get('/tenants', { params })
    return data
  },

  async get(tenantId: string): Promise<Tenant> {
    const { data } = await apiClient.get(`/tenants/${tenantId}`)
    return data
  },

  async create(payload: CreateTenantPayload): Promise<Tenant> {
    const { data } = await apiClient.post('/tenants', payload)
    return data
  },

  async update(tenantId: string, payload: UpdateTenantPayload): Promise<Tenant> {
    const { data } = await apiClient.put(`/tenants/${tenantId}`, payload)
    return data
  },

  async delete(tenantId: string): Promise<void> {
    await apiClient.delete(`/tenants/${tenantId}`)
  },

  async getMembers(tenantId: string): Promise<TenantMember[]> {
    const { data } = await apiClient.get(`/tenants/${tenantId}/members`)
    return data
  },

  async inviteMember(tenantId: string, payload: InviteMemberPayload): Promise<NewInvitation> {
    const { data } = await apiClient.post(`/tenants/${tenantId}/members/invite`, payload)
    return data
  },

  async getInvitations(tenantId: string): Promise<Invitation[]> {
    const { data } = await apiClient.get(`/tenants/${tenantId}/invitations`)
    return data
  },

  async withdrawInvitation(tenantId: string, invitationId: string): Promise<void> {
    await apiClient.delete(`/tenants/${tenantId}/invitations/${invitationId}`)
  },

  async lookupInvitation(token: string): Promise<InvitationPreview> {
    const { data } = await apiClient.post('/invitations/lookup', { token })
    return data
  },

  async acceptInvitation(token: string): Promise<{ tenantId: string; role: Role }> {
    const { data } = await apiClient.post('/invitations/accept', { token })
    return data
  },

  async removeMember(tenantId: string, userId: string): Promise<void> {
    await apiClient.delete(`/tenants/${tenantId}/members/${userId}`)
  },

  async updateMemberRole(tenantId: string, userId: string, role: string): Promise<void> {
    await apiClient.put(`/tenants/${tenantId}/members/${userId}`, { role })
  },

  async suspend(tenantId: string): Promise<void> {
    await apiClient.post(`/tenants/${tenantId}/suspend`)
  },

  async activate(tenantId: string): Promise<void> {
    await apiClient.post(`/tenants/${tenantId}/activate`)
  },
}
