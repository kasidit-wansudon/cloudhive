import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import type { Tenant, TenantMember } from '@/types'
import { tenantsApi } from '@/api/tenants'

const CURRENT_TENANT_KEY = 'cloudhive_current_tenant'

export const useTenantStore = defineStore('tenant', () => {
  const tenants = ref<Tenant[]>([])
  const currentTenant = ref<Tenant | null>(null)
  const members = ref<TenantMember[]>([])
  const loading = ref(false)
  const membersLoading = ref(false)
  const error = ref<string | null>(null)

  const currentTenantId = computed(() => currentTenant.value?.id ?? null)
  const memberCount = computed(() => members.value.length)
  const isTrialing = computed(() => currentTenant.value?.status === 'trial')

  async function fetchTenants() {
    loading.value = true
    try {
      const response = await tenantsApi.list({ pageSize: 100 })
      tenants.value = response.data

      const storedId = localStorage.getItem(CURRENT_TENANT_KEY)
      if (storedId) {
        const stored = tenants.value.find((t) => t.id === storedId)
        if (stored) {
          currentTenant.value = stored
          return
        }
      }
      if (tenants.value.length > 0 && !currentTenant.value) {
        currentTenant.value = tenants.value[0]
        localStorage.setItem(CURRENT_TENANT_KEY, tenants.value[0].id)
      }
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch tenants'
    } finally {
      loading.value = false
    }
  }

  async function fetchTenant(tenantId: string) {
    loading.value = true
    try {
      currentTenant.value = await tenantsApi.get(tenantId)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch tenant'
    } finally {
      loading.value = false
    }
  }

  async function switchTenant(tenantId: string) {
    const tenant = tenants.value.find((t) => t.id === tenantId)
    if (tenant) {
      currentTenant.value = tenant
      localStorage.setItem(CURRENT_TENANT_KEY, tenantId)
      await fetchMembers()
    }
  }

  async function fetchMembers() {
    if (!currentTenant.value) return
    membersLoading.value = true
    try {
      members.value = await tenantsApi.getMembers(currentTenant.value.id)
    } catch (err: unknown) {
      const apiErr = err as { message?: string }
      error.value = apiErr.message || 'Failed to fetch members'
    } finally {
      membersLoading.value = false
    }
  }

  async function inviteMember(email: string, role: string) {
    if (!currentTenant.value) return
    await tenantsApi.inviteMember(currentTenant.value.id, { email, role })
    await fetchMembers()
  }

  async function removeMember(userId: string) {
    if (!currentTenant.value) return
    await tenantsApi.removeMember(currentTenant.value.id, userId)
    await fetchMembers()
  }

  return {
    tenants,
    currentTenant,
    members,
    loading,
    membersLoading,
    error,
    currentTenantId,
    memberCount,
    isTrialing,
    fetchTenants,
    fetchTenant,
    switchTenant,
    fetchMembers,
    inviteMember,
    removeMember,
  }
})
